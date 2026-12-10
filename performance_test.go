package fig

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func BenchmarkDesignOpen(b *testing.B) {
	for _, name := range []string{"slots", "gold-preview", "material3", "nuxtui"} {
		b.Run(name, func(b *testing.B) {
			raw, err := os.ReadFile(filepath.Join("testdata", "fixtures", name+".fig"))
			if os.IsNotExist(err) {
				b.Skip("optional fixture missing")
			}
			if err != nil {
				b.Fatal(err)
			}
			b.SetBytes(int64(len(raw)))
			b.ReportAllocs()
			for b.Loop() {
				if _, err := Open(b.Context(), bytes.NewReader(raw), int64(len(raw))); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
func BenchmarkSmallDesignEdit(b *testing.B) {
	for _, count := range []int{1, 10, 100, 1000} {
		b.Run(stringCount(count), func(b *testing.B) {
			ctx := b.Context()
			d, err := New(ctx, "Benchmark")
			if err != nil {
				b.Fatal(err)
			}
			page := d.Pages()[0]
			var last ID
			for i := 0; i < count; i++ {
				last, err = d.AddLayer(ctx, LayerSpec{Parent: page, Kind: "RECTANGLE", Name: "original", Bounds: Bounds{Width: 20, Height: 20}})
				if err != nil {
					b.Fatal(err)
				}
			}
			var data bytes.Buffer
			if err = d.Write(ctx, &data); err != nil {
				b.Fatal(err)
			}
			raw := data.Bytes()
			b.ReportAllocs()
			for b.Loop() {
				d, err := Open(ctx, bytes.NewReader(raw), int64(len(raw)))
				if err != nil {
					b.Fatal(err)
				}
				if err = d.Edit(func(draft *Document) error { return draft.Rename(ctx, last, "modified") }); err != nil {
					b.Fatal(err)
				}
				if err = d.Write(ctx, io.Discard); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
func stringCount(n int) string {
	switch n {
	case 1:
		return "1"
	case 10:
		return "10"
	case 100:
		return "100"
	default:
		return "1000"
	}
}
