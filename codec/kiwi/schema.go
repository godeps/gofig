package kiwi

import (
	"context"
	"errors"
	"fmt"
	"unicode/utf8"
)

const (
	kindEnum byte = iota
	kindStruct
	kindMessage
)

const (
	typeBool   int32 = ^0
	typeByte   int32 = ^1
	typeInt    int32 = ^2
	typeUint   int32 = ^3
	typeFloat  int32 = ^4
	typeString int32 = ^5
	typeInt64  int32 = ^6
	typeUint64 int32 = ^7
)

const (
	maxDefinitions  = 16 << 10
	maxSchemaFields = 1 << 16
)

// Schema 保存二进制 schema 中解析出的类型。
type Schema struct {
	definitions map[string]*Definition
}

// Definition 是 schema 中的一种结构、消息或枚举。
type Definition struct {
	name        string
	kind        byte
	fields      []Field
	byID        map[uint32]*Field
	denseID     []*Field
	byName      map[string]*Field
	floatFields int
	uintFields  int
}

// Field 表示消息字段或结构成员。枚举成员也用它保存名称和值。
type Field struct {
	Name  string
	id    uint32
	array bool
	typ   int32
	child *Definition
	wire  uint8
}

// DecodeSchema 从已解压的二进制 schema 解析字段名和类型。
func DecodeSchema(ctx context.Context, data []byte) (*Schema, error) {
	return decodeSchema(ctx, data, false)
}

// DecodeIndexedSchema compiles dense field dispatch for high-volume record
// traversal. Small documents can skip this fixed schema preparation cost.
func DecodeIndexedSchema(ctx context.Context, data []byte) (*Schema, error) {
	return decodeSchema(ctx, data, true)
}

func decodeSchema(ctx context.Context, data []byte, indexed bool) (*Schema, error) {
	r := cursor{ctx: ctx, data: data}
	count, err := r.count(maxDefinitions)
	if err != nil {
		return nil, err
	}
	schema := Schema{definitions: make(map[string]*Definition, count)}
	definitions := make([]Definition, count)
	remaining := uint32(maxSchemaFields)
	for i := range definitions {
		def := &definitions[i]
		if err := readDefinition(&r, def, remaining, indexed); err != nil {
			return nil, fmt.Errorf("Kiwi 类型 %d: %w", i, err)
		}
		remaining -= uint32(len(def.fields))
		if _, exists := schema.definitions[def.name]; exists {
			return nil, fmt.Errorf("重复的 Kiwi 类型 %q", def.name)
		}
		schema.definitions[def.name] = def
	}
	for i := range definitions {
		def := &definitions[i]
		for j := range def.fields {
			field := &def.fields[j]
			if def.kind == kindEnum {
				continue
			}
			if field.typ >= 0 {
				if int(field.typ) >= len(definitions) {
					return nil, fmt.Errorf("Kiwi 字段 %s.%s 引用了不存在的类型", def.name, field.Name)
				}
				field.child = &definitions[field.typ]
			} else if field.typ < typeUint64 {
				return nil, fmt.Errorf("Kiwi 字段 %s.%s 使用了未知基础类型", def.name, field.Name)
			}
		}
	}
	if indexed {
		for i := range definitions {
			d := &definitions[i]
			if d.kind == kindEnum {
				continue
			}
			for j := range d.fields {
				f := &d.fields[j]
				if f.array {
					continue
				}
				switch f.typ {
				case typeBool, typeByte:
					f.wire = wireByte
				case typeInt, typeUint:
					f.wire = wireUint32
				case typeInt64, typeUint64:
					f.wire = wireUint64
				case typeFloat:
					f.wire = wireFloat
				case typeString:
					f.wire = wireString
				default:
					if f.child.kind == kindEnum {
						f.wire = wireUint32
					} else {
						f.wire = wireRecord
					}
				}
			}
		}
		for i := range definitions {
			d := &definitions[i]
			if d.kind != kindStruct || len(d.fields) == 0 {
				continue
			}
			count := 0
			for _, f := range d.fields {
				if f.array || f.typ != typeFloat {
					count = 0
					break
				}
				count++
			}
			d.floatFields = count
			count = 0
			for _, f := range d.fields {
				if f.array || f.wire != wireUint32 {
					count = 0
					break
				}
				count++
			}
			d.uintFields = count
		}
	}
	if r.offset != len(data) {
		return nil, errors.New("Kiwi schema 含有未读字节")
	}
	return &schema, nil
}

