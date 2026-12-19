package kiwi

import (
	"context"
	"fmt"
)

// ReadFloatTuple decodes a fixed float struct only if the schema has the
// requested field order. A non-match leaves dst untouched for dynamic lookup.
func (d *Definition) ReadFloatTuple(ctx context.Context, raw []byte, names []string, dst []float32) (bool, error) {
	if d == nil || d.floatFields == 0 || d.floatFields != len(names) || len(names) != len(dst) {
		return false, nil
	}
	for i, n := range names {
		if d.fields[i].Name != n {
			return false, nil
		}
	}
	r := cursor{ctx: ctx, data: raw}
	for i := range dst {
		v, err := r.float32()
		if err != nil {
			return true, err
		}
		dst[i] = v
	}
	if r.offset != len(raw) {
		return true, fmt.Errorf("Kiwi %s 含有未读字节", d.name)
	}
	return true, nil
}

// ReadUintPair is the two-uint equivalent of ReadFloatTuple.
func (d *Definition) ReadUintPair(ctx context.Context, raw []byte, first, second string) (uint32, uint32, bool, error) {
	if d == nil || d.uintFields != 2 || d.fields[0].typ != typeUint || d.fields[1].typ != typeUint || d.fields[0].Name != first || d.fields[1].Name != second {
		return 0, 0, false, nil
	}
	r := cursor{ctx: ctx, data: raw}
	a, err := r.uint32()
	if err != nil {
		return 0, 0, true, err
	}
	b, err := r.uint32()
	if err != nil {
		return 0, 0, true, err
	}
	if r.offset != len(raw) {
		return 0, 0, true, fmt.Errorf("Kiwi %s 含有未读字节", d.name)
	}
	return a, b, true, nil
}
