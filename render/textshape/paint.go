package textshape

import (
	"context"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"math"

	ot "github.com/go-text/typesetting/font/opentype"
	"golang.org/x/image/vector"
)

// Paint renders the exact shaped glyph positions returned by Layout. The
// supplied origin remains stable through clipping. Consecutive same-color
// glyphs share a nonzero coverage mask, retaining overlapping mark geometry.
func (p Paragraph) Paint(ctx context.Context, dst *image.RGBA, origin image.Point) error {
	if dst == nil {
		return errors.New("text shape target required")
	}
	var work int64
	for _, line := range p.Lines {
		for start := 0; start < len(line.Glyphs); {
			if err := ctx.Err(); err != nil {
				return err
			}
			end := start + 1
			for end < len(line.Glyphs) && line.Glyphs[end].ARGB == line.Glyphs[start].ARGB {
				end++
			}
			glyphs := line.Glyphs[start:end]
			minX, minY, maxX, maxY := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
			for _, g := range glyphs {
				for _, seg := range g.outline {
					for _, pt := range seg.ArgsSlice() {
						x, y := float64(g.X+pt.X*g.scale), float64(g.Y-pt.Y*g.scale)
						if math.IsNaN(x) || math.IsNaN(y) || math.Abs(x) > 1<<24 || math.Abs(y) > 1<<24 {
							return ErrUnsupported
						}
						minX, minY = min(minX, x), min(minY, y)
						maxX, maxY = max(maxX, x), max(maxY, y)
					}
				}
			}
			if math.IsInf(minX, 1) {
				start = end
				continue
			}
			region := image.Rect(int(math.Floor(minX)), int(math.Floor(minY)), int(math.Ceil(maxX)), int(math.Ceil(maxY)))
			visible := region.Add(origin).Intersect(dst.Bounds())
			if !visible.Empty() {
				work += int64(region.Dx()) * int64(region.Dy())
				if work > 64<<20 {
					return errors.New("text outline raster budget exceeded")
				}
				r := vector.NewRasterizer(region.Dx(), region.Dy())
				for _, g := range glyphs {
					if err := ctx.Err(); err != nil {
						return err
					}
					point := func(pt ot.SegmentPoint) (float32, float32) {
						return float32(-region.Min.X) + g.X + pt.X*g.scale, float32(-region.Min.Y) + g.Y - pt.Y*g.scale
					}
					open := false
					for _, seg := range g.outline {
						x, y := point(seg.Args[0])
						switch seg.Op {
						case ot.SegmentOpMoveTo:
							if open {
								r.ClosePath()
							}
							r.MoveTo(x, y)
							open = true
						case ot.SegmentOpLineTo:
							r.LineTo(x, y)
						case ot.SegmentOpQuadTo:
							a, b := point(seg.Args[1])
							r.QuadTo(x, y, a, b)
						case ot.SegmentOpCubeTo:
							a, b := point(seg.Args[1])
							c, d := point(seg.Args[2])
							r.CubeTo(x, y, a, b, c, d)
						default:
							return ErrUnsupported
						}
					}
					if open {
						r.ClosePath()
					}
				}
				argb := glyphs[0].ARGB
				// Compute coverage in stable glyph-local coordinates,
				// independently of the caller's clip or tile origin.
				// Only the resulting mask is clipped for composition.
				mask := image.NewAlpha(image.Rect(0, 0, region.Dx(), region.Dy()))
				r.Draw(mask, mask.Bounds(), image.Opaque, image.Point{})
				ink := image.NewUniform(color.NRGBA{R: uint8(argb >> 16), G: uint8(argb >> 8), B: uint8(argb), A: uint8(argb >> 24)})
				draw.DrawMask(dst, visible, ink, image.Point{}, mask, visible.Min.Sub(region.Min.Add(origin)), draw.Over)
			}
			start = end
		}
	}
	return ctx.Err()
}
