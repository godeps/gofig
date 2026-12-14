package render

import (
	"context"
	"errors"
	"math"
)

// measurePortableWrap partitions fixed children in source order, then
// measures each line with the existing single-line layout implementation.
// Wrapped lines have independently measured cross sizes. We deliberately
// exclude flexible children, whose basis and repeated sizing would require
// a second intrinsic-layout pass.
func measurePortableWrap(ctx context.Context, f FlexFrame, items []FlexItem) (Layout, []Layout, error) {
	row := f.Direction == Row
	hugMain, hugCross := f.HugWidth, f.HugHeight
	main, cross := float64(f.Width), float64(f.Height)
	mainStart, mainEnd := float64(f.Padding[3]), float64(f.Padding[1])
	crossStart, crossEnd := float64(f.Padding[0]), float64(f.Padding[2])
	if !row {
		hugMain, hugCross = hugCross, hugMain
		main, cross = cross, main
		mainStart, mainEnd, crossStart, crossEnd = crossStart, crossEnd, mainStart, mainEnd
	}
	if hugMain || f.Align == "STRETCH" {
		return Layout{}, nil, ErrPortableFlexUnsupported
	}
	main = max(main, mainStart+mainEnd)
	inner := main - mainStart - mainEnd
	type line struct {
		first, last int
		main, cross float64
	}
	lines := make([]line, 0, min(32, len(items)))
	gap := float64(f.Gap)
	crossGap := float64(f.CrossGap)
	if math.IsNaN(crossGap) {
		crossGap = 0
	}
	for i, item := range items {
		if err := ctx.Err(); err != nil {
			return Layout{}, nil, err
		}
		if item.Grow != 0 || item.Stretch || item.AutoWidth || item.AutoHeight || item.AspectRatio != 0 || item.Limits != (FlexLimits{}) || item.AlignSelf == "BASELINE" || item.AlignSelf == "STRETCH" {
			return Layout{}, nil, ErrPortableFlexUnsupported
		}
		im, ic := float64(item.Width), float64(item.Height)
		if !row {
			im, ic = ic, im
		}
		if len(lines) == 0 || lines[len(lines)-1].main+gap+im > inner+.0001 {
			lines = append(lines, line{first: i, last: i + 1, main: im, cross: ic})
		} else {
			l := &lines[len(lines)-1]
			l.main += gap + im
			l.cross = max(l.cross, ic)
			l.last = i + 1
		}
	}
	totalCross := float64(max(0, len(lines)-1)) * crossGap
	for _, l := range lines {
		totalCross += l.cross
	}
	if hugCross {
		cross = crossStart + totalCross + crossEnd
	}
	cross = max(cross, crossStart+crossEnd)
	availableCross := cross - crossStart - crossEnd
	if f.DistributeLines && len(lines) > 1 {
		crossGap += max(0, availableCross-totalCross) / float64(len(lines)-1)
	}
	positions := make([]Layout, len(items))
	offset := crossStart
	for _, l := range lines {
		if err := ctx.Err(); err != nil {
			return Layout{}, nil, err
		}
		lineFrame := f
		lineFrame.Wrap = false
		lineFrame.DistributeLines = false
		lineFrame.CrossGap = 0
		lineFrame.HugWidth = false
		lineFrame.HugHeight = false
		if row {
			lineFrame.Width = float32(main)
			lineFrame.Height = float32(l.cross)
			lineFrame.Padding[0], lineFrame.Padding[2] = 0, 0
		} else {
			lineFrame.Width = float32(l.cross)
			lineFrame.Height = float32(main)
			lineFrame.Padding[1], lineFrame.Padding[3] = 0, 0
		}
		_, p, err := MeasurePortableFlex(ctx, lineFrame, items[l.first:l.last])
		if err != nil {
			return Layout{}, nil, err
		}
		for i, v := range p {
			if row {
				v.Y += float32(offset)
			} else {
				v.X += float32(offset)
			}
			if !finite(v.X) || !finite(v.Y) || math.Abs(float64(v.X)) > 10_000_000 || math.Abs(float64(v.Y)) > 10_000_000 {
				return Layout{}, nil, errors.New("portable wrap: position limit exceeded")
			}
			positions[l.first+i] = v
		}
		offset += l.cross + crossGap
	}
	root := Layout{Width: float32(main), Height: float32(cross)}
	if !row {
		root.Width, root.Height = root.Height, root.Width
	}
	if !length(root.Width) || !length(root.Height) {
		return Layout{}, nil, errors.New("portable wrap: container bounds exceeded")
	}
	return root, positions, ctx.Err()
}
