package kiwi

import (
	"bytes"
	"encoding/binary"
	"errors"
	"runtime"
	"testing"
)

func TestWindowScanMatchesSerial(t *testing.T) {
	old := runtime.GOMAXPROCS(4)
	defer runtime.GOMAXPROCS(old)
	def := &Definition{name: "Node", kind: kindMessage, byID: map[uint32]*Field{1: {wire: wireUint32}, 2: {wire: wireUint32}, 3: {array: true, typ: typeByte}}}
	def.byID[1] = &Field{wire: wireRecord, child: &Definition{kind: kindStruct, uintFields: 2, fields: []Field{{wire: wireUint32}, {wire: wireUint32}}}}
	const count = 65536
	var data []byte
	for i := range count {
		data = append(data, 1, 1, 1, 2, 0, 3)
		n := 128
		if i == 900 {
			n = 180000
		}
		data = binary.AppendUvarint(data, uint64(n))
		off := len(data)
		data = append(data, make([]byte, n)...)
		if i == 900 {
			copy(data[off+100000:], []byte{0, 1, 1, 1, 2, 0, 3})
		}
		data = append(data, 0)
	}
	for _, input := range [][]byte{data, data[:len(data)-1]} {
		a := cursor{ctx: t.Context(), data: input, document: true}
		b := a
		var rows [][]byte
		err := a.scanRecords(def, count, func(_ *Definition, raw []byte, _ []EncodedField) error { rows = append(rows, raw); return nil })
		i := 0
		got := b.scanWindowed(def, count, func(_ *Definition, raw []byte, f []EncodedField) error {
			if i >= len(rows) || !bytes.Equal(rows[i], raw) || len(f) != 3 {
				t.Fatalf("row %d", i)
			}
			i++
			return nil
		})
		if !errors.Is(got, err) || len(rows) != i || a.items != b.items || a.containers != b.containers || a.offset != b.offset {
			t.Fatalf("serial %v window %v rows %d/%d", err, got, len(rows), i)
		}
	}
	c := cursor{ctx: t.Context(), data: data, document: true, containers: maxDocumentItems - 2}
	if e := c.scanWindowed(def, count, func(*Definition, []byte, []EncodedField) error { return nil }); !errors.Is(e, ErrLimit) {
		t.Fatal(e)
	}
}
