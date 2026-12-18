package raster

import (
	"context"
	"encoding/binary"
	"image"
	"image/draw"
	"math"

	"github.com/godeps/gofig/codec"
	"github.com/godeps/gofig/render"
)

func area(b image.Rectangle) int64 { return int64(b.Dx()) * int64(b.Dy()) }

// Keep the tile renderer's narrower allowlist. A blurred or masked group
// can sample beyond the dirty tile and must be composed as a whole.
func admitFrameDraw(d render.Draw, shape bool) error {
	switch d.Op {
	case render.Rectangle, render.BeginClip, render.ShadowShape:
		d.IndependentCorners = false
		d.CornerRadii = [4]float32{}
	case render.Path:
		// FIG has already expanded the stroke to a filled outline.
		if d.StrokeWidth == 0 {
			d.Radius = 0
			d.StrokeAlign = ""
		}
	case render.Image:
		if d.ImageFit != render.ImageTile {
			d.ImageScale = 0
		}
	case render.Ellipse:
		if d.Arc != nil && d.Arc.Inner == 0 && math.Abs(float64(d.Arc.End-d.Arc.Start)-2*math.Pi) < 1e-5 {
			d.Arc = nil
		}
	}
	switch d.Op {
	case render.BeginClip:
		d.Encoded = nil
		d.Radius = 0
		d.ClipOutside = false
		d.ClipOval = false
	case render.BeginEffectGroup, render.ShadowShape:
		e := d.Effect
		if e == nil || e.Ring || e.Isolated || e.Inset != 0 {
			return ErrUnsupported
		}
		if d.Op == render.ShadowShape {
			if e.Mode != render.EffectDrop || d.Transform[1] != 0 || d.Transform[3] != 0 || d.Transform[0] <= 0 || d.Transform[4] <= 0 {
				return ErrUnsupported
			}
		} else {
			if e.Mode != render.EffectDrop && e.Mode != render.EffectBlur && e.Mode != render.EffectDecalBlur && e.Mode != render.EffectErase {
				return ErrUnsupported
			}
			if e.Spread != 0 || e.Knockout {
				return ErrUnsupported
			}
		}
		d.Op = render.Rectangle
		d.Effect = nil
		d.Radius = 0
	}
	return admitWithShaping(d, shape)
}

func complexClip(d render.Draw) bool {
	return len(d.Encoded) > 0 || d.ClipOutside || d.ClipOval || d.Radius != 0 || d.IndependentCorners || d.Transform[1] != 0 || d.Transform[3] != 0
}

// Use the same path rasterizer for affine ellipses, cutouts and rounded corners.
func outline(d render.Draw, oval bool) []byte {
	var buf []byte
	add := func(k byte, values ...float32) {
		buf = append(buf, k)
		for _, x := range values {
			buf = binary.LittleEndian.AppendUint32(buf, math.Float32bits(x))
		}
	}
	w, h := d.Width, d.Height
	r := [4]float32{d.Radius, d.Radius, d.Radius, d.Radius}
	if d.IndependentCorners {
		r = d.CornerRadii
	}
	scale := float32(1)
	for i, v := range []float32{w, h, w, h} {
		if sum := r[i] + r[(i+1)%4]; sum > v {
			scale = min(scale, v/sum)
		}
	}
	for i := range r {
		r[i] *= scale
	}
	x, y := r, r
	if oval {
		for i := range x {
			x[i] = w / 2
			y[i] = h / 2
		}
	}
	const k = 1 - 0.55228475
	add(1, x[0], 0)
	add(2, w-x[1], 0)
	add(4, w-k*x[1], 0, w, k*y[1], w, y[1])
	add(2, w, h-y[2])
	add(4, w, h-k*y[2], w-k*x[2], h, w-x[2], h)
	add(2, x[3], h)
	add(4, k*x[3], h, 0, h-k*y[3], 0, h-y[3])
	add(2, 0, y[0])
	add(4, 0, k*y[0], k*x[0], 0, x[0], 0)
	add(0)
	return buf
}

