package kiwi

import (
	"context"
	"fmt"
)

// DecodeValue 解码需要保留的动态字段。预算限制记录、字段和数组元素的累计数量。
// 字节数组共用输入内存，调用方应只读。枚举返回 schema 中定义的名称。
func (f *Field) DecodeValue(ctx context.Context, raw []byte, budget int) (any, error) {
	r := valueReader{cursor: cursor{ctx: ctx, data: raw}, remaining: budget}
	value, err := r.field(f, 0)
	if err == nil && r.offset != len(raw) {
		err = fmt.Errorf("Kiwi 字段 %q 含有未读字节", f.Name)
	}
	return value, err
}

type valueReader struct {
	cursor
	remaining int
}

func (r *valueReader) field(f *Field, depth int) (any, error) {
	if !f.array {
		return r.element(f, depth)
	}
	if f.typ == typeByte {
		if r.remaining < 1 {
			return nil, ErrLimit
		}
		r.remaining--
		return r.bytesValue()
	}
	count, err := r.count(f.maxArrayItems())
	if err != nil {
		return nil, err
	}
	if int(count) > r.remaining || int(count) > len(r.data)-r.offset {
		return nil, ErrLimit
	}
	result := make([]any, 0, count)
	for range count {
		value, err := r.element(f, depth)
		if err != nil {
			return nil, err
		}
		result = append(result, value)
	}
	return result, nil
}

func (r *valueReader) element(f *Field, depth int) (any, error) {
	if r.remaining < 1 || depth >= maxDepth {
		return nil, ErrLimit
	}
	r.remaining--
	if f.child != nil && f.child.kind != kindEnum {
		return r.record(f.child, depth+1)
	}
	value, err := r.scalar(f)
	if err != nil {
		return nil, err
	}
	if choice, ok := value.(EnumValue); ok {
		if choice.Name == "" {
			return nil, fmt.Errorf("Kiwi 字段 %q 的枚举值 %d 未定义", f.Name, choice.ID)
		}
		return choice.Name, nil
	}
	return value, nil
}

func (r *valueReader) record(def *Definition, depth int) (map[string]any, error) {
	result := make(map[string]any)
	read := func(field *Field) error {
		if _, exists := result[field.Name]; exists {
			return fmt.Errorf("Kiwi %s 字段 %q 重复", def.name, field.Name)
		}
		if r.remaining < 1 || depth >= maxDepth {
			return ErrLimit
		}
		r.remaining--
		value, err := r.field(field, depth)
		if err == nil {
			result[field.Name] = value
		}
		return err
	}
	if def.kind == kindStruct {
		for i := range def.fields {
			if err := read(&def.fields[i]); err != nil {
				return nil, err
			}
		}
		return result, nil
	}
	for {
		id, err := r.uint32()
		if err != nil || id == 0 {
			return result, err
		}
		field := def.fieldByID(id)
		if field == nil {
			return nil, fmt.Errorf("Kiwi %s 中的字段 %d 未在文件 schema 中定义", def.name, id)
		}
		if err := read(field); err != nil {
			return nil, err
		}
	}
}
