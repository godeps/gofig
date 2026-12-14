package render

import (
	"context"
	"errors"
	"math"
)

// ErrPortableFlexUnsupported identifies a layout outside the portable subset.
var ErrPortableFlexUnsupported = errors.New("portable flex: unsupported layout semantics")

// MeasurePortableFlex measures a bounded subset of FlexFrame/FlexItem
// without a native library. The same parameters can be evaluated by Yoga
// using MeasureFlex in a native build. Single-line layout supports fixed
// and hug sizes, grow from zero basis, stretch, padding and RTL. Wrapping
// supports fixed main-axis size, fixed children and fixed or hug cross size.
// Aspect ratios, min/max constraints and baseline alignment remain unsupported.
func MeasurePortableFlex(ctx context.Context, frame FlexFrame, items []FlexItem) (Layout, []Layout, error) {
	if err := ctx.Err(); err != nil {
		return Layout{}, nil, err
	}
	if err := frame.validate(items); err != nil {
		return Layout{}, nil, err
	}
	if frame.Limits != (FlexLimits{}) || frame.Align == "BASELINE" || frame.DistributeLines && !frame.Wrap {
		return Layout{}, nil, ErrPortableFlexUnsupported
	}
	if frame.RTL {
		// Mirror the physical X axis after measuring with reflected
		// padding. This preserves main/cross-axis alignment semantics
		// for both rows and columns.
		frame.RTL = false
		frame.Padding[1], frame.Padding[3] = frame.Padding[3], frame.Padding[1]
		root, positions, err := MeasurePortableFlex(ctx, frame, items)
		if err != nil {
			return Layout{}, nil, err
		}
		for i := range positions {
			p := &positions[i]
			p.X = root.Width - p.X - p.Width
		}
		return root, positions, ctx.Err()
	}
	if frame.Wrap {
		return measurePortableWrap(ctx, frame, items)
	}
	row := frame.Direction == Row
	mainSize, crossSize := float64(frame.Width), float64(frame.Height)
	hugMain, hugCross := frame.HugWidth, frame.HugHeight
	start, end, crossStart, crossEnd := float64(frame.Padding[3]), float64(frame.Padding[1]), float64(frame.Padding[0]), float64(frame.Padding[2])
	if !row {
		mainSize, crossSize = crossSize, mainSize
		hugMain, hugCross = hugCross, hugMain
		start, end, crossStart, crossEnd = crossStart, crossEnd, start, end
	}
	type itemSize struct {
		main, cross, grow float64
		align             string
		stretch           bool
	}
	measured := make([]itemSize, len(items))
	gap := float64(frame.Gap)
	totalMain, maxCross, growSum := gap*float64(max(0, len(items)-1)), 0.0, 0.0
	for i, item := range items {
		if err := ctx.Err(); err != nil {
			return Layout{}, nil, err
		}
		if item.AspectRatio != 0 || item.Limits != (FlexLimits{}) || item.AlignSelf == "BASELINE" {
			return Layout{}, nil, ErrPortableFlexUnsupported
		}
		main, cross := float64(item.Width), float64(item.Height)
		autoMain, autoCross := item.AutoWidth, item.AutoHeight
		if !row {
			main, cross = cross, main
			autoMain, autoCross = autoCross, autoMain
		}
		align := item.AlignSelf
		if align == "" || align == "INHERIT" || align == "AUTO" {
			align = frame.Align
		}
		stretch := item.Stretch
		if stretch && align != "STRETCH" {
			return Layout{}, nil, ErrPortableFlexUnsupported
		}
		if align == "STRETCH" && !stretch {
			return Layout{}, nil, ErrPortableFlexUnsupported
		}
		if autoCross || autoMain != (item.Grow > 0) || hugMain && item.Grow > 0 || hugCross && stretch {
			return Layout{}, nil, ErrPortableFlexUnsupported
		}
		if autoMain {
			main = 0
		}
		if stretch {
			cross = 0
		}
		measured[i] = itemSize{main: main, cross: cross, grow: float64(item.Grow), align: align, stretch: stretch}
		totalMain += main
		maxCross = max(maxCross, cross)
		growSum += float64(item.Grow)
	}
	if hugMain {
		mainSize = start + totalMain + end
	}
	if hugCross {
		crossSize = crossStart + maxCross + crossEnd
	}
	// Yoga's padding determines a lower bound even on fixed dimensions.
	mainSize = max(mainSize, start+end)
	crossSize = max(crossSize, crossStart+crossEnd)
	mainInner, crossInner := mainSize-start-end, crossSize-crossStart-crossEnd
	free := mainInner - totalMain
	if free > 0 && growSum > 0 {
		distribute := free / max(1, growSum)
		for i := range measured {
			measured[i].main += measured[i].grow * distribute
		}
		free -= distribute * growSum
	}
	cursor := start
	switch frame.Justify {
	case "CENTER":
		cursor += free / 2
	case "MAX":
		cursor += free
	case "SPACE_BETWEEN":
		if len(items) > 1 {
			gap += max(0, free) / float64(len(items)-1)
		}
	case "SPACE_EVENLY":
		spacing := max(0, free) / float64(len(items)+1)
		cursor += spacing
		gap += spacing
	}
	positions := make([]Layout, len(items))
	for i, item := range measured {
		if err := ctx.Err(); err != nil {
			return Layout{}, nil, err
		}
		pos := crossStart
		if item.stretch {
			item.cross = crossInner
		} else {
			switch item.align {
			case "CENTER":
				pos += (crossInner - item.cross) / 2
			case "MAX":
				pos += crossInner - item.cross
			}
		}
		p := Layout{X: float32(cursor), Y: float32(pos), Width: float32(item.main), Height: float32(item.cross)}
		if !row {
			p.X, p.Y = p.Y, p.X
			p.Width, p.Height = p.Height, p.Width
		}
		for _, v := range []float32{p.X, p.Y, p.Width, p.Height} {
			if !finite(v) || math.Abs(float64(v)) > 10_000_000 {
				return Layout{}, nil, errors.New("portable flex: layout bounds exceeded")
			}
		}
		positions[i] = p
		cursor += item.main + gap
	}
	root := Layout{Width: float32(mainSize), Height: float32(crossSize)}
	if !row {
		root.Width, root.Height = root.Height, root.Width
	}
	if !length(root.Width) || !length(root.Height) {
		return Layout{}, nil, errors.New("portable flex: container bounds exceeded")
	}
	return root, positions, nil
}
