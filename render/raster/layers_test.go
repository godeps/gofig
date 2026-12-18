package raster

import (
	"errors"
	"github.com/godeps/gofig/render"
	"image"
	"image/color"
	"testing"
)

func TestMaskAndEffectLayers(t *testing.T) {
	f := render.Frame{Width: 48, Height: 48}
	red := shape(render.Rectangle, 0, 0, 48, 48, 0xffff0000)
	end := render.Draw{Op: render.EndGroup}
	clip := shape(render.BeginClip, 8, 8, 32, 32, 0)
	clip.Radius = 12
	r := &Renderer{}
	for _, outside := range []bool{false, true} {
		clip.ClipOutside = outside
		f.Draws = []render.Draw{clip, red, end}
		im, e := r.Raster(t.Context(), f)
		if e != nil {
			t.Fatal(e)
		}
		if (im.RGBAAt(24, 24).A != 0) == outside || (im.RGBAAt(8, 8).A != 0) != outside || (im.RGBAAt(2, 2).A != 0) != outside {
			t.Fatal("clip", outside)
		}
	}
	g := render.Draw{Op: render.BeginEffectGroup, Effect: &render.Effect{Mode: render.EffectErase}}
	f.Draws = []render.Draw{red, g, shape(render.Rectangle, 10, 10, 10, 10, 0xffffffff), end}
	im, e := r.Raster(t.Context(), f)
	if e != nil || im.RGBAAt(12, 12).A != 0 || im.RGBAAt(3, 3).A != 255 {
		t.Fatal("erase", e)
	}
	shadowDraw := shape(render.ShadowShape, 12, 12, 12, 12, 0)
	shadowDraw.Effect = &render.Effect{Mode: render.EffectDrop, Color: [4]float32{0, 0, 1, 1}, X: 5, Sigma: 2, Knockout: true}
	f.Draws = []render.Draw{shadowDraw}
	im, e = r.Raster(t.Context(), f)
	if e != nil || im.RGBAAt(18, 18).A != 0 || im.RGBAAt(26, 18).B == 0 || im.RGBAAt(46, 18).A != 0 {
		t.Fatal("shadow", e)
	}
	shadowDraw.Effect.Ring = true
	if _, e = r.Raster(t.Context(), f); !errors.Is(e, ErrUnsupported) {
		t.Fatal("ring", e)
	}
}
func TestBlurPreservesUniformPremultipliedColor(t *testing.T) {
	im := image.NewRGBA(image.Rect(10, 10, 13, 12))
	c := color.RGBA{40, 70, 120, 180}
	for y := 10; y < 12; y++ {
		for x := 10; x < 13; x++ {
			im.SetRGBA(x, y, c)
		}
	}
	d := shape(render.BeginEffectGroup, 0, 0, 0, 0, 0)
	d.Effect = &render.Effect{Mode: render.EffectBlur, Sigma: 30}
	if e := blur(t.Context(), im, d, true); e != nil {
		t.Fatal(e)
	}
	if im.RGBAAt(11, 11) != c {
		t.Fatal(im.RGBAAt(11, 11))
	}
}
