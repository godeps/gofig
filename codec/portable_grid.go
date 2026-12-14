package codec

import (
	"context"
	"errors"
	"fmt"
	"math"

	"github.com/godeps/gofig/render"
)

// GridMeasureItem describes a literal independent child. Fill axes use
// the track extent; non-filled axes retain their supplied dimensions.
// Alignment is MIN, CENTER, MAX, or empty (MIN).
type GridMeasureItem struct {
	Width, Height float32
	Cell          GridCell
	Alignment     [2]string
	Fill          [2]bool
}

// MeasureGridLayout calculates explicit tracks using the same placement,
// intrinsic sizing and fraction distribution as the FIG grid implementation.
// It does not create a FIG document or mutate the supplied declarations.
func MeasureGridLayout(ctx context.Context, width, height float32, layout GridLayout, children []GridMeasureItem) (render.Layout, []render.Layout, error) {
	bounded := func(v float32) bool { return finite(v) && v >= 0 && v <= 10_000_000 }
	if err := ctx.Err(); err != nil {
		return render.Layout{}, nil, err
	}
	cols, rows := len(layout.Columns), len(layout.Rows)
	if cols == 0 || rows == 0 || cols > GridTrackLimit || rows > GridTrackLimit || cols > maxGridCells/rows || len(children) > maxGridCells || !bounded(width) || !bounded(height) || !bounded(layout.ColumnGap) || !bounded(layout.RowGap) {
		return render.Layout{}, nil, errors.New("invalid grid dimensions or track count")
	}
	for _, p := range layout.Padding {
		if !bounded(p) {
			return render.Layout{}, nil, errors.New("invalid grid padding")
		}
	}
	var axes [2]gridAxis
	axes[0].gap, axes[1].gap = layout.ColumnGap, layout.RowGap
	for i, tracks := range [][]GridTrack{layout.Columns, layout.Rows} {
		axes[i].tracks = make([]gridTrack, len(tracks))
		for j, t := range tracks {
			if !validCreatedGridTrack(t) || !bounded(t.Value) {
				return render.Layout{}, nil, errors.New("invalid grid track")
			}
			g := gridTrack{intrinsicMin: t.IntrinsicMin}
			switch t.Sizing {
			case "FIXED":
				g.fixed = float64(t.Value)
			case "FLEX":
				g.fraction = float64(t.Value)
			case "HUG":
				g.hug = true
			}
			axes[i].tracks[j] = g
		}
	}
	nodes := make([]Node, len(children))
	items := make([]gridItem, len(children))
	for i, c := range children {
		if err := ctx.Err(); err != nil {
			return render.Layout{}, nil, err
		}
		if !bounded(c.Width) || !bounded(c.Height) {
			return render.Layout{}, nil, errors.New("invalid grid child dimensions")
		}
		for _, v := range []int{c.Cell.Column, c.Cell.Row, c.Cell.ColumnSpan, c.Cell.RowSpan} {
			if v < 0 || v > GridTrackLimit {
				return render.Layout{}, nil, errors.New("invalid grid anchor or span")
			}
		}
		nodes[i] = Node{ID: ID{Local: uint32(i + 1)}, Width: c.Width, Height: c.Height}
		item := gridItem{node: &nodes[i], start: [2]int{c.Cell.Column - 1, c.Cell.Row - 1}, span: [2]int{max(1, c.Cell.ColumnSpan), max(1, c.Cell.RowSpan)}, fill: c.Fill}
		for axis, align := range c.Alignment {
			switch align {
			case "", "MIN":
			case "CENTER":
				item.align[axis] = .5
			case "MAX":
				item.align[axis] = 1
			default:
				return render.Layout{}, nil, fmt.Errorf("unsupported grid alignment %q", align)
			}
		}
		items[i] = item
	}
	plan, err := measureGridGeometry(ctx, width, height, layout.Padding, layout.HugHeight, axes, items)
	if err != nil {
		return render.Layout{}, nil, err
	}
	if !bounded(plan.height) {
		return render.Layout{}, nil, errors.New("grid height exceeds limit")
	}
	positions := make([]render.Layout, len(children))
	for i, p := range plan.placements {
		for _, v := range []float32{p.X, p.Y, p.Width, p.Height} {
			if !finite(v) || math.Abs(float64(v)) > 10_000_000 {
				return render.Layout{}, nil, errors.New("grid coordinate exceeds limit")
			}
		}
		positions[i] = p.Layout
	}
	return render.Layout{Width: width, Height: plan.height}, positions, ctx.Err()
}
