package textshape

import (
	"context"
	"math"

	ot "github.com/go-text/typesetting/font/opentype"
)

// OutlineCommand describes a local positioned glyph contour in output pixels.
// All positions use the same downward Y axis as Layout and Paint.
type OutlineCommand struct {
	Op     uint8 // 1 move, 2 line, 3 quadratic, 4 cubic
	Points [6]float32
}

// WalkOutlines visits each contiguous same-color run on a line as one
// nonzero-filled path. The callback must not retain the command slice.
// This keeps vector exporters consistent with shaped raster positions.
func (p Paragraph) WalkOutlines(ctx context.Context, visit func(argb uint32, commands []OutlineCommand) error) error {
	if visit == nil {
		return ErrUnsupported
	}
	var commands []OutlineCommand
	count := 0
	for _, line := range p.Lines {
		for start := 0; start < len(line.Glyphs); {
			if err := ctx.Err(); err != nil {
				return err
			}
			end := start + 1
			for end < len(line.Glyphs) && line.Glyphs[end].ARGB == line.Glyphs[start].ARGB {
				end++
			}
			commands = commands[:0]
			for _, g := range line.Glyphs[start:end] {
				if err := ctx.Err(); err != nil {
					return err
				}
				for _, seg := range g.outline {
					var cmd OutlineCommand
					switch seg.Op {
					case ot.SegmentOpMoveTo:
						cmd.Op = 1
					case ot.SegmentOpLineTo:
						cmd.Op = 2
					case ot.SegmentOpQuadTo:
						cmd.Op = 3
					case ot.SegmentOpCubeTo:
						cmd.Op = 4
					default:
						return ErrUnsupported
					}
					for i, pt := range seg.ArgsSlice() {
						x, y := g.X+pt.X*g.scale, g.Y-pt.Y*g.scale
						if math.IsNaN(float64(x)) || math.IsNaN(float64(y)) || math.Abs(float64(x)) > 1<<24 || math.Abs(float64(y)) > 1<<24 {
							return ErrUnsupported
						}
						cmd.Points[2*i], cmd.Points[2*i+1] = x, y
					}
					count++
					if count > 2_000_000 {
						return ErrUnsupported
					}
					commands = append(commands, cmd)
				}
			}
			if len(commands) > 0 {
				if err := visit(line.Glyphs[start].ARGB, commands); err != nil {
					return err
				}
			}
			start = end
		}
	}
	return ctx.Err()
}
