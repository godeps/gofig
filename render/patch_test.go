package render

import (
	"bytes"
	"image"
	"image/draw"
	"image/png"
	"math/rand/v2"
	"os"
	"reflect"
	"testing"
)

func patchFixture(count int) Frame {
	rng := rand.New(rand.NewPCG(37, 91))
	f := Frame{Width: 1024, Height: 1024, BackgroundARGB: 0xff556677}
	for i := 0; i < count; i++ {
		x, y := rng.IntN(1000), rng.IntN(1000)
		op := Rectangle
		f.Draws = append(f.Draws, Draw{Op: op, Transform: [6]float32{1, 0, float32(x), 0, 1, float32(y)}, Width: float32(8 + rng.IntN(40)), Height: float32(8 + rng.IntN(40)), ARGB: uint32(0xff000000 | rng.Uint32N(0x1000000))})
	}
	return f
}
func applyPatch(t testing.TB, canvas *image.NRGBA, p Patch) *image.NRGBA {
	t.Helper()
	if p.Unchanged {
		return canvas
	}
	img, e := png.Decode(bytes.NewReader(p.PNG))
	if e != nil {
		t.Fatal(e)
	}
	if img.Bounds().Dx() != p.Rect.Dx() || img.Bounds().Dy() != p.Rect.Dy() {
		t.Fatal("patch size mismatch")
	}
	if p.Full {
		canvas = image.NewNRGBA(p.Rect)
	}
	draw.Draw(canvas, p.Rect, img, img.Bounds().Min, draw.Src)
	return canvas
}
func comparePatch(t testing.TB, r *Renderer, f Frame, canvas *image.NRGBA) {
	t.Helper()
	raw, e := r.PNG(t.Context(), f)
	if e != nil {
		t.Fatal(e)
	}
	ref, e := png.Decode(bytes.NewReader(raw))
	if e != nil {
		t.Fatal(e)
	}
	expected := image.NewNRGBA(ref.Bounds())
	draw.Draw(expected, expected.Bounds(), ref, ref.Bounds().Min, draw.Src)
	if !bytes.Equal(expected.Pix, canvas.Pix) {
		for i := range expected.Pix {
			if expected.Pix[i] != canvas.Pix[i] {
				t.Fatalf("pixel mismatch at %d: %d != %d", i, expected.Pix[i], canvas.Pix[i])
			}
		}
	}
}
func TestPatchSessionPixelOracle(t *testing.T) {
	font := os.Getenv("GOFIG_TEST_FONT")
	if font == "" {
		t.Skip("GOFIG_TEST_FONT not configured")
	}
	r, e := NewRenderer([]string{font})
	if e == ErrUnavailable {
		t.Skip("native renderer unavailable")
	}
	if e != nil {
		t.Fatal(e)
	}
	defer r.Close()
	f := patchFixture(400)
	s := NewPatchSession(r)
	p, e := s.Render(t.Context(), f)
	if e != nil || !p.Full {
		t.Fatalf("first render: %+v %v", p, e)
	}
	canvas := applyPatch(t, nil, p)
	comparePatch(t, r, f, canvas)
	for i := 0; i < 12; i++ {
		at := i * 7
		f.Draws[at].Transform[2] += 3
		f.Draws[at].ARGB ^= 0x00112233
		p, e = s.Render(t.Context(), f)
		if e != nil || p.Full || p.Unchanged {
			t.Fatalf("expected dirty patch %d: %+v %v", i, p, e)
		}
		canvas = applyPatch(t, canvas, p)
		comparePatch(t, r, f, canvas)
	}
	// Same list: no repaint.
	p, e = s.Render(t.Context(), f)
	if e != nil || !p.Unchanged || len(p.PNG) != 0 {
		t.Fatal("unchanged frame not skipped")
	}
	// Reorder can affect compositing; the union includes both old/new bounds.
	f.Draws[0], f.Draws[1] = f.Draws[1], f.Draws[0]
	p, e = s.Render(t.Context(), f)
	if e != nil {
		t.Fatal(e)
	}
	canvas = applyPatch(t, canvas, p)
	comparePatch(t, r, f, canvas)
	// Unsupported transform forces a full oracle-equivalent redraw.
	f.Draws[0].Transform[1] = 0.1
	p, e = s.Render(t.Context(), f)
	if e != nil || !p.Full {
		t.Fatal("unsupported transform must fall back")
	}
	canvas = applyPatch(t, canvas, p)
	comparePatch(t, r, f, canvas)
	f.Draws[0].Transform[1] = 0
	p, e = s.Render(t.Context(), f)
	if e != nil || !p.Full {
		t.Fatal("fallback must invalidate old scene")
	}
	canvas = applyPatch(t, canvas, p)
	comparePatch(t, r, f, canvas)
	// Complex antialiased or alpha-composited content is deliberately excluded.
	f.Draws[0].Op = Ellipse
	f.Draws[0].ARGB = 0x80556677
	p, e = s.Render(t.Context(), f)
	if e != nil || !p.Full {
		t.Fatal("ellipse and alpha must fall back")
	}
	canvas = applyPatch(t, canvas, p)
	comparePatch(t, r, f, canvas)
	f.Draws[0].Op = Rectangle
	f.Draws[0].ARGB = 0xff556677
	p, e = s.Render(t.Context(), f)
	if e != nil || !p.Full {
		t.Fatal("return from unsupported frame must be full")
	}
	canvas = applyPatch(t, canvas, p)
	comparePatch(t, r, f, canvas)
	// Removal and background changes fall back, replacing old pixels.
	f.Draws = f.Draws[:len(f.Draws)-1]
	p, e = s.Render(t.Context(), f)
	if e != nil || !p.Full {
		t.Fatal("removal must fall back")
	}
	canvas = applyPatch(t, canvas, p)
	comparePatch(t, r, f, canvas)
	f.BackgroundARGB = 0x00000000
	p, e = s.Render(t.Context(), f)
	if e != nil || !p.Full {
		t.Fatal("background change must fall back")
	}
	canvas = applyPatch(t, canvas, p)
	comparePatch(t, r, f, canvas)
}
func BenchmarkPatchSession(b *testing.B) {
	font := os.Getenv("GOFIG_TEST_FONT")
	if font == "" {
		b.Skip("GOFIG_TEST_FONT not configured")
	}
	r, e := NewRenderer([]string{font})
	if e == ErrUnavailable {
		b.Skip("native renderer unavailable")
	}
	if e != nil {
		b.Fatal(e)
	}
	defer r.Close()
	for _, mode := range []string{"full", "dirty"} {
		b.Run(mode, func(b *testing.B) {
			f := patchFixture(5000)
			s := NewPatchSession(r)
			if _, e := s.Render(b.Context(), f); e != nil {
				b.Fatal(e)
			}
			b.ReportAllocs()
			for b.Loop() {
				f.Draws[0].ARGB ^= 0x00112233
				if mode == "full" {
					if _, e := r.PNG(b.Context(), f); e != nil {
						b.Fatal(e)
					}
				} else {
					p, e := s.Render(b.Context(), f)
					if e != nil || p.Full || p.Unchanged {
						b.Fatalf("invalid patch: %v", e)
					}
				}
			}
		})
	}
}

