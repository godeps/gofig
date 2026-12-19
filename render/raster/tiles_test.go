package raster

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"path/filepath"
	"testing"

	"github.com/godeps/gofig/render"
	"github.com/godeps/gofig/render/fontfallback"
	"github.com/godeps/gofig/render/textshape"
)

func tileBitmap(t testing.TB, flip bool) []byte {
	t.Helper()
	im := image.NewNRGBA(image.Rect(0, 0, 91, 53))
	for y := 0; y < 53; y++ {
		for x := 0; x < 91; x++ {
			c := color.NRGBA{R: uint8(x * 2), G: uint8(y * 3), B: 90, A: uint8(50 + x*2)}
			if flip {
				c.R, c.B = c.B, c.R
			}
			im.SetNRGBA(x, y, c)
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, im); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}
func tileFrame(t testing.TB) render.Frame {
	t.Helper()
	f := render.Frame{Width: 512, Height: 384, BackgroundARGB: 0xffeeeeee}
	for i := 0; i < 1500; i++ {
		x, y := float32(i%60*9), float32(i/60*15)
		f.Draws = append(f.Draws, shape(render.Rectangle, x, y, 8, 12, 0xffddccbb))
	}
	bitmap := shape(render.Image, 40, 50, 210, 190, 0xffffffff)
	bitmap.Encoded = tileBitmap(t, false)
	bitmap.ImageCrop = &[6]float32{.6, 0, .2, 0, .8, .1}
	f.Draws = append(f.Draws, bitmap)
	text := shape(render.Text, 132, 106, 244, 45, 0xff002244)
	text.Characters = "Editable native text"
	text.FontSize = 20
	text.FontFamily = "Inter"
	f.Draws = append(f.Draws, text)
	return f
}
func applyTiles(t testing.TB, canvas *image.RGBA, update TileUpdate) {
	t.Helper()
	for _, p := range update.Tiles {
		im, err := png.Decode(bytes.NewReader(p.PNG))
		if err != nil {
			t.Fatal(err)
		}
		if im.Bounds().Size() != p.Rect.Size() {
			t.Fatal("tile size mismatch")
		}
		draw.Draw(canvas, p.Rect, im, im.Bounds().Min, draw.Src)
	}
}
func equalPixels(t testing.TB, a, b image.Image) {
	t.Helper()
	if a.Bounds() != b.Bounds() {
		t.Fatal("bounds")
	}
	for y := a.Bounds().Min.Y; y < a.Bounds().Max.Y; y++ {
		for x := a.Bounds().Min.X; x < a.Bounds().Max.X; x++ {
			ar, ag, ab, aa := a.At(x, y).RGBA()
			br, bg, bb, ba := b.At(x, y).RGBA()
			if ar != br || ag != bg || ab != bb || aa != ba {
				t.Fatalf("pixel (%d,%d) %v != %v", x, y, a.At(x, y), b.At(x, y))
			}
		}
	}
}
func TestTileSessionPixelParity(t *testing.T) {
	font, err := filepath.Abs("../../testdata/fonts/InterVariable.ttf")
	if err != nil {
		t.Fatal(err)
	}
	catalog, err := fontfallback.Open(font)
	if err != nil {
		t.Fatal(err)
	}
	r := &Renderer{Fonts: catalog}
	s, err := NewTileSession(r, 128)
	if err != nil {
		t.Fatal(err)
	}
	f := tileFrame(t)
	canvas := image.NewRGBA(image.Rect(0, 0, f.Width, f.Height))
	check := func(expectFull bool) {
		t.Helper()
		u, err := s.Render(t.Context(), f)
		if err != nil {
			t.Fatal(err)
		}
		if u.Full != expectFull {
			t.Fatalf("full=%v, want %v", u.Full, expectFull)
		}
		applyTiles(t, canvas, u)
		encoded, err := r.PNG(t.Context(), f)
		if err != nil {
			t.Fatal(err)
		}
		want, err := png.Decode(bytes.NewReader(encoded))
		if err != nil {
			t.Fatal(err)
		}
		expected := image.NewRGBA(want.Bounds())
		draw.Draw(expected, expected.Bounds(), want, want.Bounds().Min, draw.Src)
		equalPixels(t, canvas, expected)
	}
	check(true)
	// Repainting the small text across two tile boundaries must retain the
	// same image sampling, alpha and text baseline as a full render.
	f.Draws[len(f.Draws)-1].Characters = "Modified text"
	check(false)
	f.Draws[len(f.Draws)-1].Transform[2] += 12
	check(false)
	f.Draws[10].ARGB = 0x80123456
	check(false)
	// Image replacement crosses tiles, including pixels under text.
	f.Draws[len(f.Draws)-2].Encoded = tileBitmap(t, true)
	check(false)
	u, err := s.Render(t.Context(), f)
	if err != nil || u.Full || len(u.Tiles) != 0 {
		t.Fatal("unchanged frame", u, err)
	}
	// Complex drawing must reset the retained keys and use a full render.
	f.Draws[10].Radius = 2
	check(true)
	f.Draws[10].Radius = 0
	check(true)
	s.Reset()
	check(true)
	f.BackgroundARGB = 0
	check(true)
	f.Draws[10].ARGB = 0x80445566
	check(false)
}

func benchmarkTiles(b *testing.B, tiles bool) {
	r := &Renderer{}
	f := render.Frame{Width: 1024, Height: 1024, BackgroundARGB: 0xffffffff}
	for i := 0; i < 5000; i++ {
		f.Draws = append(f.Draws, shape(render.Rectangle, float32(i%100*10), float32(i/100*20), 8, 16, 0xff445566))
	}
	s, err := NewTileSession(r, 128)
	if err != nil {
		b.Fatal(err)
	}
	if _, err = s.Render(b.Context(), f); err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		f.Draws[10].ARGB = 0xff000000 | uint32(i%65536)
		if tiles {
			u, e := s.Render(b.Context(), f)
			if e != nil || u.Full || len(u.Tiles) != 1 {
				b.Fatal(e, u.Full, len(u.Tiles))
			}
		} else if _, e := r.PNG(b.Context(), f); e != nil {
			b.Fatal(e)
		}
	}
}
func BenchmarkPureFullRaster(b *testing.B) { benchmarkTiles(b, false) }
func BenchmarkPureTileRaster(b *testing.B) { benchmarkTiles(b, true) }

