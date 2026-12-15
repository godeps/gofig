package kiwi

import (
	"bytes"
	"context"
	"errors"
	"io"
	"testing"
)

func TestProgressiveRecordEveryBoundary(t *testing.T) {
	child := &Definition{name: "Node", kind: kindMessage}
	child.byID = map[uint32]*Field{
		1:   {Name: "n", typ: typeUint, wire: wireUint32},
		2:   {Name: "s", typ: typeString, wire: wireString},
		3:   {Name: "f", typ: typeFloat, wire: wireFloat},
		4:   {Name: "a", typ: typeFloat, array: true},
		130: {Name: "b", typ: typeByte, array: true},
	}
	f := &Field{Name: "nodeChanges", array: true, child: child}
	other := &Field{Name: "opaque", typ: typeByte, array: true}
	m := &Definition{name: "Message", kind: kindMessage, byName: map[string]*Field{"nodeChanges": f}, byID: map[uint32]*Field{1: f, 2: other}}
	row := []byte{1, 255, 255, 255, 255, 15, 2, 'h', 'i', 0, 3, 1, 2, 3, 4, 4, 2, 0, 1, 2, 3, 4, 130, 1, 2, 4, 5, 0}
	raw := append([]byte{1, 1}, row...)
	raw = append(raw, 2, 3, 6, 7, 8, 0)
	scan := func(ctx context.Context, b []byte, progress <-chan int) ([]byte, error) {
		var out []byte
		err := m.ScanRecordArrayProgressive(ctx, b, progress, "nodeChanges", nil, func(_ *Definition, record []byte, fields []EncodedField) error {
			out = append(out, record...)
			for _, v := range fields {
				out = append(out, v.Data...)
			}
			return nil
		}, func(_ *Field, data []byte) error { out = append(out, data...); return nil })
		return out, err
	}
	want, err := scan(t.Context(), raw, nil)
	if err != nil {
		t.Fatal(err)
	}
	for split := 1; split < len(raw); split++ {
		progress := make(chan int, 2)
		progress <- split
		progress <- len(raw)
		close(progress)
		got, err := scan(t.Context(), raw, progress)
		if err != nil || !bytes.Equal(got, want) {
			t.Fatalf("boundary %d: %x, %v", split, got, err)
		}
		partial := make(chan int, 1)
		partial <- split
		close(partial)
		if _, err := scan(t.Context(), raw, partial); !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Fatalf("early close %d: %v", split, err)
		}
	}
	for _, n := range []int{-1, 0, len(raw) + 1} {
		ch := make(chan int, 1)
		ch <- n
		close(ch)
		if _, err := scan(t.Context(), raw, ch); !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Fatal(n, err)
		}
	}
	dst := make([]byte, len(raw))
	ch := make(chan int)
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer close(ch)
		for i, b := range raw {
			dst[i] = b
			ch <- i + 1
		}
	}()
	got, err := scan(t.Context(), dst, ch)
	if err != nil || !bytes.Equal(got, want) {
		t.Fatal(err)
	}
	<-done
	ctx, cancel := context.WithCancel(t.Context())
	wait := make(chan int)
	go func() { wait <- 1; cancel() }()
	if _, err = scan(ctx, raw, wait); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
