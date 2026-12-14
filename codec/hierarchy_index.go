package codec

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// linkIndexedHierarchy is used only while opening a new, ordinary document.
// The transient record-index table retains the already decoded full Node
// values. Each parent is looked up once and sibling sorting uses direct
// indices instead of hashing a pair of IDs for every comparison.
func (d *Document) linkIndexedHierarchy(ctx context.Context) error {
	rows := make([]*Node, len(d.records))
	parents := make([]uint32, len(rows)) // record index + 1, or zero
	offsets := make([]uint32, len(rows)+1)
	hasRoot := false
	var root *Node
	for _, id := range d.order {
		if err := ctx.Err(); err != nil {
			return err
		}
		n := d.nodes[id]
		if n == nil || n.recordIndex < 0 || n.recordIndex >= len(rows) || rows[n.recordIndex] != nil {
			return errors.New("FIG source record index out of range or repeated")
		}
		rows[n.recordIndex] = n
		d.hasSlotStorage = d.hasSlotStorage || n.IsSlotContent
		if n.Kind == "DOCUMENT" {
			if hasRoot || n.HasParent {
				return errors.New("FIG 根图层不唯一或存在父级")
			}
			d.root, hasRoot, root = id, true, n
		}
		if n.HasParent {
			p := d.nodes[n.Parent]
			if p != nil {
				if p.recordIndex < 0 || p.recordIndex >= len(rows) {
					return errors.New("FIG source record index out of range")
				}
				parents[n.recordIndex] = uint32(p.recordIndex + 1)
				if !(p.Kind == "CANVAS" && n.IsSlotContent) {
					offsets[p.recordIndex]++
				}
			}
		}
	}
	if !hasRoot {
		return errors.New("FIG 画布缺少文档根")
	}
	// Allocate exact, nonoverlapping sibling ranges. A full slice expression
	// prevents subsequent appends from touching a different parent's range.
	// Initially offsets[i] is the count. Prefix sums make it the
	// exclusive end; reverse insertion turns it into the start.
	var total uint32
	for i := range rows {
		total += offsets[i]
		offsets[i] = total
	}
	offsets[len(rows)] = total
	indices := make([]uint32, total)
	for i, n := range slices.Backward(rows) {
		if i&1023 == 0 {
			if e := ctx.Err(); e != nil {
				return e
			}
		}
		if n == nil || parents[i] == 0 {
			continue
		}
		pi := parents[i] - 1
		p := rows[pi]
		if p.Kind == "CANVAS" && n.IsSlotContent {
			continue
		}
		offsets[pi]--
		indices[offsets[pi]] = uint32(i)
	}
	for i, p := range rows {
		if i&1023 == 0 {
			if e := ctx.Err(); e != nil {
				return e
			}
		}
		if p == nil || offsets[i] == offsets[i+1] {
			continue
		}
		children := indices[offsets[i]:offsets[i+1]]
		slices.SortStableFunc(children, func(a, b uint32) int { return strings.Compare(rows[a].Position, rows[b].Position) })
		p.Children = make([]ID, len(children))
		for j, at := range children {
			p.Children[j] = rows[at].ID
		}
	}
	for _, id := range root.Children {
		if d.nodes[id].Kind == "CANVAS" {
			d.pages = append(d.pages, id)
		}
	}
	if len(d.pages) == 0 {
		return errors.New("FIG 画布缺少页面")
	}
	return validateIndexedParents(ctx, rows, parents)
}

func validateIndexedParents(ctx context.Context, rows []*Node, parents []uint32) error {
	checked := make([]uint16, len(rows))
	path := make([]uint32, 0, 32)
	for i, n := range rows {
		if n == nil || checked[i] > 1 {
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
