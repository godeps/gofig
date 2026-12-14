package kiwi

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"math/rand"
	"testing"
)

func TestIndexedWireMatchesDynamic(t *testing.T) {
	enum := &Definition{kind: kindEnum, name: "Choice"}
	child := &Definition{kind: kindMessage, name: "Nested"}
	child.fields = []Field{{Name: "enum", id: 1, typ: 0, child: enum}, {Name: "float", id: 2, typ: typeFloat}, {Name: "bool", id: 3, typ: typeBool}}
	child.byID = map[uint32]*Field{1: &child.fields[0], 2: &child.fields[1], 3: &child.fields[2]}
	fields := []Field{{Name: "byte", typ: typeByte}, {Name: "bool", typ: typeBool}, {Name: "uint", typ: typeUint}, {Name: "int", typ: typeInt}, {Name: "long", typ: typeUint64}, {Name: "float", typ: typeFloat}, {Name: "str", typ: typeString}, {Name: "choice", typ: 0, child: enum}, {Name: "record", typ: 0, child: child}}
	kinds := []uint8{wireByte, wireByte, wireUint32, wireUint32, wireUint64, wireFloat, wireString, wireUint32, wireRecord}
	rng := rand.New(rand.NewSource(671))
	for i := 0; i < 20000; i++ {
		n := rng.Intn(len(fields))
		old, new := fields[n], fields[n]
		new.wire = kinds[n]
		var raw []byte
		switch n {
		case 0, 1:
			raw = []byte{byte(rng.Intn(256))}
		case 2, 3, 7:
			raw = binary.AppendUvarint(nil, uint64(rng.Uint32()))
		case 4:
			raw = binary.AppendUvarint(nil, rng.Uint64())
		case 5:
			raw = []byte{1, 2, 3, 4}
			if i%3 == 0 {
				raw = []byte{0}
			}
		case 6:
			raw = append([]byte("text"), 0)
		case 8:
			raw = []byte{1, 8, 2, 1, 2, 3, 4, 3, 1, 0}
		}
		if i%5 == 0 {
			raw = raw[:rng.Intn(len(raw)+1)]
		} else if i%11 == 0 {
			raw = append(raw, bytes.Repeat([]byte{0xff}, 5)...)
		}
		ctx := t.Context()
		if i%13 == 0 {
			c, cancel := context.WithCancel(ctx)
			cancel()
			ctx = c
		}
		reads := uint32(rng.Intn(2048))
		a, b := cursor{ctx: ctx, data: raw, reads: reads}, cursor{ctx: ctx, data: raw, reads: reads}
		e1, e2 := a.skip(&old, 0), b.skip(&new, 0)
		if (e1 == nil) != (e2 == nil) || errors.Is(e1, io.ErrUnexpectedEOF) != errors.Is(e2, io.ErrUnexpectedEOF) || errors.Is(e1, context.Canceled) != errors.Is(e2, context.Canceled) {
			t.Fatal(i, n, raw, e1, e2)
		}
		if a.offset != b.offset || a.reads != b.reads || a.items != b.items || a.containers != b.containers {
			t.Fatal("cursor accounting differs", i, n, a, b)
		}
	}
}

func TestFastFloatSkipMatchesScalar(t *testing.T) {
	for _, raw := range [][]byte{{0}, {1, 2, 3, 4}, {1, 2, 3}, {}, {0, 8, 9, 10}, {1, 2, 3, 4, 5}} {
		for _, reads := range []uint32{0, 1, 10, 1022, 1023, 1024, 1025, ^uint32(0)} {
			for _, cancelled := range []bool{false, true} {
				ctx, cancel := context.WithCancel(t.Context())
				if cancelled {
					cancel()
				}
				a, b := cursor{ctx: ctx, data: raw, reads: reads}, cursor{ctx: ctx, data: raw, reads: reads}
				first, e1 := a.byte()
				if e1 == nil && first != 0 {
					_, e1 = a.take(3)
				}
				e2 := b.skipFloat()
				cancel()
				if (e1 == nil) != (e2 == nil) || errors.Is(e1, context.Canceled) != errors.Is(e2, context.Canceled) || a.offset != b.offset || a.reads != b.reads {
					t.Fatal(raw, reads, cancelled, e1, e2, a.offset, b.offset, a.reads, b.reads)
				}
			}
		}
	}
}
