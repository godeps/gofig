package render

import (
	"bytes"
	"context"
	"image"
	"os"
	"testing"
)

func TestDeltaBoundsExactAlpha(t *testing.T) {
	a := image.NewNRGBA(image.Rect(0, 0, 20, 20))
	b := image.NewNRGBA(a.Bounds())
	b.Pix[b.PixOffset(3, 4)] = 1
	b.Pix[b.PixOffset(10, 12)+3] = 1
	r, e := deltaBounds(t.Context(), a, b)
	if e != nil || r != image.Rect(3, 4, 11, 13) {
		t.Fatalf("unexpected bounds %v %v", r, e)
	}
	r, e = deltaBounds(t.Context(), a, a)
	if e != nil || !r.Empty() {
		t.Fatal("unchanged pixels dirty")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, e = deltaBounds(ctx, a, b); e == nil {
		t.Fatal("cancelled diff succeeded")
	}
}

func complexDeltaFixture() Frame {
	f := patchFixture(300)
	f.BackgroundARGB = 0x80556677
	f.Draws = append(f.Draws,
		Draw{Op: BeginOpacityGroup, ARGB: 0x90000000},
		Draw{Op: BeginClip, Transform: [6]float32{1, 0, 300, 0, 1, 400}, Width: 120, Height: 80},
		Draw{Op: Ellipse, Transform: [6]float32{1, 0, 300, 0, 1, 400}, Width: 100, Height: 70, ARGB: 0x90ee5500},
		Draw{Op: Text, Transform: [6]float32{1, 0, 310, 0, 1, 410}, Width: 100, Height: 45, ARGB: 0xff111111, FontFamily: "DejaVu Sans", FontSize: 16, FontWeight: 400, Characters: "Original"},
		Draw{Op: EndGroup}, Draw{Op: EndGroup},
	)
	return f
}
func TestPixelDeltaComplexOracle(t *testing.T) {
	font := os.Getenv("GOFIG_TEST_FONT")
	if font == "" {
		t.Skip("GOFIG_TEST_FONT required")
	}
	r, e := NewRenderer([]string{font})
	if e == ErrUnavailable {
		t.Skip("native unavailable")
	}
	if e != nil {
		t.Fatal(e)
	}
	defer r.Close()
	f := complexDeltaFixture()
	session, e := NewPixelDeltaSession(r, 2<<20)
	if e != nil {
		t.Fatal(e)
	}
	var retained *image.NRGBA
	// Reconstruct using exact unassociated RGBA byte replacement. Unlike
	// source-over, this also preserves translucent and fully clear pixels.
	apply := func(p Patch) {
		t.Helper()
		if p.Unchanged {
			return
		}
		pixels, e := decodeDeltaPixels(p.PNG, image.Rect(0, 0, p.Rect.Dx(), p.Rect.Dy()))
		if e != nil {
			t.Fatal(e)
		}
		if p.Full {
			retained = pixels
			return
		}
		for y := 0; y < p.Rect.Dy(); y++ {
			dst := retained.PixOffset(p.Rect.Min.X, p.Rect.Min.Y+y)
			src := pixels.PixOffset(0, y)
			copy(retained.Pix[dst:dst+p.Rect.Dx()*4], pixels.Pix[src:src+p.Rect.Dx()*4])
		}
	}
	verify := func(p Patch) {
		t.Helper()
		apply(p)
		full, e := r.PNG(t.Context(), f)
		if e != nil {
			t.Fatal(e)
		}
		want, e := decodeDeltaPixels(full, image.Rect(0, 0, f.Width, f.Height))
		if e != nil {
			t.Fatal(e)
		}
		if !bytes.Equal(want.Pix, retained.Pix) {
			t.Fatal("complex delta reconstruction differs from full native pixels")
		}
		t.Logf("fullBytes=%d deliveryBytes=%d rect=%v full=%v unchanged=%v", len(full), len(p.PNG), p.Rect, p.Full, p.Unchanged)
	}
	p, e := session.Render(t.Context(), f)
	if e != nil || !p.Full {
		t.Fatal("initial frame", e)
	}
	verify(p)
	f.Draws[len(f.Draws)-3].Characters = "Edited"
	p, e = session.Render(t.Context(), f)
	if e != nil || p.Full || p.Unchanged {
		t.Fatal("local text change should send a smaller patch", e)
	}
	verify(p)
	f.Draws[len(f.Draws)-4].ARGB = 0x40aa3300
	p, e = session.Render(t.Context(), f)
	if e != nil || p.Full || p.Unchanged {
		t.Fatal("local alpha change should send a smaller patch", e)
	}
	verify(p)
	p, e = session.Render(t.Context(), f)
	if e != nil || !p.Unchanged {
		t.Fatal("same pixels should omit delivery", e)
	}
	verify(p)
	// Full frame changes and resetting the client are safe.
	f.BackgroundARGB = 0x00000000
	p, e = session.Render(t.Context(), f)
	if e != nil {
		t.Fatal(e)
	}
	verify(p)
	session.Reset()
	p, e = session.Render(t.Context(), f)
	if e != nil || !p.Full {
		t.Fatal("reset did not send full frame", e)
	}
	budget, e := NewPixelDeltaSession(r, 10)
	if e != nil {
		t.Fatal(e)
	}
	p, e = budget.Render(t.Context(), f)
	if e != nil || !p.Full || budget.previous != nil {
		t.Fatal("retention budget not enforced", e)
	}
}
func BenchmarkComplexPixelDelta(b *testing.B) {
	font := os.Getenv("GOFIG_TEST_FONT")
	if font == "" {
		b.Skip("GOFIG_TEST_FONT required")
	}
	r, e := NewRenderer([]string{font})
	if e == ErrUnavailable {
		b.Skip("native unavailable")
	}
	if e != nil {
		b.Fatal(e)
	}
	defer r.Close()
	for _, mode := range []string{"full", "delta"} {
		b.Run(mode, func(b *testing.B) {
			f := complexDeltaFixture()
			s, e := NewPixelDeltaSession(r, 2<<20)
			if e != nil {
				b.Fatal(e)
			}
			if _, e = s.Render(b.Context(), f); e != nil {
				b.Fatal(e)
			}
			i, total := 0, 0
			b.ReportAllocs()
			for b.Loop() {
				label := "Short"
				if i%2 == 0 {
					label = "Longer label"
				}
				i++
				f.Draws[len(f.Draws)-3].Characters = label
				if mode == "full" {
					data, e := r.PNG(b.Context(), f)
					if e != nil {
						b.Fatal(e)
					}
					total += len(data)
				} else {
					p, e := s.Render(b.Context(), f)
					if e != nil || p.Full || p.Unchanged {
						b.Fatal("expected small patch", e)
					}
					total += len(p.PNG)
				}
			}
			b.ReportMetric(float64(total)/float64(b.N), "delivery-B/op")
		})
	}
}
