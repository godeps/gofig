package kiwi

import (
	"bytes"
	"encoding/binary"
	"math/rand"
	"testing"
)

func TestDirectRecordScanMatchesVisitor(t *testing.T) {
	d := &Definition{name: "TestMessage", kind: kindMessage}
	d.fields = []Field{{Name: "id", id: 1, typ: typeUint}, {Name: "values", id: 2, typ: typeFloat, array: true}, {Name: "label", id: 3, typ: typeString}}
	d.byID = map[uint32]*Field{1: &d.fields[0], 2: &d.fields[1], 3: &d.fields[2]}
	rng := rand.New(rand.NewSource(45))
	for n := 0; n < 1000; n++ {
		count := 1 + rng.Intn(30)
		var raw []byte
		for range count {
			raw = append(raw, 1)
			raw = binary.AppendUvarint(raw, uint64(rng.Uint32()))
			raw = append(raw, 2, 3, 0, 1, 0, 0, 0, 0, 3, 'a', 'b', 0, 0)
		}
		if n%3 == 0 && len(raw) > 0 {
			raw = raw[:rng.Intn(len(raw))]
		}
		if n%7 == 0 && len(raw) > 0 {
			raw[rng.Intn(len(raw))] = 255
		}
		a, b := cursor{ctx: t.Context(), data: raw}, cursor{ctx: t.Context(), data: raw}
		var expected, actual [][]byte
		var expectedFields, actualFields []string
		var oldErr error
		for range count {
			start := a.offset
			oldErr = a.walk(d, 1, func(f *Field, raw []byte) error {
				expectedFields = append(expectedFields, f.Name+":"+string(raw))
				return nil
			})
			if oldErr != nil {
				break
			}
			expected = append(expected, raw[start:a.offset])
		}
		newErr := b.scanRecords(d, uint32(count), func(_ *Definition, raw []byte, fields []EncodedField) error {
			actual = append(actual, raw)
			for _, f := range fields {
				actualFields = append(actualFields, f.Field.Name+":"+string(f.Data))
			}
			return nil
		})
		if (oldErr == nil) != (newErr == nil) || len(expected) != len(actual) {
			t.Fatal(n, oldErr, newErr, len(expected), len(actual))
		}
		for i := range actual {
			if !bytes.Equal(actual[i], expected[i]) {
				t.Fatal("record changed")
			}
		}
		if oldErr == nil {
			if a.offset != b.offset || a.items != b.items || a.containers != b.containers || a.reads != b.reads {
				t.Fatal("cursor accounting changed")
			}
			if len(expectedFields) != len(actualFields) {
				t.Fatal("field count changed")
			}
			for i := range actualFields {
				if actualFields[i] != expectedFields[i] {
					t.Fatal("field changed")
				}
			}
		}
	}
}