func TestTileNestedGroupsParity(t *testing.T) {
	r := &Renderer{}
	s, err := NewTileSession(r, 128)
	if err != nil {
		t.Fatal(err)
	}
	f := render.Frame{Width: 512, Height: 512, BackgroundARGB: 0xffeeeeee}
	bitmap := shape(render.Image, 60, 50, 150, 100, 0xffffffff)
	bitmap.Encoded = tileBitmap(t, false)
	f.Draws = []render.Draw{
		shape(render.Rectangle, 0, 0, 512, 512, 0xff112233),
		shape(render.BeginClip, 40, 40, 150, 150, 0),
		{Op: render.BeginOpacityGroup, ARGB: 0x99000000},
		shape(render.Rectangle, 20, 50, 190, 150, 0x88ff0000),
		{Op: render.BeginOpacityGroup, ARGB: 0x77000000},
		bitmap,
		shape(render.Rectangle, 110, 100, 75, 90, 0xff00ff00),
		{Op: render.EndGroup}, {Op: render.EndGroup}, {Op: render.EndGroup},
	}
	canvas := image.NewRGBA(image.Rect(0, 0, 512, 512))
	check := func(full bool) {
		t.Helper()
		u, e := s.Render(t.Context(), f)
		if e != nil || u.Full != full {
			t.Fatalf("full=%v, want %v: %v", u.Full, full, e)
		}
		if !full && len(u.Tiles) == 0 {
			t.Fatal("missing patch")
		}
		applyTiles(t, canvas, u)
		b, e := r.PNG(t.Context(), f)
		if e != nil {
			t.Fatal(e)
		}
		im, e := png.Decode(bytes.NewReader(b))
		if e != nil {
			t.Fatal(e)
		}
		equalPixels(t, canvas, im)
	}
	check(true)
	f.Draws[6].ARGB = 0xccffff00
	check(false)
	f.Draws[4].ARGB = 0xcc000000
	check(false)
	f.Draws[1].Transform[2] += 13
	check(false)
	f.Draws[5].Encoded = tileBitmap(t, true)
	check(false)
	f.Draws[6].Transform[2] += 23
	check(false)
	f.Draws[3].Radius = 5
	check(true)
}