func clipBounds(ctx context.Context, b image.Rectangle, d render.Draw) (image.Rectangle, error) {
	if d.ClipOutside {
		return b, nil
	}
	if len(d.Encoded) == 0 {
		d.Encoded = outline(d, d.ClipOval)
	}
	cmds, err := codec.TransformPath(ctx, d.Encoded, d.Transform)
	if err != nil {
		return image.Rectangle{}, err
	}
	v, ok, err := codec.PathCoordinateBounds(ctx, cmds)
	if !ok || err != nil {
		return image.Rectangle{}, err
	}
	for _, x := range v {
		if math.Abs(x) > 1<<24 {
			return image.Rectangle{}, ErrUnsupported
		}
	}
	return b.Intersect(image.Rect(int(math.Floor(v[0])), int(math.Floor(v[1])), int(math.Ceil(v[2])), int(math.Ceil(v[3])))), nil
}
func silhouette(ctx context.Context, dst *image.RGBA, d render.Draw) error {
	if dst.Bounds().Empty() {
		return nil
	}
	if len(d.Encoded) == 0 {
		d.Encoded = outline(d, d.ClipOval)
	}
	d.ARGB = 0xffffffff
	var budget int64
	return path(ctx, dst, dst.Bounds(), d, &budget)
}
func finishLayer(ctx context.Context, dst, src, mask *image.RGBA, d render.Draw) error {
	b := src.Bounds()
	if b.Empty() {
		return nil
	}
	if mask != nil || d.Effect.Mode == render.EffectErase {
		for y := b.Min.Y; y < b.Max.Y; y++ {
			if err := ctx.Err(); err != nil {
				return err
			}
			i, j := dst.PixOffset(b.Min.X, y), src.PixOffset(b.Min.X, y)
			for x := 0; x < b.Dx(); x++ {
				a := int(src.Pix[j+3])
				if mask != nil {
					a = int(mask.Pix[j+3])
					if d.ClipOutside {
						a = 255 - a
					}
				}
				for c := range 4 {
					v := int(dst.Pix[i+c]) * (255 - a)
					if mask != nil {
						v += int(src.Pix[j+c]) * a
					}
					dst.Pix[i+c] = byte((v + 127) / 255)
				}
				i += 4
				j += 4
			}
		}
		return nil
	}
	e := d.Effect
	if err := blur(ctx, src, d, e.Mode == render.EffectBlur); err != nil {
		return err
	}
	shift := image.Point{}
	if e.Mode == render.EffectDrop {
		tint(src, e)
		shift = offset(d)
	}
	draw.Draw(dst, b.Intersect(b.Add(shift)), src, b.Intersect(b.Add(shift)).Min.Sub(shift), draw.Over)
	return nil
}
func offset(d render.Draw) image.Point {
	t, e := d.Transform, d.Effect
	return image.Pt(int(math.Round(float64(t[0]*e.X+t[1]*e.Y))), int(math.Round(float64(t[3]*e.X+t[4]*e.Y))))
}
func tint(im *image.RGBA, e *render.Effect) {
	for i := 0; i < len(im.Pix); i += 4 {
		a := float32(im.Pix[i+3]) * e.Color[3]
		for c := range 3 {
			im.Pix[i+c] = byte(a*e.Color[c] + .5)
		}
		im.Pix[i+3] = byte(a + .5)
	}
}
func shadow(ctx context.Context, dst *image.RGBA, b image.Rectangle, d render.Draw, used int64) error {
	e := d.Effect
	d.ClipOval = e.Oval
	grow := func(s render.Draw, g float32) render.Draw {
		s.Width += 2 * g
		s.Height += 2 * g
		s.Transform[2] -= s.Transform[0] * g
		s.Transform[5] -= s.Transform[4] * g
		s.Radius = max(0, s.Radius+g)
		for i := range s.CornerRadii {
			s.CornerRadii[i] = max(0, s.CornerRadii[i]+g)
		}
		return s
	}
	s := grow(d, e.Spread+e.Outset)
	if s.Width <= 0 || s.Height <= 0 {
		return nil
	}
	shift := offset(d)
	s.Transform[2] += float32(shift.X)
	s.Transform[5] += float32(shift.Y)
	box, err := geometryRect(s, true)
	if err != nil {
		return err
	}
	sigma := float64(e.Sigma) * float64(max(d.Transform[0], d.Transform[4]))
	if sigma > 4096 {
		return ErrUnsupported
	}
	b = b.Intersect(box.Inset(-int(math.Ceil(3*sigma)) - 2))
	if b.Empty() {
		return nil
	}
	if used+2*area(b) > 32<<20 {
		return ErrUnsupported
	}
	im := image.NewRGBA(b)
	if err := silhouette(ctx, im, s); err != nil {
		return err
	}
	if err := blur(ctx, im, d, false); err != nil {
		return err
	}
	if e.Knockout {
		mask := image.NewRGBA(b)
		if err := silhouette(ctx, mask, grow(d, e.Outset)); err != nil {
			return err
		}
		for i := 3; i < len(im.Pix); i += 4 {
			im.Pix[i] = byte(int(im.Pix[i]) * (255 - int(mask.Pix[i])) / 255)
		}
	}
	tint(im, e)
	draw.Draw(dst, b, im, b.Min, draw.Over)
	return nil
}

// Three separable box filters approximate a Gaussian in premultiplied RGBA.
// Sliding sums bound work per output pixel independently of the radius.
func blur(ctx context.Context, im *image.RGBA, d render.Draw, clamp bool) error {
	t := d.Transform
	sx := float64(d.Effect.Sigma) * math.Hypot(float64(t[0]), float64(t[1]))
	sy := float64(d.Effect.Sigma) * math.Hypot(float64(t[3]), float64(t[4]))
	if max(sx, sy) > 4096 {
		return ErrUnsupported
	}
	tmp := make([]byte, len(im.Pix))
	for pass := range 3 {
		for axis, sigma := range []float64{sx, sy} {
			r := int((math.Sqrt(4*sigma*sigma+1) - 1) / 2)
			if float64(pass) < math.Round((3*sigma*sigma-float64(r*(r+1)))/float64(2*r+2)) {
				r++
			}
			src, out := im.Pix, tmp
			n, m, step, line := im.Rect.Dx(), im.Rect.Dy(), 4, im.Stride
			if axis == 1 {
				src, out = out, src
				n, m, step, line = m, n, line, step
			}
			if r == 0 {
				copy(out, src)
				continue
			}
			width := 2*r + 1
			for j := range m {
				if err := ctx.Err(); err != nil {
					return err
				}
				var sum [4]int
				add := func(k, sign int) {
					if k < 0 || k >= n {
						if !clamp {
							return
						}
						k = max(0, min(n-1, k))
					}
					pos := j*line + k*step
					for c := range 4 {
						sum[c] += sign * int(src[pos+c])
					}
				}
				for k := 0; k <= min(n-1, r); k++ {
					add(k, 1)
				}
				if clamp {
					add(0, r)
					if r >= n {
						add(n-1, r-n+1)
					}
				}
				for i := range n {
					pos := j*line + i*step
					for c := range 4 {
						out[pos+c] = byte((sum[c] + r) / width)
					}
					add(i-r, -1)
					add(i+r+1, 1)
				}
			}
		}
	}
	return nil
}
