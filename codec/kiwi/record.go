package kiwi

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"
)

// Visit 逐字段访问编码值。切片与输入共用内存，调用方应只读。
func (d *Definition) Visit(ctx context.Context, data []byte, visit func(*Field, []byte) error) error {
	r := cursor{ctx: ctx, data: data, document: d.name == "Message"}
	if err := r.walk(d, 0, visit); err != nil {
		return err
	}
	if r.offset != len(data) {
		return fmt.Errorf("Kiwi %s 含有未读字节", d.name)
	}
	return nil
}

// EncodedField 是记录中的一个字段。数据与输入共用内存，调用方应只读。
type EncodedField struct {
	Field *Field
	Data  []byte
}

// ScanRecordArray 在一次遍历内读取顶层消息的指定记录数组。
// fields 的存储会在下一次回调复用；记录与字段字节来自不可变输入。
func (d *Definition) ScanRecordArray(ctx context.Context, data []byte, name string,
	visit func(*Definition, []byte, []EncodedField) error, other func(*Field, []byte) error) error {
	return d.ScanRecordArrayWithCount(ctx, data, name, nil, visit, other)
}

// ScanRecordArrayWithCount supplies a validated count hint before scanning.
// Consumers should keep allocation hints bounded, since records can still be malformed.
func (d *Definition) ScanRecordArrayWithCount(ctx context.Context, data []byte, name string,
	reserve func(uint32), visit func(*Definition, []byte, []EncodedField) error, other func(*Field, []byte) error) error {
	return d.ScanRecordArrayProgressive(ctx, data, nil, name, reserve, visit, other)
}

// ScanRecordArrayProgressive behaves like ScanRecordArrayWithCount, but a
// non-nil channel publishes immutable prefix lengths of a fixed buffer.
// The producer must close the channel on failure and must not depend on
// the reader consuming every notification. Fields never expose unpublished
// bytes, even by reslicing. The caller verifies final transport integrity.
func (d *Definition) ScanRecordArrayProgressive(ctx context.Context, data []byte, available <-chan int, name string,
	reserve func(uint32), visit func(*Definition, []byte, []EncodedField) error, other func(*Field, []byte) error) error {
	target := d.byName[name]
	if d.kind != kindMessage || target == nil || !target.array || target.child == nil || target.child.kind == kindEnum {
		return fmt.Errorf("Kiwi %s 没有记录数组 %q", d.name, name)
	}
	r := cursor{ctx: ctx, data: data, document: d.name == "Message" && name == "nodeChanges"}
	if available != nil {
		r.data = data[:0:0]
		r.progress = &scanProgress{data: data, available: available}
	}
	found := false
	for {
		id, err := r.uint32()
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
		if field != target {
			start := r.offset
			if err := r.skip(field, 0); err != nil {
				return err
			}
			if other != nil {
				if err := other(field, r.data[start:r.offset]); err != nil {
					return err
				}
			}
			continue
		}
		if found {
			return fmt.Errorf("Kiwi %s 中的记录数组 %q 重复", d.name, name)
		}
		count, err := r.count(field.maxArrayItems())
		if err != nil {
			return err
		}
		if reserve != nil {
			// A message record contains at least its terminating tag. For other
			// record kinds the hint is conservatively capped by remaining bytes.
			reserve(min(count, uint32(min(len(data)-r.offset, int(MaxNodeRecords)))))
		}
		if err := r.scanWindowed(field.child, count, visit); err != nil {
			return err
		}
		found = true
	}
	if !found {
		return fmt.Errorf("Kiwi %s 缺少记录数组 %q", d.name, name)
	}
	if r.offset != len(data) {
		return fmt.Errorf("Kiwi %s 含有未读字节", d.name)
	}
	return nil
}

func (r *cursor) scanRecords(def *Definition, count uint32,
	visit func(*Definition, []byte, []EncodedField) error) error {
	// The message record array is the hot path of complete FIG Open.
	// Capture validated spans directly instead of dispatching a visitor
	// closure for each field. Preserve the same container/field budgets.
	if def.kind == kindMessage {
		var fields []EncodedField
		for range count {
			if r.containers >= maxItems && (!r.document || r.containers >= maxDocumentItems) {
				return fmt.Errorf("%w: Kiwi %s 容器数量超限", ErrLimit, def.name)
			}
			r.containers++
			fields = fields[:0]
			start := r.offset
			for {
				id, ok := r.shortTag()
				var err error
				if !ok {
					id, err = r.checkedUint32()
				}
				if err != nil {
					return err
				}
				if id == 0 {
					break
				}
				field := def.fieldByID(id)
				if field == nil {
					return fmt.Errorf("Kiwi %s 中的字段 %d 未在文件 schema 中定义", def.name, id)
				}
				from := r.offset
				if err := r.skip(field, 1); err != nil {
					return err
				}
				if len(fields) >= maxSchemaFields {
					return ErrLimit
				}
				fields = append(fields, EncodedField{Field: field, Data: r.data[from:r.offset]})
			}
			if err := visit(def, r.data[start:r.offset], fields); err != nil {
				return err
			}
		}
		return nil
	}
	var fields []EncodedField
	capture := func(field *Field, data []byte) error {
		if len(fields) >= maxSchemaFields {
			return ErrLimit
		}
		fields = append(fields, EncodedField{Field: field, Data: data})
		return nil
	}
	for range count {
		fields = fields[:0]
		start := r.offset
		if err := r.walk(def, 1, capture); err != nil {
			return err
		}
		if err := visit(def, r.data[start:r.offset], fields); err != nil {
			return err
		}
	}
	return nil
}

