package kiwi

import (
	"context"
	"errors"
	"testing"
)

func TestFixedStructReaders(t *testing.T) {
	d := &Definition{kind: kindStruct, fields: []Field{{Name: "x", typ: typeFloat}, {Name: "y", typ: typeFloat}}, floatFields: 2}
	var dst [2]float32
	names := []string{"x", "y"}
	if ok, err := d.ReadFloatTuple(t.Context(), []byte{127, 0, 0, 0, 0}, names, dst[:]); !ok || err != nil || dst != [2]float32{1, 0} {
		t.Fatal(dst, ok, err)
	}
	if ok, _ := d.ReadFloatTuple(t.Context(), nil, []string{"y", "x"}, dst[:]); ok || dst[0] != 1 {
		t.Fatal("unexpected schema match")
	}
	for _, raw := range [][]byte{{1, 2}, {0, 0, 0}} {
		if ok, err := d.ReadFloatTuple(t.Context(), raw, names, dst[:]); !ok || err == nil {
			t.Fatal("invalid tuple", raw)
		}
	}
	pair := &Definition{kind: kindStruct, fields: []Field{{Name: "a", typ: typeUint}, {Name: "b", typ: typeUint}}, uintFields: 2}
	a, b, ok, e := pair.ReadUintPair(t.Context(), []byte{128, 1, 4}, "a", "b")
	if !ok || e != nil || a != 128 || b != 4 {
		t.Fatal(a, b, ok, e)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, _, e = pair.ReadUintPair(ctx, []byte{0, 1}, "a", "b"); !errors.Is(e, context.Canceled) {
		t.Fatal(e)
	}
	if _, _, ok, e = pair.ReadUintPair(t.Context(), []byte{0, 1, 2}, "a", "b"); !ok || e == nil {
		t.Fatal("accepted trailing bytes")
	}
	pair.fields[0].typ = typeInt
	if _, _, ok, _ = pair.ReadUintPair(t.Context(), nil, "a", "b"); ok {
		t.Fatal("accepted signed field")
	}
}