func TestShapedTileParity(t *testing.T) {
	a, _ := filepath.Abs("../../testdata/fonts/InterVariable.ttf")
	b, _ := filepath.Abs("../../testdata/fonts/NotoNaskhArabic-Regular.ttf")
	catalog, err := textshape.Open(a, b)
	if err != nil {
		t.Fatal(err)
	}
	r := &Renderer{Shaping: catalog}
	s, err := NewTileSession(r, 128)
	if err != nil {
		t.Fatal(err)
	}
	f := render.Frame{Width: 512, Height: 512, BackgroundARGB: 0xffeeeeee}
	text := "Hello العربية"
	op := shape(render.Text, 82, 108, 280, 70, 0xff000000)
	op.Characters = text
	op.FontFamily = "Inter"
	op.FontSize = 24
	op.FontWeight = 400
	op.TextRuns = []render.TextRun{{End: len("Hello "), FontFamily: "Inter", FontSize: 24, FontWeight: 400, ARGB: 0xccff0000}, {End: len(text), FontFamily: "Noto Naskh Arabic", FontSize: 30, FontWeight: 400, ARGB: 0xaa0000ff}}
	f.Draws = []render.Draw{
		shape(render.Rectangle, 0, 0, 512, 512, 0xffdddddd),
		shape(render.BeginClip, 64, 96, 256, 110, 0),
		{Op: render.BeginOpacityGroup, ARGB: 0xaa000000},
		op, {Op: render.EndGroup}, {Op: render.EndGroup},
	}
	canvas := image.NewRGBA(image.Rect(0, 0, 512, 512))
	check := func(full bool) {
		t.Helper()
		u, e := s.Render(t.Context(), f)
		if e != nil || u.Full != full {
			t.Fatalf("full=%v want %v: %v", u.Full, full, e)
		}
		if !full && len(u.Tiles) == 0 {
			t.Fatal("missing shaped patch")
		}
		applyTiles(t, canvas, u)
		raw, e := r.PNG(t.Context(), f)
		if e != nil {
			t.Fatal(e)
		}
		im, e := png.Decode(bytes.NewReader(raw))
		if e != nil {
			t.Fatal(e)
		}
		expected := image.NewRGBA(im.Bounds())
		draw.Draw(expected, expected.Bounds(), im, im.Bounds().Min, draw.Src)
		equalPixels(t, canvas, expected)
	}
	check(true)
	f.Draws[3].TextRuns[1].ARGB = 0x9900cc44
	check(false)
	f.Draws[3].TextRuns[0].FontAxes = []render.FontAxis{{Tag: 0x77676874, Value: 800}}
	check(false)
	f.Draws[3].Transform[2] += 18
	check(false)
	f.Draws[1].Transform[2] += 16
	check(false)
	f.Draws[2].ARGB = 0x77000000
	check(false)
	if u, e := s.Render(t.Context(), f); e != nil || u.Full || len(u.Tiles) != 0 {
		t.Fatal("unchanged shape", e)
	}
	// A different font catalog identity must invalidate old glyphs.
	c, err := textshape.Open(a, b)
	if err != nil {
		t.Fatal(err)
	}
	r.Shaping = c
	check(true)
}

func TestEffectTileParity(t *testing.T) {
	r := &Renderer{}
	s, _ := NewTileSession(r, 64)
	end := render.Draw{Op: render.EndGroup}
	group := shape(render.BeginEffectGroup, 0, 0, 0, 0, 0)
	group.Effect = &render.Effect{Mode: render.EffectBlur, Sigma: 3, Color: [4]float32{1, 0, 0, 1}}
	f := render.Frame{Width: 640, Height: 512, BackgroundARGB: 0xff113344, Draws: []render.Draw{
		shape(render.BeginClip, 72, 55, 300, 300, 0), group, shape(render.Rectangle, 119, 119, 42, 43, 0xff336699), end, end,
		shape(render.Rectangle, 530, 20, 40, 40, 0xff123456)}}
	dst := image.NewRGBA(image.Rect(0, 0, f.Width, f.Height))
	check := func(full bool) {
		t.Helper()
		u, e := s.Render(t.Context(), f)
		if e != nil || u.Full != full || len(u.Tiles) == 0 {
			t.Fatalf("full %v patches %d err %v", u.Full, len(u.Tiles), e)
		}
		applyTiles(t, dst, u)
		data, e := r.PNG(t.Context(), f)
		if e != nil {
			t.Fatal(e)
		}
		im, e := png.Decode(bytes.NewReader(data))
		if e != nil {
			t.Fatal(e)
		}
		want := image.NewRGBA(dst.Bounds())
		draw.Draw(want, want.Bounds(), im, image.Point{}, draw.Src)
		equalPixels(t, dst, want)
	}
	check(true)
	f.Draws[2].Transform[2] = 75
	check(false)
	group.Effect.Mode = render.EffectDrop
	group.Effect.X = 13
	group.Effect.Y = -9
	check(false)
	group.Effect.Mode = render.EffectDecalBlur
	group.Effect.Sigma = 5
	check(false)
	group.Effect.Mode = render.EffectErase
	check(false)
	group.Effect.Mode = render.EffectBlur
	group.Effect.Sigma = 32
	check(true)
}

func BenchmarkMovingBlur(b *testing.B) {
	for _, mode := range []string{"full", "tiles"} {
		b.Run(mode, func(b *testing.B) {
			r := &Renderer{}
			s, _ := NewTileSession(r, 128)
			group := shape(render.BeginEffectGroup, 0, 0, 0, 0, 0)
			group.Effect = &render.Effect{Mode: render.EffectBlur, Sigma: 5}
			f := render.Frame{Width: 1280, Height: 720, BackgroundARGB: 0xffeeeeee, Draws: []render.Draw{
				group, shape(render.Rectangle, 242, 246, 48, 40, 0xff0088aa), {Op: render.EndGroup}}}
			if _, e := s.Render(b.Context(), f); e != nil {
				b.Fatal(e)
			}
			b.ReportAllocs()
			for b.Loop() {
				f.Draws[1].Transform[2] = 490 - f.Draws[1].Transform[2]
				if mode == "full" {
					if _, e := r.PNG(b.Context(), f); e != nil {
						b.Fatal(e)
					}
				} else if u, e := s.Render(b.Context(), f); e != nil || u.Full || len(u.Tiles) == 0 {
					b.Fatal(e, u.Full, len(u.Tiles))
				}
			}
		})
	}
}
