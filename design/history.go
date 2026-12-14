package design

import (
	"context"
	"errors"
	"fmt"
	"slices"
)

// ErrHistoryEmpty is returned when an undo or redo has no retained entry.
var ErrHistoryEmpty = errors.New("gofig history has no entry")

// ErrHistoryBudget means one edit would exceed the configured history budget.
// Such edits are rejected before modifying the document.
var ErrHistoryBudget = errors.New("gofig history budget exceeded")

// HistoryOptions bounds retained reversible records. Bytes counts canonical
// record payloads and changed asset bytes, not Go heap size. A transaction
// larger than either limit is rejected rather than committed without history.
type HistoryOptions struct {
	MaxEntries int
	MaxBytes   int64
}

type historyEntry struct {
	change *ChangeSet
	size   int64
}

// History records reversible native edits to a single document. All operations
// must be serialized by the owner; a change made outside this history is
// detected through the document's exact logical revision. No persistence or
// application-level authorization is performed here.
type History struct {
	doc        *Document
	revision   string
	options    HistoryOptions
	undo, redo []historyEntry
	bytes      int64
}

// HistoryState describes the retained history, without exposing mutable data.
type HistoryState struct {
	Revision   string
	Undo, Redo int
	Bytes      int64
}

func NewHistory(ctx context.Context, d *Document, o HistoryOptions) (*History, error) {
	if d == nil {
		return nil, errors.New("document required")
	}
	if o.MaxEntries == 0 {
		o.MaxEntries = 64
	}
	if o.MaxBytes == 0 {
		o.MaxBytes = 64 << 20
	}
	if o.MaxEntries < 1 || o.MaxEntries > 10000 || o.MaxBytes < 1 || o.MaxBytes > MaxTotalAssetBytes {
		return nil, errors.New("invalid history limits")
	}
	if err := d.Validate(ctx); err != nil {
		return nil, err
	}
	rev, err := d.Revision(ctx)
	if err != nil {
		return nil, err
	}
	return &History{doc: d, revision: rev, options: o}, nil
}

func (h *History) State() HistoryState {
	if h == nil {
		return HistoryState{}
	}
	return HistoryState{Revision: h.revision, Undo: len(h.undo), Redo: len(h.redo), Bytes: h.bytes}
}

func (h *History) check(ctx context.Context, expected string) error {
	if h == nil || h.doc == nil {
		return errors.New("history required")
	}
	if expected != "" && expected != h.revision {
		return ErrRevisionConflict
	}
	rev, err := h.doc.Revision(ctx)
	if err != nil {
		return err
	}
	if rev != h.revision {
		return ErrRevisionConflict
	}
	return ctx.Err()
}

func (c *ChangeSet) historySize(ctx context.Context) (int64, error) {
	// Account for changed records plus IDs and fixed delta metadata.
	var total int64 = 256
	for _, delta := range c.nodes {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		total += int64(len(delta.id) + 64)
		for _, node := range []*Node{delta.before, delta.after} {
			if node == nil {
				continue
			}
			raw, err := canonical(*node)
			if err != nil {
				return 0, err
			}
			total += int64(len(raw))
		}
	}
	for _, delta := range c.assets {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		total += int64(len(delta.id)+64) + int64(len(delta.before)) + int64(len(delta.after))
	}
	return total, nil
}

// Edit commits a new atomic revision and clears redo entries. An expected
// revision may be supplied for optimistic concurrency. Older undo entries
// are evicted to honor the configured bounds; failed edits retain both stacks.
func (h *History) Edit(ctx context.Context, expected string, apply func(*Document) error) (HistoryState, error) {
	if apply == nil {
		return h.State(), errors.New("edit callback required")
	}
	if err := h.check(ctx, expected); err != nil {
		return h.State(), err
	}
	var change *ChangeSet
	var size int64
	err := h.doc.Edit(ctx, func(draft *Document) error {
		if err := apply(draft); err != nil {
			return err
		}
		var err error
		change, err = NewChangeSet(ctx, h.doc, draft)
		if err != nil {
			return err
		}
		if change.before == change.after {
			return nil
		}
		size, err = change.historySize(ctx)
		if err != nil {
			return err
		}
		if size > h.options.MaxBytes {
			return ErrHistoryBudget
		}
		return ctx.Err()
	})
	if err != nil {
		return h.State(), err
	}
	if change.before == change.after {
		return h.State(), nil
	}
	for _, e := range h.redo {
		h.bytes -= e.size
	}
	h.redo = nil
	for len(h.undo) >= h.options.MaxEntries || h.bytes+size > h.options.MaxBytes {
		h.bytes -= h.undo[0].size
		h.undo = slices.Delete(h.undo, 0, 1)
	}
	h.undo = append(h.undo, historyEntry{change, size})
	h.bytes += size
	h.revision = change.after
	return h.State(), nil
}

// DryRun evaluates and validates a candidate, returning a reversible change
// set without modifying the source or recording history. The caller may
// inspect its revision and change counts before deciding to perform an edit.
func (h *History) DryRun(ctx context.Context, expected string, apply func(*Document) error) (*ChangeSet, error) {
	if apply == nil {
		return nil, errors.New("edit callback required")
	}
	if err := h.check(ctx, expected); err != nil {
		return nil, err
	}
	// Work on a detached native snapshot; asset buffers are immutable and
	// shared by the existing Edit implementation.
	draft := *h.doc
	return draft.EditWithChanges(ctx, apply)
}

func (h *History) Undo(ctx context.Context, expected string) (HistoryState, error) {
	if err := h.check(ctx, expected); err != nil {
		return h.State(), err
	}
	if len(h.undo) == 0 {
		return h.State(), ErrHistoryEmpty
	}
	i := len(h.undo) - 1
	e := h.undo[i]
	if err := e.change.Undo(ctx, h.doc); err != nil {
		return h.State(), err
	}
	h.undo = slices.Delete(h.undo, i, i+1)
	h.redo = append(h.redo, e)
	h.revision = e.change.before
	return h.State(), nil
}

func (h *History) Redo(ctx context.Context, expected string) (HistoryState, error) {
	if err := h.check(ctx, expected); err != nil {
		return h.State(), err
	}
	if len(h.redo) == 0 {
		return h.State(), ErrHistoryEmpty
	}
	i := len(h.redo) - 1
	e := h.redo[i]
	if err := e.change.Apply(ctx, h.doc); err != nil {
		return h.State(), err
	}
	h.redo = slices.Delete(h.redo, i, i+1)
	h.undo = append(h.undo, e)
	h.revision = e.change.after
	return h.State(), nil
}

// Reset explicitly discards the retained history and adopts the current
// validated document revision, for example after loading an external update.
func (h *History) Reset(ctx context.Context) error {
	if h == nil || h.doc == nil {
		return fmt.Errorf("history required")
	}
	if err := h.doc.Validate(ctx); err != nil {
		return err
	}
	rev, err := h.doc.Revision(ctx)
	if err != nil {
		return err
	}
	h.revision = rev
	h.undo = nil
	h.redo = nil
	h.bytes = 0
	return nil
}
