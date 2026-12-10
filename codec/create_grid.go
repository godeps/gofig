package codec

import (
	"context"
	"errors"
	"fmt"
	"math"
)

// GridTrackLimit 是新建网格每轴的轨道上限，须在 Kiwi 解码预算以内。
const GridTrackLimit = 1024

// GridTrack 是 FIG 显式网格轨道。Sizing 为 FIXED、FLEX 或 HUG。
type GridTrack struct {
	Sizing       string
	Value        float32
	IntrinsicMin bool // FLEX 轨道的下限由内容决定。
}

// GridLayout 描述容器的显式轨道、间距和内边距。
type GridLayout struct {
	Columns, Rows     []GridTrack
	ColumnGap, RowGap float32
	Padding           [4]float32
	HugHeight         bool // 由行、间距和内边距决定容器高度。
}

// GridCell 保存从 1 开始的轨道编号和跨度。编号为 0 表示自动放置。
type GridCell struct {
	Column, Row         int
	ColumnSpan, RowSpan int
}

func (d *Document) createdGridLayerID(layout *GridLayout) (ID, error) {
	count := uint64(1)
	if layout != nil {
		cols, rows := len(layout.Columns), len(layout.Rows)
		if cols == 0 || rows == 0 || cols > GridTrackLimit || rows > GridTrackLimit || cols > maxGridCells/rows {
			return ID{}, errors.New("FIG 网格需要有效数量的显式行列")
		}
		count += uint64(cols + rows)
	}
	last := uint64(d.nextLocal) + count
	if last > math.MaxUint32 {
		return ID{}, errors.New("FIG 图层 ID 空间耗尽")
	}
	// 容器的 ID 排在它的轨道后面。重新载入只有容器的文档时仍能跳过已使用的 ID。
	return ID{Session: 1, Local: uint32(last)}, nil
}

func (d *Document) createdGridFields(
	ctx context.Context,
	spec LayerSpec,
	id ID,
	fields map[string]any,
) error {
	if grid := spec.Layout.Grid; grid != nil {
		if spec.Kind != "FRAME" || spec.Layout.Stack != nil {
			return errors.New("FIG 网格要求独立的 Frame 布局")
		}
		if err := encodeCreatedGrid(grid, id, fields); err != nil {
			return err
		}
	}
	if cell := spec.Layout.GridCell; cell != nil {
		if spec.Layout.Absolute {
			return errors.New("绝对定位图层不能保存网格锚点")
		}
		if spec.Layout.Align == "STRETCH" && spec.Layout.Grow == 0 {
			// 明确保存横轴为固定，区分旧 FIG 仅用 STRETCH 表示填列的写法。
			fields["stackChildPrimaryGrow"] = float32(0)
		}
		return d.encodeCreatedGridCell(ctx, spec.Parent, *cell, fields)
	}
	return nil
}

func encodeCreatedGrid(grid *GridLayout, id ID, fields map[string]any) error {
	fields["stackMode"] = "GRID"
	fields["stackPrimarySizing"], fields["stackCounterSizing"] = "FIXED", "FIXED"
	if grid.HugHeight {
		fields["stackCounterSizing"] = "RESIZE_TO_FIT"
	}
	for i, key := range [...]string{"stackVerticalPadding", "stackPaddingRight", "stackPaddingBottom", "stackHorizontalPadding"} {
		if !finite(grid.Padding[i]) || grid.Padding[i] < 0 {
			return errors.New("FIG 网格内边距无效")
		}
		if grid.Padding[i] != 0 {
			fields[key] = grid.Padding[i]
		}
	}
	local := id.Local - uint32(len(grid.Columns)+len(grid.Rows))
	for _, axis := range [...]struct {
		tracks []GridTrack
		gap    float32
		order  string
		size   string
		space  string
	}{
		{tracks: grid.Columns, gap: grid.ColumnGap, order: "gridColumns", size: "gridColumnsSizing", space: "gridColumnGap"},
		{tracks: grid.Rows, gap: grid.RowGap, order: "gridRows", size: "gridRowsSizing", space: "gridRowGap"},
	} {
		if !finite(axis.gap) || axis.gap < 0 {
			return fmt.Errorf("FIG 网格间距 %s 无效", axis.space)
		}
		order, sizes := make([]any, 0, len(axis.tracks)), make([]any, 0, len(axis.tracks))
		for i, track := range axis.tracks {
			if !validCreatedGridTrack(track) {
				return fmt.Errorf("FIG 网格 %s 的轨道 %d 尺寸无效", axis.order, i+1)
			}
			guid := encodeID(ID{Session: id.Session, Local: local})
			local++
			sizing := map[string]any{"type": track.Sizing, "value": track.Value}
			minSizing := sizing
			if track.IntrinsicMin {
				minSizing = map[string]any{"type": "HUG", "value": float32(0)}
			}
			order = append(order, map[string]any{"id": guid, "position": fmt.Sprintf("%04x", i)})
			sizes = append(sizes, map[string]any{
				"id": guid, "trackSize": map[string]any{"minSizing": minSizing, "maxSizing": sizing},
			})
		}
		fields[axis.order] = map[string]any{"entries": order}
		fields[axis.size] = map[string]any{"entries": sizes}
		fields[axis.space] = axis.gap
	}
	return nil
}

func validCreatedGridTrack(track GridTrack) bool {
	if !finite(track.Value) || (track.IntrinsicMin && track.Sizing != "FLEX") {
		return false
	}
	switch track.Sizing {
	case "FIXED":
		return track.Value >= 0
	case "FLEX":
		return track.Value > 0
	case "HUG":
		return track.Value == 0
	default:
		return false
	}
}

func (d *Document) encodeCreatedGridCell(ctx context.Context, parent ID, cell GridCell, fields map[string]any) error {
	node := d.nodeRef(parent)
	if node == nil || node.Stack.Direction != "GRID" {
		return errors.New("FIG 网格锚点需要网格父容器")
	}
	if cell == (GridCell{}) {
		// 静态 JSX 的自动放置沿两轴从单元格起点对齐。
		fields["gridChildHorizontalAlign"], fields["gridChildVerticalAlign"] = "MIN", "MIN"
		return nil
	}
	axes, err := d.readGridAxes(ctx, node)
	if err != nil {
		return err
	}
	for i, axis := range [...]struct {
		start, span int
		anchor      string
		extent      string
		align       string
	}{
		{start: cell.Column, span: cell.ColumnSpan, anchor: "gridColumnAnchor", extent: "gridColumnSpan", align: "gridChildHorizontalAlign"},
		{start: cell.Row, span: cell.RowSpan, anchor: "gridRowAnchor", extent: "gridRowSpan", align: "gridChildVerticalAlign"},
	} {
		count, span := len(axes[i].tracks), max(1, axis.span)
		if axis.start < 0 || axis.span < 0 || span > count || axis.start > count-span+1 {
			return fmt.Errorf("FIG 网格 %s 的起点或跨度超出显式轨道", axis.anchor)
		}
		if axis.start > 0 {
			fields[axis.anchor] = encodeID(axes[i].tracks[axis.start-1].id)
		}
		if span > 1 {
			fields[axis.extent] = uint32(span)
		}
		fields[axis.align] = "MIN"
	}
	return nil
}
