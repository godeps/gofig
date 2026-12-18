package codec

import (
	"context"
	"errors"
)

// Recompact releases materialized summaries and deleted cold rows at a
// host-selected idle boundary. It does not reparse, rewrite, or compact the
// original FIG wire data. The replacement is built before publishing it.
func (d *Document) Recompact(ctx context.Context) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if d.compact == nil {
		return false, nil
	}
	if d.sharedNodes != nil {
		return false, errors.New("cannot recompact inside an edit transaction")
	}
	if len(d.nodes) == 0 {
		return false, nil
	}
	if len(d.order) >= compactPageSize && len(d.order) == len(d.compact.byID) {
		if changed, err := d.repackPages(ctx); changed || err != nil {
			return changed, err
		}
	}
	next := newCompactStore(len(d.order))
	interner := newCompactInterner()
	for _, id := range d.order {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		if n, exists := d.nodes[id]; exists {
			if n == nil {
				return false, errors.New("deleted record in live source order")
			}
			copy := cloneNodeSummary(*n)
			next.add(&copy, interner)
			continue
		}
		cold := d.compact.get(id)
		if cold == nil {
			return false, errors.New("missing compact source row")
		}
		next.byID[id] = len(next.rows)
		next.rows = append(next.rows, *cold)
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	d.compact = next
	d.nodes = make(map[ID]*Node)
	return true, nil
}

// RecompactIfNeeded lets an editor apply an explicit overlay-entry budget.
// It includes materialized reads, mutations and tombstones. No implicit
// global GC or unbounded work is performed on the edit hot path.
func (d *Document) RecompactIfNeeded(ctx context.Context, maxOverlayEntries int) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if maxOverlayEntries < 1 {
		return false, errors.New("overlay budget must be positive")
	}
	if d.compact == nil || len(d.nodes) < maxOverlayEntries {
		return false, nil
	}
	return d.Recompact(ctx)
}

const compactPageSize = 128

// repackPages shares immutable pages and the ID index with existing snapshots.
// Any insertion or tombstone requires rebuilding the index in source order.
// Copy the original contiguous storage into independent pages once so a
// single cold row cannot retain all of an obsolete backing array.
func (d *Document) repackPages(ctx context.Context) (bool, error) {
	old := d.compact
	for id, n := range d.nodes {
		if _, ok := old.byID[id]; !ok || n == nil {
			return false, nil
		}
	}
	pages := make([][]compactNode, (len(d.order)+compactPageSize-1)/compactPageSize)
	copied := make([]bool, len(pages))
	if old.pages == nil {
		for i := range pages {
			if err := ctx.Err(); err != nil {
				return false, err
			}
			start := i * compactPageSize
			pages[i] = append([]compactNode(nil), old.rows[start:min(start+compactPageSize, len(old.rows))]...)
			copied[i] = true
		}
	} else {
		copy(pages, old.pages)
	}
	interner := newCompactInterner()
	for id, n := range d.nodes {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		index := old.byID[id]
		page := index / compactPageSize
		if !copied[page] {
			pages[page] = append([]compactNode(nil), pages[page]...)
			copied[page] = true
		}
		node := cloneNodeSummary(*n)
		pages[page][index%compactPageSize] = packCompactNode(&node, interner)
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	d.compact = &compactStore{byID: old.byID, pages: pages}
	d.nodes = make(map[ID]*Node)
	return true, nil
}
