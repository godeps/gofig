package render

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/draw"
	"image/png"
)

// PixelDeltaSession emits exact replacement pixels for arbitrary valid
// frames. Unlike PatchSession's restricted raster path, it always uses
// the full native renderer as the pixel oracle. This reduces transfer
// and client repaint area, not full raster computation.
// It retains one bounded RGBA canvas and must be called serially.
type PixelDeltaSession struct {
	renderer  *Renderer
	previous  *image.NRGBA
	maxPixels int
}

// NewPixelDeltaSession sets an explicit retained-pixel budget. Frames
// larger than the budget use full PNG delivery and discard prior pixels.
func NewPixelDeltaSession(r *Renderer, maxPixels int) (*PixelDeltaSession, error) {
	if r == nil || maxPixels < 1 || maxPixels > 16<<20 {
		return nil, errors.New("invalid pixel delta renderer or budget")
	}
	return &PixelDeltaSession{renderer: r, maxPixels: maxPixels}, nil
}
func (s *PixelDeltaSession) Reset() { s.previous = nil }

func decodeDeltaPixels(data []byte, rect image.Rectangle) (*image.NRGBA, error) {
	config, e := png.DecodeConfig(bytes.NewReader(data))
	if e != nil {
		return nil, e
	}
	if config.Width != rect.Dx() || config.Height != rect.Dy() {
		return nil, errors.New("native PNG dimensions differ")
	}
	src, e := png.Decode(bytes.NewReader(data))
	if e != nil {
		return nil, e
	}
	if src.Bounds() != rect {
		return nil, errors.New("native PNG bounds differ")
	}
	if n, ok := src.(*image.NRGBA); ok {
		return n, nil
	}
	dst := image.NewNRGBA(rect)
	draw.Draw(dst, rect, src, rect.Min, draw.Src)
	return dst, nil
}

// deltaBounds compares normalized unassociated 8-bit RGBA pixels, preserving
// transparent values. Row equality avoids scanning unchanged pixels.
func deltaBounds(ctx context.Context, a, b *image.NRGBA) (image.Rectangle, error) {
	if a.Bounds() != b.Bounds() {
		return b.Bounds(), nil
	}
	rect := b.Bounds()
	minX, minY, maxX, maxY := rect.Max.X, rect.Max.Y, rect.Min.X, rect.Min.Y
	for y := rect.Min.Y; y < rect.Max.Y; y++ {
		if e := ctx.Err(); e != nil {
			return image.Rectangle{}, e
		}
		ai, bi := a.PixOffset(rect.Min.X, y), b.PixOffset(rect.Min.X, y)
		ar, br := a.Pix[ai:ai+rect.Dx()*4], b.Pix[bi:bi+rect.Dx()*4]
		if bytes.Equal(ar, br) {
			continue
		}
		for x := 0; x < rect.Dx(); x++ {
			k := x * 4
			if bytes.Equal(ar[k:k+4], br[k:k+4]) {
				continue
			}
			px := x + rect.Min.X
			minX = min(minX, px)
			maxX = max(maxX, px+1)
			minY = min(minY, y)
			maxY = max(maxY, y+1)
		}
	}
	if minX >= maxX || minY >= maxY {
		return image.Rectangle{}, nil
	}
	return image.Rect(minX, minY, maxX, maxY), nil
}

// Render fully rasterizes the current frame and derives an exact changed
// rectangle. The caller applies it as Src replacement, never alpha blending.
// Full delivery is chosen if the rectangle is large or encoding is not
// smaller than the native PNG. The previous state advances only on success.
func (s *PixelDeltaSession) Render(ctx context.Context, f Frame) (Patch, error) {
	if s == nil || s.renderer == nil {
		return Patch{}, errors.New("pixel delta session requires a renderer")
	}
	if e := ctx.Err(); e != nil {
		return Patch{}, e
	}
	full, e := s.renderer.PNG(ctx, f)
	if e != nil {
		return Patch{}, e
	}
	rect := image.Rect(0, 0, f.Width, f.Height)
	result := Patch{Rect: rect, PNG: full, Full: true, Draws: len(f.Draws)}
	if int64(f.Width)*int64(f.Height) > int64(s.maxPixels) {
		if e := ctx.Err(); e != nil {
			return Patch{}, e
		}
		s.previous = nil
		return result, nil
	}
	next, e := decodeDeltaPixels(full, rect)
	if e != nil {
		return Patch{}, e
	}
	if s.previous != nil && s.previous.Bounds() == rect {
		dirty, e := deltaBounds(ctx, s.previous, next)
		if e != nil {
			return Patch{}, e
		}
		if dirty.Empty() {
			result = Patch{Unchanged: true, Draws: len(f.Draws)}
		} else if int64(dirty.Dx())*int64(dirty.Dy())*2 <= int64(rect.Dx())*int64(rect.Dy()) {
			var crop bytes.Buffer
			enc := png.Encoder{CompressionLevel: png.BestSpeed}
			if e = enc.Encode(&crop, next.SubImage(dirty)); e != nil {
				return Patch{}, e
			}
			if crop.Len() < len(full) {
				result = Patch{Rect: dirty, PNG: crop.Bytes(), Draws: len(f.Draws)}
			}
		}
	}
	if e := ctx.Err(); e != nil {
		return Patch{}, e
	}
	s.previous = next
	return result, nil
}