// A change to Draw must trigger review of the whitelist, rather than
// silently admitting a new rendering feature into the partial path.
func TestPatchDrawFieldCoverage(t *testing.T) {
	reviewed := []string{"Noise", "Blend", "MaskLayer", "Op", "Transform", "Width", "Height", "Radius", "Arc", "StrokeWidth", "StrokeAlign", "StrokeCap", "StrokeJoin", "StrokeMiterLimit", "StrokeDashes", "StrokeSides", "StrokeRadii", "FittedLine", "ARGB", "Encoded", "PaintImage", "ImageFit", "ImageOval", "ImageCrop", "ImageTurn", "ImageScale", "Characters", "TextRuns", "LineOffsets", "FontFamily", "NamedPostScript", "FontSize", "LineHeight", "LetterSpacing", "ParagraphSpacing", "ParagraphIndent", "FontWeight", "FontItalic", "FontFeatures", "TextAlign", "TextValign", "TextRTL", "Decoration", "DecorationPaint", "DecorationBounds", "Truncate", "MaxLines", "Gradient", "Pattern", "EvenOdd", "ClipOutside", "ClipOval", "HardCoverage", "CastsShadow", "OpaquePaint", "ShadowStroke", "Effect", "FontAxes", "DetachedOpticalSize", "ImageGrayscale", "ImageColorManaged", "CornerRadii", "IndependentCorners", "CornerSmoothing"}
	typ := reflect.TypeOf(Draw{})
	if len(reviewed) != typ.NumField() {
		t.Fatal("Draw field set changed: review dirty-region eligibility")
	}
	for i, name := range reviewed {
		if typ.Field(i).Name != name {
			t.Fatalf("review field %s", typ.Field(i).Name)
		}
	}
}