func readDefinition(r *cursor, def *Definition, remaining uint32, indexed bool) error {
	name, err := schemaName(r)
	if err != nil {
		return err
	}
	kind, err := r.byte()
	if err != nil {
		return err
	}
	if kind > kindMessage {
		return errors.New("无效的 Kiwi 类型")
	}
	count, err := r.count(remaining)
	if err != nil {
		return err
	}
	// 每个字段至少包含名称、末尾零字节、类型、标志和值。
	if count > uint32((len(r.data)-r.offset)/5) {
		return errors.New("Kiwi schema 字段数超过剩余数据")
	}
	def.name = name
	def.kind = kind
	def.fields = make([]Field, count)
	def.byName = make(map[string]*Field, count)
	if kind != kindStruct {
		def.byID = make(map[uint32]*Field, count)
	}
	for i := range def.fields {
		field := &def.fields[i]
		if err := readSchemaField(r, field); err != nil {
			return err
		}
		if _, exists := def.byName[field.Name]; exists {
			return fmt.Errorf("重复的 Kiwi 字段名 %q", field.Name)
		}
		def.byName[field.Name] = field
		if def.byID == nil {
			continue
		}
		// 枚举允许多个名字指向同一个值，读取时沿用上游的最后一个名字。
		if def.kind == kindMessage && (field.id == 0 || def.byID[field.id] != nil) {
			return fmt.Errorf("无效或重复的 Kiwi 字段编号 %d", field.id)
		}
		def.byID[field.id] = field
	}
	// Compile a bounded dense dispatch table only for reasonably compact
	// schemas. Sparse or huge field numbers retain the original map.
	if indexed && len(def.byID) > 0 {
		var largest uint32
		for id := range def.byID {
			largest = max(largest, id)
		}
		if largest < 4096 && uint64(largest)+1 <= uint64(len(def.byID))*4 {
			def.denseID = make([]*Field, int(largest)+1)
			for id, f := range def.byID {
				def.denseID[id] = f
			}
		}
	}
	return nil
}

func (d *Definition) fieldByID(id uint32) *Field {
	if d.denseID != nil {
		if uint64(id) < uint64(len(d.denseID)) {
			return d.denseID[id]
		}
		return nil
	}
	return d.byID[id]
}

func readSchemaField(r *cursor, field *Field) error {
	name, err := schemaName(r)
	if err != nil {
		return err
	}
	typ, err := r.uint32()
	if err != nil {
		return err
	}
	flags, err := r.byte()
	if err != nil {
		return err
	}
	id, err := r.uint32()
	if err != nil {
		return err
	}
	*field = Field{Name: name, typ: zigzag(typ), array: flags&1 != 0, id: id}
	return nil
}

func schemaName(r *cursor) (string, error) {
	raw, err := r.stringBytes()
	if err != nil {
		return "", err
	}
	if len(raw) == 0 || !utf8.Valid(raw) {
		return "", errors.New("无效的 Kiwi 类型或字段名称")
	}
	return string(raw), nil
}

// Message 返回指定的消息类型。
func (s *Schema) Message(name string) (*Definition, error) {
	def := s.definitions[name]
	if def == nil || def.kind != kindMessage {
		return nil, fmt.Errorf("Kiwi schema 缺少消息 %q", name)
	}
	return def, nil
}