func (r *cursor) walk(def *Definition, depth int, visit func(*Field, []byte) error) error {
	if visit == nil {
		return r.skipRecord(def, depth)
	}
	if depth >= maxDepth {
		return fmt.Errorf("%w: Kiwi %s 嵌套深度 %d", ErrLimit, def.name, depth)
	}
	if r.containers >= maxItems && (!r.document || r.containers >= maxDocumentItems) {
		return fmt.Errorf("%w: Kiwi %s 容器数量超限", ErrLimit, def.name)
	}
	r.containers++
	if def.kind == kindStruct {
		for i := range def.fields {
			if err := r.walkField(&def.fields[i], depth, visit); err != nil {
				return err
			}
		}
		return nil
	}
	for {
		id, err := r.uint32()
		if id == 0 || err != nil {
			return err
		}
		field := def.fieldByID(id)
		if field == nil {
			return fmt.Errorf("Kiwi %s 中的字段 %d 未在文件 schema 中定义", def.name, id)
		}
		if err := r.walkField(field, depth, visit); err != nil {
			return err
		}
	}
}

func (r *cursor) walkField(field *Field, depth int, visit func(*Field, []byte) error) error {
	start := r.offset
	if err := r.skip(field, depth); err != nil {
		return err
	}
	if visit != nil {
		return visit(field, r.data[start:r.offset])
	}
	return nil
}

const (
	wireByte uint8 = iota + 1
	wireUint32
	wireUint64
	wireFloat
	wireString
	wireRecord
)

// Indexed schemas precompute the common scalar wire operations. The
// ordinary schema path retains the original dynamic dispatch.
func (r *cursor) skip(field *Field, depth int) error {
	switch field.wire {
	case wireByte:
		_, err := r.byte()
		return err
	case wireUint32:
		_, err := r.uint32()
		return err
	case wireUint64:
		_, err := r.uint64()
		return err
	case wireFloat:
		return r.skipFloat()
	case wireString:
		_, err := r.stringBytes()
		return err
	case wireRecord:
		return r.skipRecord(field.child, depth+1)
	}
	if !field.array {
		return r.skipValue(field, depth)
	}
	if field.typ == typeByte {
		// 字节块使用字节预算，不占用节点、字段数组的元素预算。
		length, err := r.uint32()
		if err != nil {
			return err
		}
		_, err = r.take(int(length))
		return err
	}
	count, err := r.count(field.maxArrayItems())
	if err != nil {
		return err
	}
	if field.typ == typeBool {
		// Each bool consumes one byte and all byte values were previously
		// accepted. Preserve the array budget while skipping the block at once.
		_, err := r.take(int(count))
		return err
	}
	if field.typ == typeFloat {
		return r.skipFloats(int(count))
	}
	if field.typ == typeInt || field.typ == typeUint || (field.child != nil && field.child.kind == kindEnum) {
		return r.skipUints(int(count))
	}
	for range count {
		if err := r.skipValue(field, depth); err != nil {
			return err
		}
	}
	return nil
}

func (r *cursor) skipValue(field *Field, depth int) error {
	switch field.typ {
	case typeBool, typeByte:
		_, err := r.byte()
		return err
	case typeUint, typeInt:
		_, err := r.uint32()
		return err
	case typeUint64, typeInt64:
		_, err := r.uint64()
		return err
	case typeFloat:
		return r.skipFloat()
	case typeString:
		_, err := r.stringBytes()
		return err
	default:
		if field.child.kind == kindEnum {
			_, err := r.uint32()
			return err
		}
		return r.skipRecord(field.child, depth+1)
	}
}

// skipRecord traverses a nested record that is not requested by a visitor.
// It retains the exact schema, depth, container, array and cancellation checks.
func (r *cursor) skipRecord(def *Definition, depth int) error {
	if depth >= maxDepth {
		return fmt.Errorf("%w: Kiwi %s 嵌套深度 %d", ErrLimit, def.name, depth)
	}
	if r.containers >= maxItems && (!r.document || r.containers >= maxDocumentItems) {
		return fmt.Errorf("%w: Kiwi %s 容器数量超限", ErrLimit, def.name)
	}
	r.containers++
	if def.kind == kindStruct {
		if def.floatFields > 0 {
			return r.skipFloats(def.floatFields)
		}
		if def.uintFields > 0 {
			return r.skipUints(def.uintFields)
		}
		for i := range def.fields {
			if err := r.skip(&def.fields[i], depth); err != nil {
				return err
			}
		}
		return nil
	}
	for {
		id, ok := r.shortTag()
		var err error
		if !ok {
			id, err = r.checkedUint32()
		}
		if id == 0 || err != nil {
			return err
		}
		field := def.fieldByID(id)
		if field == nil {
			return fmt.Errorf("Kiwi %s 中的字段 %d 未在文件 schema 中定义", def.name, id)
		}
		if err := r.skip(field, depth); err != nil {
			return err
		}
	}
}

