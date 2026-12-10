package design

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"io"
	"testing"
)

func packedFixture(tb testing.TB, count int) *Document {
	tb.Helper()
	d, e := New("Packed")
	if e != nil {
		tb.Fatal(e)
	}
	page := d.Pages()[0].ID
	for i := 0; i < count; i++ {
		_, e = d.Add(Node{Type: "RECTANGLE", Parent: page, Name: fmt.Sprintf("Layer %06d", i), X: float32(i % 100), Y: float32(i / 100), Width: 100, Height: 40})
		if e != nil {
			tb.Fatal(e)
		}
	}
	return d
}
func TestPackedArchiveLogicalEquivalence(t *testing.T) {
	ctx := t.Context()
	d := packedFixture(t, 5000)
	var legacy, packed, again bytes.Buffer
	if e := d.WriteLegacyArchive(ctx, &legacy); e != nil {
		t.Fatal(e)
	}
	if e := d.WriteArchive(ctx, &packed); e != nil {
		t.Fatal(e)
	}
	if e := d.WriteArchive(ctx, &again); e != nil || !bytes.Equal(packed.Bytes(), again.Bytes()) {
		t.Fatal("packed archive is not deterministic", e)
	}
	z, e := zip.NewReader(bytes.NewReader(packed.Bytes()), int64(packed.Len()))
	if e != nil {
		t.Fatal(e)
	}
	if len(z.File) > 10 {
		t.Fatalf("expected grouped entries, got %d", len(z.File))
	}
	expected, e := d.Revision(ctx)
	if e != nil {
		t.Fatal(e)
	}
	for _, b := range [][]byte{legacy.Bytes(), packed.Bytes()} {
		opened, e := OpenArchive(ctx, bytes.NewReader(b), int64(len(b)))
		if e != nil {
			t.Fatal(e)
		}
		r, e := opened.Revision(ctx)
		if e != nil || r != expected || opened.NodeCount() != d.NodeCount() {
			t.Fatal("logical revision mismatch", e)
		}
	}
	t.Logf("legacy %d bytes / packed %d bytes / %d packed entries", legacy.Len(), packed.Len(), len(z.File))
}
func TestPackedArchiveRejectsMalformedBlocks(t *testing.T) {
	ctx := t.Context()
	create := func(index string, block []byte, extra bool) []byte {
		var buf bytes.Buffer
		z := zip.NewWriter(&buf)
		for name, raw := range map[string][]byte{packedIndexName: []byte(index), packedBlockName(0): block, "manifest.json": []byte(`{"formatVersion":1,"dataVersion":1,"documentId":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","requiredFeatures":[]}`)} {
			w, e := z.Create(name)
			if e != nil {
				t.Fatal(e)
			}
			if _, e = w.Write(raw); e != nil {
				t.Fatal(e)
			}
		}
		if extra {
			w, e := z.Create("nodes/aa/aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa.json")
			if e != nil {
				t.Fatal(e)
			}
			_, _ = io.WriteString(w, "{}")
		}
		if e := z.Close(); e != nil {
			t.Fatal(e)
		}
		return buf.Bytes()
	}
	for _, tc := range []struct {
		name, index string
		data        []byte
		extra       bool
	}{
		{"unsupported version", `{"archiveVersion":99,"nodeEncoding":"length-prefixed-json/v1","nodeCount":1,"blockCount":1}`, []byte{1, 0, 0, 0, 'x'}, false},
		{"oversized length", `{"archiveVersion":2,"nodeEncoding":"length-prefixed-json/v1","nodeCount":1,"blockCount":1}`, []byte{255, 255, 255, 255}, false},
		{"mixed storage", `{"archiveVersion":2,"nodeEncoding":"length-prefixed-json/v1","nodeCount":1,"blockCount":1}`, []byte{1, 0, 0, 0, 'x'}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := create(tc.index, tc.data, tc.extra)
			if _, e := OpenArchive(ctx, bytes.NewReader(raw), int64(len(raw))); e == nil {
				t.Fatal("malformed archive accepted")
			}
		})
	}
}
func BenchmarkPackedArchive(b *testing.B) {
	ctx := context.Background()
	d := packedFixture(b, 10000)
	for _, mode := range []string{"legacy", "packed"} {
		b.Run(mode+"/write", func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				var e error
				if mode == "legacy" {
					e = d.WriteLegacyArchive(ctx, io.Discard)
				} else {
					e = d.WriteArchive(ctx, io.Discard)
				}
				if e != nil {
					b.Fatal(e)
				}
			}
		})
		var raw bytes.Buffer
		var e error
		if mode == "legacy" {
			e = d.WriteLegacyArchive(ctx, &raw)
		} else {
			e = d.WriteArchive(ctx, &raw)
		}
		if e != nil {
			b.Fatal(e)
		}
		b.Run(mode+"/open", func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if _, e := OpenArchive(ctx, bytes.NewReader(raw.Bytes()), int64(raw.Len())); e != nil {
					b.Fatal(e)
				}
			}
		})
	}
}
