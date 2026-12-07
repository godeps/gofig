package codec

import (
	"cmp"
	"slices"
)

type gridContribution struct {
	start, span int
	size        float64
}

func sizeGridTracks(axes *[2]gridAxis, items []gridItem) {
	for i := range axes {
		axis := &axes[i]
		contributions := make([]gridContribution, 0, len(items))
		for _, item := range items {
			// 填充项的该轴没有固有尺寸，计算轨道时不能使用上一次保存的盒子。
			if item.fill[i] {
				continue
			}
			size := [2]float32{item.node.Width, item.node.Height}
			contributions = append(contributions, gridContribution{
				start: item.start[i], span: item.span[i], size: float64(size[i]),
			})
		}
		axis.sizeContentTracks(contributions)
		axis.sizeFlexibleMinimums(contributions)
	}
}

func (axis gridAxis) sizeContentTracks(items []gridContribution) {
	slices.SortFunc(items, func(a, b gridContribution) int { return cmp.Compare(a.span, b.span) })
	settled := make([]bool, len(axis.tracks))
	increase := make([]float64, len(axis.tracks))
	for len(items) > 0 {
		span := items[0].span
		end := 0
		for end < len(items) && items[end].span == span {
			axis.addContentContribution(items[end], settled, increase)
			end++
		}
		// 同跨度的子项独立计算增量，每条轨道只应用其中的最大值。
		for i, amount := range increase {
			if amount != 0 {
				axis.tracks[i].fixed += amount
				settled[i] = true
			}
		}
		clear(increase)
		items = items[end:]
	}
}

func (axis gridAxis) addContentContribution(item gridContribution, settled []bool, increase []float64) {
	end := item.start + item.span
	deficit := item.size - float64(axis.gap)*float64(item.span-1)
	var count, unsettled int
	for i := item.start; i < end; i++ {
		track := axis.tracks[i]
		if track.fraction > 0 {
			// 含份额轨道的跨度只向其中的份额轨道贡献尺寸。
			return
		}
		deficit -= track.fixed
		if track.hug {
			count++
			if !settled[i] {
				unsettled++
			}
		}
	}
	if deficit <= 0 || count == 0 {
		return
	}
	share := deficit / float64(count)
	if unsettled > 0 {
		share = deficit / float64(unsettled)
	}
	for i := item.start; i < end; i++ {
		if axis.tracks[i].hug && (unsettled == 0 || !settled[i]) {
			increase[i] = max(increase[i], share)
		}
	}
}

func (axis gridAxis) sizeFlexibleMinimums(items []gridContribution) {
	for _, item := range items {
		end := item.start + item.span
		deficit := item.size - float64(axis.gap)*float64(item.span-1)
		var fractions float64
		for _, track := range axis.tracks[item.start:end] {
			deficit -= track.fixed
			if track.intrinsicMin {
				fractions += track.fraction
			}
		}
		if deficit <= 0 || fractions == 0 {
			continue
		}
		for i := item.start; i < end; i++ {
			track := &axis.tracks[i]
			if track.intrinsicMin {
				track.minimum = max(track.minimum, deficit*track.fraction/fractions)
			}
		}
	}
}

func (axis gridAxis) fractionUnit(remainder, fractions float64) float64 {
	if fractions == 0 {
		return 0
	}
	pinned := make([]gridTrack, 0, len(axis.tracks))
	intrinsic := false
	for _, track := range axis.tracks {
		intrinsic = intrinsic || track.intrinsicMin
		if track.minimum > 0 {
			pinned = append(pinned, track)
		}
	}
	if !intrinsic {
		return max(0, remainder) / fractions
	}
	// 先冻结最先触到内容下限的轨道，再把剩余空间按份额分配。
	slices.SortFunc(pinned, func(a, b gridTrack) int {
		return cmp.Compare(b.minimum/b.fraction, a.minimum/a.fraction)
	})
	for _, track := range pinned {
		unit := max(0, remainder) / max(1, fractions)
		if track.fraction*unit >= track.minimum {
			return unit
		}
		remainder -= track.minimum
		fractions -= track.fraction
	}
	return max(0, remainder) / max(1, fractions)
}
