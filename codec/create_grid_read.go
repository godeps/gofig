package codec

import (
	"context"
	"fmt"
)

// GridItemRecord 描述保存的单元格位置、对齐和填充轴。
type GridItemRecord struct {
	Cell      GridCell
	Alignment [2]string
	Fill      [2]bool
}

// GridRecords 读取已验证网格的轨道和子项记录，保留自动定位与显式锚点的区别。
func (d *Document) GridRecords(ctx context.Context, id ID) (GridLayout, map[ID]GridItemRecord, error) {
	if err := d.CheckGridLayout(ctx, id); err != nil {
		return GridLayout{}, nil, err
	}
	node := d.nodeRef(id)
	axes, err := d.readGridAxes(ctx, node)
	if err != nil {
		return GridLayout{}, nil, err
	}
	if len(axes[0].tracks) > GridTrackLimit || len(axes[1].tracks) > GridTrackLimit {
		return GridLayout{}, nil, fmt.Errorf("FIG 网格 %s 的轨道数超出新建网格的范围", id)
	}
	grid := GridLayout{
		Columns: gridTrackSizes(axes[0]), Rows: gridTrackSizes(axes[1]),
		ColumnGap: axes[0].gap, RowGap: axes[1].gap, Padding: node.Stack.Padding,
		HugHeight: isHugSize(node.Stack.CounterSize),
	}
	indices := gridTrackIndices(axes)
	items := make(map[ID]GridItemRecord, len(node.Children))
	for _, childID := range node.Children {
		child := d.nodeRef(childID)
		item := gridItem{node: child, start: [2]int{-1, -1}, span: [2]int{1, 1}}
		align, err := d.readGridItemFields(ctx, &item, indices)
		if err != nil {
			return GridLayout{}, nil, fmt.Errorf("FIG 网格 %s 的子项 %s: %w", id, childID, err)
		}
		items[childID] = GridItemRecord{
			Cell: GridCell{
				Column: item.start[0] + 1, Row: item.start[1] + 1,
				ColumnSpan: item.span[0], RowSpan: item.span[1],
			},
			Alignment: align,
			Fill:      child.gridFillAxes(),
		}
	}
	return grid, items, nil
}

func gridTrackIndices(axes [2]gridAxis) [2]map[ID]int {
	var indices [2]map[ID]int
	for i, axis := range axes {
		indices[i] = make(map[ID]int, len(axis.tracks))
		for j, track := range axis.tracks {
			indices[i][track.id] = j
		}
	}
	return indices
}

func gridTrackSizes(axis gridAxis) []GridTrack {
	result := make([]GridTrack, len(axis.tracks))
	for i, track := range axis.tracks {
		switch {
		case track.hug:
			result[i] = GridTrack{Sizing: "HUG"}
		case track.fraction != 0:
			result[i] = GridTrack{Sizing: "FLEX", Value: float32(track.fraction), IntrinsicMin: track.intrinsicMin}
		default:
			result[i] = GridTrack{Sizing: "FIXED", Value: float32(track.fixed)}
		}
	}
	return result
}