func (f *Field) maxArrayItems() uint32 {
	if f.Name == "nodeChanges" {
		return MaxNodeRecords
	}
	return maxItems
}

// VisitRecords 逐条访问结构或消息数组，返回的记录切片与输入共用内存。
func (f *Field) VisitRecords(ctx context.Context, raw []byte, visit func(*Definition, []byte) error) error {
	if f.RecordArrayElement() == nil {
		return fmt.Errorf("Kiwi 字段 %q 不是记录数组", f.Name)
	}
	r := cursor{ctx: ctx, data: raw, document: f.Name == "nodeChanges"}
	count, err := r.count(f.maxArrayItems())
	if err != nil {
		return err
	}
	for range count {
		start := r.offset
		if err := r.walk(f.child, 0, nil); err != nil {
			return err
		}
		if err := visit(f.child, raw[start:r.offset]); err != nil {
			return err
		}
	}
	if r.offset != len(raw) {
		return errors.New("Kiwi 记录数组含有未读字节")
	}
	return nil
}

// EnumNames 读取枚举数组中的已知名称。
func (f *Field) EnumNames(ctx context.Context, raw []byte, limit uint32) ([]string, error) {
	if !f.array || f.child == nil || f.child.kind != kindEnum {
		return nil, fmt.Errorf("Kiwi 字段 %q 不是枚举数组", f.Name)
	}
	r := cursor{ctx: ctx, data: raw}
	count, err := r.count(limit)
	if err != nil {
		return nil, err
	}
	values := make([]string, 0, count)
	for range count {
		id, err := r.uint32()
		if err != nil {
			return nil, err
		}
		item := f.child.fieldByID(id)
		if item == nil {
			return nil, fmt.Errorf("Kiwi 字段 %q 的枚举值 %d 未定义", f.Name, id)
		}
		values = append(values, item.Name)
	}
	if r.offset != len(raw) {
		return nil, errors.New("Kiwi 枚举数组含有未读字节")
	}
	return values, nil
}

// RecordArrayElement 返回记录数组的元素类型，标量、枚举和单条记录返回 nil。
func (f *Field) RecordArrayElement() *Definition {
	if f == nil || !f.array || f.child == nil || f.child.kind == kindEnum {
		return nil
	}
	return f.child
}

// RecordDefinition 返回结构或消息值的类型，数组、标量与枚举返回 nil。
func (f *Field) RecordDefinition() *Definition {
	if f.array || f.child == nil || f.child.kind == kindEnum {
		return nil
	}
	return f.child
}

// EnumValue 保存枚举的原始值和文件 schema 中定义的名称。
type EnumValue struct {
	ID   uint32
	Name string
}

// Scalar 解码一个基础字段、枚举字段或字节块。
func (f *Field) Scalar(ctx context.Context, raw []byte) (any, error) {
	r := cursor{ctx: ctx, data: raw}
	if f.array && f.typ == typeByte {
		return r.bytesValue()
	}
	if f.array || f.RecordDefinition() != nil {
		return nil, fmt.Errorf("Kiwi 字段 %q 不是基础字段", f.Name)
	}
	return r.scalar(f)
}

func (r *cursor) bytesValue() ([]byte, error) {
	size, err := r.uint32()
	if err != nil {
		return nil, err
	}
	return r.take(int(size))
}

func (r *cursor) scalar(f *Field) (any, error) {
	switch f.typ {
	case typeBool:
		value, err := r.byte()
		return value != 0, err
	case typeByte:
		return r.byte()
	case typeUint:
		return r.uint32()
	case typeInt:
		value, err := r.uint32()
		return zigzag(value), err
	case typeUint64:
		return r.uint64()
	case typeInt64:
		value, err := r.uint64()
		return int64(value>>1) ^ -int64(value&1), err
	case typeFloat:
		return r.float32()
	case typeString:
		value, err := r.stringBytes()
		if err != nil {
			return nil, err
		}
		if utf8.Valid(value) {
			return string(value), nil
		}
		return strings.ToValidUTF8(string(value), "\uFFFD"), nil
	default:
		id, err := r.uint32()
		if err != nil {
			return nil, err
		}
		value := EnumValue{ID: id}
		if choice := f.child.fieldByID(id); choice != nil {
			value.Name = choice.Name
		}
		return value, nil
	}
}
