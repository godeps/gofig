package render

import (
	"errors"
	"image"
	"image/draw"
	"math"

	xdraw "golang.org/x/image/draw"
	"golang.org/x/image/math/f64"
)

// DrawImagePlacement composites a decoded bitmap inside an axis-aligned
// rectangle. It handles placement only, not opacity, masks or effects.
// Use the unclipped frame so clipping does not change the sampling transform.
func DrawImagePlacement(dst *image.RGBA, frame image.Rectangle, src image.Image, op Draw) error {
	if dst == nil || src == nil || src.Bounds().Empty() || frame.Empty() || !validImageSampling(op) || op.ImageFit == ImageTile || op.ImageTurn != 0 || op.ImageOval {
		return errors.New("unsupported bitmap placement")
	}
	b := src.Bounds()
	w, h := float64(b.Dx()), float64(b.Dy())
	fw, fh := float64(frame.Dx()), float64(frame.Dy())
	sx, sy := fw/w, fh/h
	scale := math.Max(sx, sy)
	if op.ImageFit == ImageContain {
		scale = math.Min(sx, sy)
	}
	x, y := (fw-w*scale)/2, (fh-h*scale)/2
	sx, sy = scale, scale
	if m := op.ImageCrop; m != nil {
		if m[1] != 0 || m[3] != 0 || m[0] <= 0 || m[4] <= 0 || m[2] < 0 || m[5] < 0 || m[0]+m[2] > 1 || m[4]+m[5] > 1 {
			return errors.New("unsupported image crop")
		}
		sx, sy = fw/(w*float64(m[0])), fh/(h*float64(m[4]))
		x, y = -sx*w*float64(m[2]), -sy*h*float64(m[5])
	}
	if sx*w > 1e8 || sy*h > 1e8 {
		return errors.New("image transform exceeds bounds")
	}
	matrix := f64.Aff3{sx, 0, float64(frame.Min.X) + x - sx*float64(b.Min.X), 0, sy, float64(frame.Min.Y) + y - sy*float64(b.Min.Y)}
	xdraw.CatmullRom.Transform(dst.SubImage(frame).(*image.RGBA), matrix, src, b, draw.Over, nil)
	return nil
}
