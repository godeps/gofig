//go:build gofig_native && cgo

package preview

import (
	"bytes"
	"os"
	"testing"

	figcodec "github.com/godeps/gofig/codec"
	figrender "github.com/godeps/gofig/render"
)

func localTextFixture(t testing.TB, count int) (*figcodec.Document, []figcodec.ID, figcodec.ID, Viewport, *figrender.Renderer) {
	t.Helper()
	font := os.Getenv("GOFIG_TEST_FONT")
	if font == "" {
		t.Skip("GOFIG_TEST_FONT required")
	}
	r, e := figrender.NewRenderer([]string{font})
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(r.Close)
	ctx := t.Context()
	d, e := figcodec.NewDocument(ctx, "Layout islands")
	if e != nil {
		t.Fatal(e)
	}
	ids := make([]figcodec.ID, 0, count)
	var text figcodec.ID
	for i := 0; i < count; i++ {
		stack := figcodec.StackLayout{Direction: "VERTICAL", PrimarySize: "RESIZE_TO_FIT", CounterSize: "FIXED", Gap: 4}
		frame, e := d.AddLayer(ctx, figcodec.LayerSpec{Kind: "FRAME", Name: "Island", Parent: d.Pages()[0], Bounds: figcodec.Bounds{X: float32(i%8) * 120, Y: float32(i/8) * 120, Width: 112, Height: 40}, Layout: figcodec.LayerLayout{Stack: &stack}})
		if e != nil {
			t.Fatal(e)
		}
		ids = append(ids, frame)
		for j := 0; j < 3; j++ {
			color := figcodec.Color{R: .2, G: .3, B: .5, A: 1}
			id, e := d.AddLayer(ctx, figcodec.LayerSpec{Kind: "TEXT", Name: "Label", Text: "Local text", FontFamily: "DejaVu Sans", FontStyle: "Regular", FontSize: 14, TextAutoResize: "WIDTH_AND_HEIGHT", Parent: frame, Bounds: figcodec.Bounds{Width: 60, Height: 18}, Solid: &color})
			if e != nil {
				t.Fatal(e)
			}
			if i == 0 && j == 0 {
				text = id
			}
		}
	}
	return d, ids, text, Viewport{Bounds: figcodec.Bounds{Width: 960, Height: float32((count+7)/8) * 120}, Width: 960, Height: ((count + 7) / 8) * 120}, r
}
func TestLayoutSessionTextAndAutoLayoutPixels(t *testing.T) {
	d, ids, text, v, r := localTextFixture(t, 4)
	s := NewLayoutSession(d, r)
	for i, label := range []string{"Local text", "Short", "Different longer text", "Short"} {
		if e := d.SetText(t.Context(), text, label); e != nil {
			t.Fatal(e)
		}
		got, e := s.SelectionFrame(t.Context(), ids, v)
		if e != nil {
			t.Fatal(e)
		}
		want, e := NewLayoutView(d, r).SelectionFrame(t.Context(), ids, v)
		if e != nil {
			t.Fatal(e)
		}
		a, e := r.PNG(t.Context(), got)
		if e != nil {
			t.Fatal(e)
		}
		b, e := r.PNG(t.Context(), want)
		if e != nil {
			t.Fatal(e)
		}
		if !bytes.Equal(a, b) {
			t.Fatal("layout cache rendered stale pixels")
		}
		if !s.last.Eligible || i > 0 && s.last.FullReset {
			t.Fatalf("local text layout fallback: %+v", s.last)
		}
	}
}
func BenchmarkLayoutSessionText(b *testing.B) {
	for _, mode := range []string{"fresh", "session"} {
		b.Run(mode, func(b *testing.B) {
			d, ids, text, v, r := localTextFixture(b, 32)
			s := NewLayoutSession(d, r)
			if _, e := s.SelectionFrame(b.Context(), ids, v); e != nil {
				b.Fatal(e)
			}
			i := 0
			b.ReportAllocs()
			for b.Loop() {
				label := "Short"
				if i%2 == 0 {
					label = "A longer text"
				}
				i++
				if e := d.SetText(b.Context(), text, label); e != nil {
					b.Fatal(e)
				}
				if mode == "fresh" {
					if _, e := NewLayoutView(d, r).SelectionFrame(b.Context(), ids, v); e != nil {
						b.Fatal(e)
					}
				} else {
					if _, e := s.SelectionFrame(b.Context(), ids, v); e != nil {
						b.Fatal(e)
					}
					if !s.last.Eligible || s.last.FullReset {
						b.Fatal("unexpected global fallback")
					}
				}
			}
		})
	}
}
