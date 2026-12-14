package codec

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// Link the compact rows directly. Every live source row has a contiguous
// compact index even when removed source records occupy wire positions.
// The transient parent and child indexes share the same source-order,
// slot-exclusion, stable-position and cycle/depth rules as ordinary Open.
func (d *Document) linkCompactIndexedHierarchy(ctx context.Context) error {
	s := d.compact
	n := len(s.rows)
	parents := make([]uint32, n)
	offsets := make([]uint32, n+1)
	root := -1
	for i := range s.rows {
		if err := ctx.Err(); err != nil {
			return err
		}
		row := &s.rows[i]
		d.hasSlotStorage = d.hasSlotStorage || row.IsSlotContent
		if row.Kind == "DOCUMENT" {
			if root >= 0 || row.HasParent {
				return errors.New("FIG 根图层不唯一或存在父级")
			}
			root = i
			d.root = row.ID
		}
		if row.HasParent {
			if j, ok := s.byID[row.Parent]; ok {
				if j < 0 || j >= n {
					return errors.New("invalid compact parent index")
				}
				parents[i] = uint32(j + 1)
				if !(s.rows[j].Kind == "CANVAS" && row.IsSlotContent) {
					offsets[j]++
				}
			}
		}
	}
	if root < 0 {
		return errors.New("FIG 画布缺少文档根")
	}
	var total uint32
	for i := range s.rows {
		total += offsets[i]
		offsets[i] = total
	}
	offsets[n] = total
	indices := make([]uint32, total)
	for i := n - 1; i >= 0; i-- {
		if i&1023 == 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
		}
		if parents[i] == 0 {
			continue
		}
		p := parents[i] - 1
		if s.rows[p].Kind == "CANVAS" && s.rows[i].IsSlotContent {
			continue
		}
		offsets[p]--
		indices[offsets[p]] = uint32(i)
	}
	for i := range s.rows {
		if i&1023 == 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
		}
		children := indices[offsets[i]:offsets[i+1]]
		if len(children) == 0 {
			continue
		}
		slices.SortStableFunc(children, func(a, b uint32) int { return strings.Compare(s.rows[a].Position, s.rows[b].Position) })
		ids := make([]ID, len(children))
		for j, c := range children {
			ids[j] = s.rows[c].ID
			if i == root && s.rows[c].Kind == "CANVAS" {
				d.pages = append(d.pages, ids[j])
			}
		}
		s.rows[i].Children = ids
	}
	if len(d.pages) == 0 {
		return errors.New("FIG 画布缺少页面")
	}
	// The record-indexed depth states are indexed by immutable compact
	// row rather than by wire record. Both exclude removed records.
	return validateCompactIndexedParents(ctx, s.rows, parents)
}

func validateCompactIndexedParents(ctx context.Context, rows []compactNode, parents []uint32) error {
	checked := make([]uint16, len(rows))
	path := make([]uint32, 0, 32)
	for i := range rows {
		if checked[i] > 1 {
			continue
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		path = path[:0]
		depth := 0
		for at := uint32(i + 1); at != 0; at = parents[at-1] {
			state := checked[at-1]
			if state != 0 {
				if state == 1 {
					return fmt.Errorf("FIG 父级关系出现循环: %s", rows[at-1].ID)
				}
				depth = int(state) - 1
				break
			}
			checked[at-1] = 1
			path = append(path, at-1)
			if len(path) > 256 {
				return errors.New("FIG 图层嵌套超过 256 层")
			}
		}
		for _, at := range slices.Backward(path) {
			depth++
			if depth > 256 {
				return errors.New("FIG 图层嵌套超过 256 层")
			}
			checked[at] = uint16(depth + 1)
		}
	}
	return ctx.Err()
}
