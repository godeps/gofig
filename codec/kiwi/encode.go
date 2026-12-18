package kiwi

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"math/bits"
	"strings"
	"unicode/utf8"
)

// Field 返回字段定义；字段名不存在时返回 nil。
func (d *Definition) Field(name string) *Field {
	return d.byName[name]
}

// Build 用文件 schema 编码新记录。结构字段须全部提供，消息字段可以省略。
func (d *Definition) Build(ctx context.Context, values map[string]any) ([]byte, error) {
	w := encoder{ctx: ctx}
	if err := w.record(d, values, 0); err != nil {
		return nil, err
	}
	return w.data, nil
}

// EncodeValue 编码一个字段值，可与 Rewrite 搭配修改现有记录。
func (f *Field) EncodeValue(ctx context.Context, value any) ([]byte, error) {
	w := encoder{ctx: ctx}
	if err := w.field(f, value, 0); err != nil {
		return nil, err
	}
	return w.data, nil
}

// Rewrite 修改消息的指定字段。nil 值移除字段，其他原始字段字节保持原样。
func (d *Definition) Rewrite(ctx context.Context, raw []byte, replacements map[string][]byte) ([]byte, error) {
	if d.kind != kindMessage {
		return nil, fmt.Errorf("Kiwi %s 不是消息", d.name)
	}
	if len(replacements) == 0 {
		return raw, nil
	}
	document := d.name == "Message"
	for name, data := range replacements {
		field := d.byName[name]
		if field == nil {
			return nil, fmt.Errorf("Kiwi %s 没有字段 %q", d.name, name)
		}
		if data == nil {
			continue
		}
		check := cursor{ctx: ctx, data: data, document: document && name == "nodeChanges"}
		if err := check.skip(field, 0); err != nil {
			return nil, fmt.Errorf("Kiwi 字段 %s.%s: %w", d.name, name, err)
		}
		if check.offset != len(data) {
			return nil, fmt.Errorf("Kiwi 字段 %s.%s 含有未读字节", d.name, name)
		}
	}
	capacity := len(raw)
	if len(replacements) == 1 {
		for _, v := range replacements {
			capacity += min(len(v)+5, 256)
		}
	}
	result := make([]byte, 0, capacity)
	err := d.walkReplacements(ctx, raw, func(name string) bool {
		_, exists := replacements[name]
		return exists
	}, func(part []byte) error {
		result = append(result, part...)
		return nil
	}, func(field *Field) error {
		if data := replacements[field.Name]; data != nil {
			result = binary.AppendUvarint(result, uint64(field.id))
			result = append(result, data...)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

// walkReplacements retains untouched wire bytes and emits changed fields in message order.
func (d *Definition) walkReplacements(ctx context.Context, raw []byte, changing func(string) bool,
	keep func([]byte) error, replace func(*Field) error) error {
	reader := cursor{ctx: ctx, data: raw, document: d.name == "Message"}
	seen := make(map[string]bool)
	for {
		start := reader.offset
		id, err := reader.uint32()
		if err != nil {
			return err
		}
		if id == 0 {
			break
		}
		field := d.fieldByID(id)
		if field == nil {
			return fmt.Errorf("Kiwi %s 中的字段 %d 未在文件 schema 中定义", d.name, id)
		}
		if err := reader.skip(field, 0); err != nil {
			return err
		}
		if !changing(field.Name) {
			if err := keep(raw[start:reader.offset]); err != nil {
				return err
			}
			continue
		}
		if seen[field.Name] {
			return fmt.Errorf("待编辑的 Kiwi 字段 %q 不唯一", field.Name)
		}
		seen[field.Name] = true
		if err := replace(field); err != nil {
			return err
		}
	}
	if reader.offset != len(raw) {
		return fmt.Errorf("Kiwi %s 含有未读字节", d.name)
	}
	for i := range d.fields {
		field := &d.fields[i]
		if !seen[field.Name] && changing(field.Name) {
			if err := replace(field); err != nil {
				return err
			}
		}
	}
	return keep([]byte{0})
}

// RewriteRecordArrays returns an encoded message in read-only slices referencing
// its unchanged fields and replacement records. It never allocates a whole message.
func (d *Definition) RewriteRecordArrays(ctx context.Context, raw []byte, arrays map[string][][]byte) ([][]byte, int64, error) {
	if d.kind != kindMessage {
		return nil, 0, fmt.Errorf("Kiwi %s 不是消息", d.name)
	}
	for name := range arrays {
		field := d.byName[name]
		if field == nil || field.RecordArrayElement() == nil {
			return nil, 0, fmt.Errorf("Kiwi %s 没有记录数组 %q", d.name, name)
		}
	}
	var parts [][]byte
	var size int64
	add := func(part []byte) error {
		size += int64(len(part))
		if size > maxValueBytes {
			return ErrLimit
		}
		parts = append(parts, part)
		return nil
	}
	err := d.walkReplacements(ctx, raw, func(name string) bool {
		_, found := arrays[name]
		return found
	}, add, func(field *Field) error {
		records := arrays[field.Name]
		if len(records) > int(field.maxArrayItems()) {
			return ErrLimit
		}
		header := binary.AppendUvarint(nil, uint64(field.id))
		header = binary.AppendUvarint(header, uint64(len(records)))
		if err := add(header); err != nil {
			return err
		}
		check := cursor{ctx: ctx, document: d.name == "Message" && field.Name == "nodeChanges", items: uint32(len(records))}
		for _, record := range records {
			check.data, check.offset = record, 0
			if err := check.walk(field.child, 1, nil); err != nil {
				return err
			}
			if check.offset != len(record) {
				return fmt.Errorf("Kiwi 字段 %s.%s 含有未读字节", d.name, field.Name)
			}
			if err := add(record); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, 0, err
	}
	return parts, size, nil
}

// EncodeRecords 为消息的记录数组编码已验证的单条记录。
func (f *Field) EncodeRecords(records [][]byte) ([]byte, error) {
	if f.RecordArrayElement() == nil {
		return nil, fmt.Errorf("Kiwi 字段 %q 不是记录数组", f.Name)
	}
	if len(records) > int(f.maxArrayItems()) {
		return nil, ErrLimit
	}
	total := 0
	for _, raw := range records {
		if len(raw) > maxValueBytes-total {
			return nil, ErrLimit
		}
		total += len(raw)
	}
	output := binary.AppendUvarint(make([]byte, 0, total+binary.MaxVarintLen32), uint64(len(records)))
	for _, raw := range records {
		output = append(output, raw...)
	}
	return output, nil
}

const maxValueBytes = 512 << 20

type encoder struct {
	ctx        context.Context
	data       []byte
	items      int
	containers int
}

func (w *encoder) record(def *Definition, values map[string]any, depth int) error {
	if depth >= maxDepth || w.containers >= maxItems {
		return ErrLimit
	}
	w.containers++
	if err := w.ctx.Err(); err != nil {
		return err
	}
	for name := range values {
		if def.byName[name] == nil {
			return fmt.Errorf("Kiwi %s 没有字段 %q", def.name, name)
		}
	}
	for i := range def.fields {
		field := &def.fields[i]
		value, supplied := values[field.Name]
		if !supplied {
			if def.kind == kindMessage {
				continue
			}
			return fmt.Errorf("Kiwi 结构 %s 缺少字段 %q", def.name, field.Name)
		}
		if def.kind == kindMessage {
			w.data = binary.AppendUvarint(w.data, uint64(field.id))
		}
		if err := w.field(field, value, depth); err != nil {
			return fmt.Errorf("Kiwi 字段 %s.%s: %w", def.name, field.Name, err)
		}
	}
	if def.kind == kindMessage {
		w.data = append(w.data, 0)
	}
	return nil
}

func (w *encoder) field(field *Field, value any, depth int) error {
	if !field.array {
		return w.value(field, value, depth)
	}
	if field.typ == typeByte {
		data, ok := value.([]byte)
		if !ok {
			return errors.New("需要字节数组")
		}
		if len(data) > maxValueBytes-len(w.data)-binary.MaxVarintLen32 {
			return ErrLimit
		}
		w.data = binary.AppendUvarint(w.data, uint64(len(data)))
		w.data = append(w.data, data...)
		return nil
	}
	values, ok := value.([]any)
	if !ok {
		return errors.New("需要数组")
	}
	if len(values) > int(field.maxArrayItems()) || len(values) > maxItems-w.items {
		return ErrLimit
	}
	w.items += len(values)
	w.data = binary.AppendUvarint(w.data, uint64(len(values)))
	for _, item := range values {
		if err := w.value(field, item, depth); err != nil {
			return err
		}
	}
	return nil
}

func (w *encoder) value(field *Field, value any, depth int) error {
	if len(w.data) > maxValueBytes-binary.MaxVarintLen64 {
		return ErrLimit
	}
	switch field.typ {
	case typeBool:
		if data, ok := value.(bool); ok {
			w.data = append(w.data, 0)
			if data {
				w.data[len(w.data)-1] = 1
			}
			return nil
		}
	case typeByte:
		if data, ok := value.(byte); ok {
			w.data = append(w.data, data)
			return nil
		}
	case typeUint:
		if data, ok := value.(uint32); ok {
			w.data = binary.AppendUvarint(w.data, uint64(data))
			return nil
		}
	case typeInt:
		if data, ok := value.(int32); ok {
			w.data = binary.AppendVarint(w.data, int64(data))
			return nil
		}
	case typeUint64:
		if data, ok := value.(uint64); ok {
			w.data = appendUint64(w.data, data)
			return nil
		}
	case typeInt64:
		if data, ok := value.(int64); ok {
			zigzag := uint64(data<<1) ^ uint64(data>>63)
			w.data = appendUint64(w.data, zigzag)
			return nil
		}
	case typeFloat:
		if data, ok := value.(float32); ok {
			bits := bits.RotateLeft32(math.Float32bits(data), 9)
			if bits&255 == 0 {
				w.data = append(w.data, 0)
			} else {
				w.data = binary.LittleEndian.AppendUint32(w.data, bits)
			}
			return nil
		}
	case typeString:
		if data, ok := value.(string); ok {
			if len(data) > maxStringBytes || len(data) >= maxValueBytes-len(w.data) {
				return ErrLimit
			}
			if strings.ContainsRune(data, 0) || !utf8.ValidString(data) {
				return errors.New("无效的 Kiwi 字符串")
			}
			w.data = append(append(w.data, data...), 0)
			return nil
		}
	default:
		if field.child.kind == kindEnum {
			name, ok := value.(string)
			if ok {
				choice := field.child.byName[name]
				if choice == nil {
					return fmt.Errorf("枚举 %s 没有成员 %q", field.child.name, name)
				}
				w.data = binary.AppendUvarint(w.data, uint64(choice.id))
				return nil
			}
		} else if values, ok := value.(map[string]any); ok {
			return w.record(field.child, values, depth+1)
		}
	}
	return fmt.Errorf("不支持的值类型 %T", value)
}

func appendUint64(data []byte, value uint64) []byte {
	for i := 0; i < 8 && value > 127; i++ {
		data = append(data, byte(value)|128)
		value >>= 7
	}
	return append(data, byte(value))
}
