package codec

import (
	"context"
	"errors"
)

type gridPlacementState struct {
	cols, rows int
	limit      int
	extend     bool
	budget     int
	occupied   map[[2]int]struct{}
}

// MaterializeTracks 将创作时用到的隐式轨道保存为可编辑的显式内容轨道。
func (layout *GridLayout) MaterializeTracks(ctx context.Context, cells []GridCell) error {
	items := make([]gridItem, len(cells))
	for i, cell := range cells {
		for _, value := range [...]int{cell.Column, cell.Row, cell.ColumnSpan, cell.RowSpan} {
			if value < 0 || value > GridTrackLimit {
				return errors.New("网格轨道或单元格数量超出范围")
			}
		}
		items[i] = gridItem{
			start: [2]int{cell.Column - 1, cell.Row - 1},
			span:  [2]int{max(1, cell.ColumnSpan), max(1, cell.RowSpan)},
		}
	}
	cols, rows, err := placeGridItems(ctx, items, len(layout.Columns), len(layout.Rows), true)
	if err != nil {
		return err
	}
	for len(layout.Columns) < cols {
		layout.Columns = append(layout.Columns, GridTrack{Sizing: "HUG"})
	}
	for len(layout.Rows) < rows {
		layout.Rows = append(layout.Rows, GridTrack{Sizing: "HUG"})
	}
	return nil
}

func placeGridItems(ctx context.Context, items []gridItem, cols, rows int, extend bool) (int, int, error) {
	limit := maxGridCells
	if extend {
		limit = GridTrackLimit
	}
	state := gridPlacementState{
		cols: max(1, cols), rows: max(1, rows), extend: extend, limit: limit,
		budget: gridPlacementBudget, occupied: make(map[[2]int]struct{}),
	}
	for _, item := range items {
		if err := state.fit(max(0, item.start[0])+item.span[0], max(0, item.start[1])+item.span[1]); err != nil {
			return 0, 0, err
		}
	}

	// 双轴锚定的子项允许重叠，但该区域对自动放置仍为占用。
	for _, item := range items {
		if item.start[0] >= 0 && item.start[1] >= 0 {
			if _, err := state.reserve(item, item.start, true); err != nil {
				return 0, 0, err
			}
		}
	}

	// 行锚定的子项先沿本行排列，之后其余子项共享逐行前进的游标。
	rowCursor := make(map[int]int)
	for i := range items {
		item := &items[i]
		if item.start[0] >= 0 || item.start[1] < 0 {
			continue
		}
		y := item.start[1]
		for x := rowCursor[y]; ; x++ {
			found, err := state.tryPlace(ctx, item, [2]int{x, y})
			if err != nil {
				return 0, 0, err
			}
			if found {
				rowCursor[y] = x + item.span[0]
				break
			}
		}
	}

	cursor := [2]int{}
	for i := range items {
		item := &items[i]
		if item.start[1] >= 0 {
			continue
		}
		x := item.start[0]
		if x >= 0 {
			if x < cursor[0] {
				cursor[1]++
			}
			cursor[0] = x
		}
		for {
			if cursor[0]+item.span[0] > state.cols {
				cursor[0] = 0
				cursor[1]++
			}
			found, err := state.tryPlace(ctx, item, cursor)
			if err != nil {
				return 0, 0, err
			}
			if found {
				break
			}
			if x >= 0 {
				cursor[1]++
			} else {
				cursor[0]++
			}
		}
	}
	return state.cols, state.rows, nil
}

func (s *gridPlacementState) fit(cols, rows int) error {
	if !s.extend && (cols > s.cols || rows > s.rows) {
		return errors.New("锚点与跨度超出显式轨道")
	}
	cols, rows = max(cols, s.cols), max(rows, s.rows)
	if cols > s.limit || rows > s.limit || cols > maxGridCells/rows {
		return errors.New("网格轨道或单元格数量超出范围")
	}
	s.cols, s.rows = cols, rows
	return nil
}

func (s *gridPlacementState) tryPlace(ctx context.Context, item *gridItem, start [2]int) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if err := s.fit(start[0]+item.span[0], start[1]+item.span[1]); err != nil {
		return false, err
	}
	found, err := s.reserve(*item, start, false)
	if found {
		item.start = start
	}
	return found, err
}

func (s *gridPlacementState) reserve(item gridItem, start [2]int, overlap bool) (bool, error) {
	width, height := item.span[0], item.span[1]
	s.budget -= width * height
	if s.budget < 0 {
		return false, errors.New("网格放置超过处理预算")
	}
	x, y := start[0], start[1]
	if !overlap {
		for row := y; row < y+height; row++ {
			for col := x; col < x+width; col++ {
				if _, occupied := s.occupied[[2]int{col, row}]; occupied {
					return false, nil
				}
			}
		}
	}
	for row := y; row < y+height; row++ {
		for col := x; col < x+width; col++ {
			s.occupied[[2]int{col, row}] = struct{}{}
		}
	}
	return true, nil
}
