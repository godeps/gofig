package codec

import (
	"context"
	"errors"
	"fmt"
	"slices"
)

// InsertLayersAt 将同一容器内的一组图层按给定顺序移到目标位置，保留其他子项的相对顺序。
func (d *Document) InsertLayersAt(ctx context.Context, parentID ID, ids []ID, index int) error {
	parent := d.nodeRef(parentID)
	if parent == nil || index < 0 {
		return errors.New("插入位置或父容器无效")
	}
	moved := make(map[ID]bool, len(ids))
	for _, id := range ids {
		n := d.nodeRef(id)
		if n == nil || !n.HasParent || n.Parent != parentID || moved[id] {
			return errors.New("插入图层必须是同一容器的不同子项")
		}
		moved[id] = true
	}
	if len(ids) == 0 {
		return nil
	}
	current := parent.Children
	remaining := make([]ID, 0, len(current))
	for _, id := range current {
		if !moved[id] {
			remaining = append(remaining, id)
		}
	}
	index = min(index, len(remaining))
	order := slices.Insert(remaining, index, ids...)
	if slices.Equal(current, order) {
		return nil
	}
	if err := d.checkPlacedBooleanEdits(ctx, parent); err != nil {
		return err
	}
	// 在相邻键间生成有序位置，通常只更新新增图层的源记录。
	var low, high string
	if index > 0 {
		low = d.nodeRef(order[index-1]).Position
	}
	if next := index + len(ids); next < len(order) {
		high = d.nodeRef(order[next]).Position
	}
	keys := make(map[ID]string, len(ids))
	for _, id := range ids {
		next := low + "!"
		if high != "" && next >= high {
			// 例如头两个键为“!”和“!!”，中间没有合法键。复用已有槽位或统一生成新键。
			keys = make(map[ID]string)
			strict := true
			for i := 1; i < len(current); i++ {
				if d.nodeRef(current[i-1]).Position >= d.nodeRef(current[i]).Position {
					strict = false
					break
				}
			}
			for i, child := range order {
				k := d.nodeRef(current[i]).Position
				if !strict {
					k = fmt.Sprintf("!%08x", i)
				}
				if k != d.nodeRef(child).Position {
					keys[child] = k
				}
			}
			break
		}
		keys[id], low = next, next
	}
	patches := make(map[ID][]byte, len(keys))
	for id, k := range keys {
		record, err := d.encodePatch(ctx, d.nodeRef(id), map[string]any{"parentIndex": encodeParent(parentID, k)})
		if err != nil {
			return err
		}
		patches[id] = record
	}
	for id, record := range patches {
		n := d.mutableNode(id)
		d.records[n.recordIndex] = record
		n.Position = keys[id]
	}
	parent = d.mutableNode(parentID)
	parent.Children = order
	d.invalidateBooleansFrom(parent)
	d.edited = true
	return nil
}
