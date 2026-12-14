package raster

import (
	"context"
	"errors"
	"image"
	"image/color"
	"math"
	"sort"

	"github.com/godeps/gofig/render"
)

// gradientSource evaluates the shader at pixel centers in output
// coordinates, preserving the original layer transform through clipping.
// Colors interpolate in unpremultiplied sRGB, then use normal source-over.
func gradientSource(ctx context.Context, d render.Draw, region image.Rectangle, budget *int64) (image.Image, error) {
	if d.Gradient == nil {
		return image.NewUniform(ink(d.ARGB)), nil
	}
	g := d.Gradient
	if g.Kind != render.GradientLinear && g.Kind != render.GradientRadial {
		return nil, ErrUnsupported
	}
	count := int64(region.Dx()) * int64(region.Dy())
	if count < 0 || count > 64<<20-*budget {
		return nil, errors.New("gradient raster work budget exceeded")
	}
	*budget += count
	m, e := render.GradientToWorld(d)
	if e != nil {
		return nil, e
	}
	det := m[0]*m[4] - m[1]*m[3]
	if det == 0 || math.IsNaN(det) || math.IsInf(det, 0) {
		return nil, ErrUnsupported
	}
	inverse := [6]float64{m[4] / det, -m[1] / det, (m[1]*m[5] - m[4]*m[2]) / det, -m[3] / det, m[0] / det, (m[3]*m[2] - m[0]*m[5]) / det}
	out := image.NewNRGBA(region)
	channel := func(a, b uint8, t float64) uint8 { return uint8(math.Round(float64(a) + (float64(b)-float64(a))*t)) }
	sample := func(t float64) color.NRGBA {
		if t <= float64(g.Stops[0].Position) {
			return ink(g.Stops[0].ARGB)
		}
		i := sort.Search(len(g.Stops), func(i int) bool { return float64(g.Stops[i].Position) > t })
		if i >= len(g.Stops) {
			return ink(g.Stops[len(g.Stops)-1].ARGB)
		}
		a, b := g.Stops[i-1], g.Stops[i]
		u := (t - float64(a.Position)) / (float64(b.Position) - float64(a.Position))
		c0, c1 := ink(a.ARGB), ink(b.ARGB)
		return color.NRGBA{R: channel(c0.R, c1.R, u), G: channel(c0.G, c1.G, u), B: channel(c0.B, c1.B, u), A: channel(c0.A, c1.A, u)}
	}
	// An axis-aligned gradient is sampled relative to the layer origin.
	// Integer tile translation then produces exactly the same coordinates
	// as a full-frame render, even at a color stop.
	t := d.Transform
	aligned := t[1] == 0 && t[3] == 0 && t[0] > 0 && t[4] > 0
	gt := g.Transform
	for y := region.Min.Y; y < region.Max.Y; y++ {
		if e := ctx.Err(); e != nil {
			return nil, e
		}
		for x := region.Min.X; x < region.Max.X; x++ {
			px, py := float64(x)+.5, float64(y)+.5
			u := inverse[0]*px + inverse[1]*py + inverse[2]
			v := inverse[3]*px + inverse[4]*py + inverse[5]
			if aligned {
				lx := (px - float64(t[2])) / (float64(d.Width) * float64(t[0]))
				ly := (py - float64(t[5])) / (float64(d.Height) * float64(t[4]))
				u = float64(gt[0])*lx + float64(gt[1])*ly + float64(gt[2])
				v = float64(gt[3])*lx + float64(gt[4])*ly + float64(gt[5])
			}
			if g.Kind == render.GradientRadial {
				u = 2 * math.Hypot(u-.5, v-.5)
			}
			out.SetNRGBA(x, y, sample(u))
		}
	}
	return out, nil
}
