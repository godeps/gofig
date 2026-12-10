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
	next := newCompactStore(len(d.order))
	stacks := make(map[stackBits]*StackLayout)
	for _, id := range d.order {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		if n, exists := d.nodes[id]; exists {
			if n == nil {
				return false, errors.New("deleted record in live source order")
			}
			copy := cloneNodeSummary(*n)
			next.add(&copy, stacks)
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
