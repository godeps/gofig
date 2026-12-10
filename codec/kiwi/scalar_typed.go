package kiwi

import (
	"context"
	"fmt"
	"strings"
	"unicode/utf8"
)

// ReadScalar decodes typed scalar values directly into the caller's result.
// The public dynamic Scalar API remains unchanged. The fallback also retains
// its behavior for an incompatible field or an uncommon requested type.
func ReadScalar[T any](ctx context.Context, f *Field, raw []byte) (T, error) {
	var value T
	r := cursor{ctx: ctx, data: raw}
	if f.array {
		if f.typ == typeByte {
			if p, ok := any(&value).(*[]byte); ok {
				b, e := r.bytesValue()
				*p = b
				return value, e
			}
		}
	} else {
		switch p := any(&value).(type) {
		case *bool:
			if f.typ == typeBool {
				v, e := r.byte()
				*p = v != 0
				return value, e
			}
		case *uint32:
			if f.typ == typeUint {
				v, e := r.uint32()
				*p = v
				return value, e
			}
		case *int32:
			if f.typ == typeInt {
				v, e := r.uint32()
				*p = zigzag(v)
				return value, e
			}
		case *float32:
			if f.typ == typeFloat {
				v, e := r.float32()
				*p = v
				return value, e
			}
		case *string:
			if f.typ == typeString {
				b, e := r.stringBytes()
				if e != nil {
					return value, e
				}
				if utf8.Valid(b) {
					*p = string(b)
				} else {
					*p = strings.ToValidUTF8(string(b), "\uFFFD")
				}
				return value, nil
			}
		case *EnumValue:
			if f.child != nil && f.child.kind == kindEnum {
				id, e := r.uint32()
				if e != nil {
					return value, e
				}
				p.ID = id
				if choice := f.child.fieldByID(id); choice != nil {
					p.Name = choice.Name
				}
				return value, nil
			}
		}
	}
	dynamic, e := f.Scalar(ctx, raw)
	if e != nil {
		return value, e
	}
	if typed, ok := dynamic.(T); ok {
		return typed, nil
	}
	return value, fmt.Errorf("Kiwi 值类型不符: %T", dynamic)
}
