package raster

import (
	"image"
	"image/color"
	"testing"

	"github.com/godeps/gofig/render"
)

func TestGradientAndStrokePortablePixels(t *testing.T) {
	d := shape(render.Rectangle, 10, 10, 100, 40, 0xff000000)
	d.Gradient = &render.Gradient{Kind: render.GradientLinear, Transform: [6]float32{1, 0, 0, 0, 1, 0}, Stops: []render.GradientStop{{Position: 0, ARGB: 0xffff0000}, {Position: 1, ARGB: 0xff0000ff}}}
	border := shape(render.Rectangle, 10, 65, 100, 30, 0x80000000)
	border.StrokeWidth = 4
	border.StrokeAlign = "CENTER"
	border.StrokeJoin = "MITER"
	f := render.Frame{Width: 125, Height: 105, BackgroundARGB: 0xffffffff, Draws: []render.Draw{d, border}}
	r := &Renderer{}
	im, err := r.Raster(t.Context(), f)
	if err != nil {
		t.Fatal(err)
	}
	left, right := im.RGBAAt(10, 20), im.RGBAAt(109, 20)
	if left.R < 250 || left.B > 5 || right.B < 250 || right.R > 5 {
		t.Fatal(left, right)
	}
	if c := im.RGBAAt(50, 64); c.R < 125 || c.R > 128 || c.G != c.R || c.B != c.R {
		t.Fatal("stroke opacity", c)
	}
	if c := im.RGBAAt(50, 75); c != (color.RGBA{255, 255, 255, 255}) {
		t.Fatal("stroke hollow center", c)
	}
	// Changing a gradient stop must not reuse a stale tile key.
	s, err := NewTileSession(r, 64)
	if err != nil {
		t.Fatal(err)
	}
	if u, e := s.Render(t.Context(), f); e != nil || !u.Full {
		t.Fatal(u, e)
	}
	f.Draws[0].Gradient.Stops[1].ARGB = 0xff00ff00
	if u, e := s.Render(t.Context(), f); e != nil || !u.Full {
		t.Fatal("gradient must fully redraw", e)
	}
}

func TestGradientTileParity(t *testing.T) {
	r := &Renderer{}
	d := shape(render.Rectangle, 70, 60, 125, 90, 0xff000000)
	d.Gradient = &render.Gradient{Kind: render.GradientLinear, Transform: [6]float32{.8, .3, .07, -.15, 1.1, .09}, Stops: []render.GradientStop{{Position: 0, ARGB: 0xffff0000}, {Position: .4, ARGB: 0x8070c011}, {Position: 1, ARGB: 0xff0000ff}}}
	f := render.Frame{Width: 512, Height: 384, BackgroundARGB: 0xffeeeeee, Draws: []render.Draw{
		shape(render.Rectangle, 0, 0, 512, 384, 0xffdedeec), d,
	}}
	s, err := NewTileSession(r, 64)
	if err != nil {
		t.Fatal(err)
	}
	canvas := image.NewRGBA(image.Rect(0, 0, f.Width, f.Height))
	check := func(full bool) {
		t.Helper()
		u, err := s.Render(t.Context(), f)
		if err != nil {
			t.Fatal(err)
		}
		if u.Full != full || len(u.Tiles) == 0 {
			t.Fatalf("full=%v tiles=%d", u.Full, len(u.Tiles))
		}
		applyTiles(t, canvas, u)
		want, err := r.Raster(t.Context(), f)
		if err != nil {
			t.Fatal(err)
		}
		equalPixels(t, canvas, want)
	}
	check(true)
	d.Gradient.Stops[1].ARGB = 0x992b75a1
	check(false)
	d.Gradient.Transform[2] = .2
	check(false)
	f.Draws[1].Transform[2] += 13
	check(false)
	d.Gradient.Kind = render.GradientRadial
	check(false)
	u, err := s.Render(t.Context(), f)
	if err != nil || u.Full || len(u.Tiles) != 0 {
		t.Fatal("unchanged frame must reuse tiles", u, err)
	}
}
