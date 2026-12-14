package design

import (
	"context"
	"errors"
	"fmt"
)

// ChangeSet retains only modified native records and immutable asset data.
// It is tied to one document identity and exact before/after logical revisions.
// It is an in-memory editing primitive, not a persistent history file format.
type ChangeSet struct {
	documentID    string
	before, after string
	nodes         []nodeDelta
	assets        []assetDelta
}

type nodeDelta struct {
	id            string
	before, after *Node
}
type assetDelta struct {
	id            string
	before, after []byte
}

// Revisions returns the logical revision at either end of this change.
func (c *ChangeSet) Revisions() (before, after string) { return c.before, c.after }

// Counts reports changed node records and changed asset references.
func (c *ChangeSet) Counts() (nodes, assets int) { return len(c.nodes), len(c.assets) }

// NewChangeSet computes a reversible change between two validated revisions.
// Compatibility source fragments and the document identity must be unchanged.
func NewChangeSet(ctx context.Context, before, after *Document) (*ChangeSet, error) {
	if before == nil || after == nil {
		return nil, errors.New("two documents required")
	}
	for _, d := range []*Document{before, after} {
		if err := d.Validate(ctx); err != nil {
			return nil, err
		}
	}
	if before.manifest.DocumentID != after.manifest.DocumentID || !sameCompatibility(before, after) {
		return nil, errors.New("changeset requires the same document and source")
	}
	c := &ChangeSet{documentID: before.manifest.DocumentID}
	var err error
	c.before, err = before.Revision(ctx)
	if err != nil {
		return nil, err
	}
	c.after, err = after.Revision(ctx)
	if err != nil {
		return nil, err
	}
	for _, id := range keys(before.nodes, after.nodes) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		a, aok := before.nodes[id]
		b, bok := after.nodes[id]
		same, err := equalNode(a, aok, b, bok)
		if err != nil {
			return nil, err
		}
		if same {
			continue
		}
		entry := nodeDelta{id: id}
		if aok {
			v := cloneNode(a)
			entry.before = &v
		}
		if bok {
			v := cloneNode(b)
			entry.after = &v
		}
		c.nodes = append(c.nodes, entry)
	}
	for _, id := range keys(before.assets, after.assets) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		a, aok := before.assets[id]
		b, bok := after.assets[id]
		if aok == bok {
			continue
		} // same SHA256 means identical validated content
		// Document asset storage is immutable and not exposed to callers.
		c.assets = append(c.assets, assetDelta{id: id, before: a, after: b})
	}
	return c, ctx.Err()
}

// EditWithChanges applies an edit atomically and returns its reversible delta.
// The additional full validation and revision computation are opt-in costs.
func (d *Document) EditWithChanges(ctx context.Context, apply func(*Document) error) (*ChangeSet, error) {
	if d == nil || apply == nil {
		return nil, errors.New("document and edit required")
	}
	var c *ChangeSet
	err := d.Edit(ctx, func(draft *Document) error {
		if err := apply(draft); err != nil {
			return err
		}
		var err error
		c, err = NewChangeSet(ctx, d, draft)
		return err
	})
	if err != nil {
		return nil, err
	}
	return c, nil
}

// Apply replays the delta; Undo replays it backwards. Both verify the exact
// current revision, validate the resulting document, and verify its revision
// before publishing. An intervening edit is never overwritten implicitly.
func (c *ChangeSet) Apply(ctx context.Context, d *Document) error { return c.apply(ctx, d, false) }
func (c *ChangeSet) Undo(ctx context.Context, d *Document) error  { return c.apply(ctx, d, true) }

func (c *ChangeSet) apply(ctx context.Context, d *Document, reverse bool) error {
	if c == nil || d == nil {
		return errors.New("changeset and document required")
	}
	if c.documentID != d.manifest.DocumentID {
		return ErrRevisionConflict
	}
	expected, target := c.before, c.after
	if reverse {
		expected, target = target, expected
	}
	actual, err := d.Revision(ctx)
	if err != nil {
		return err
	}
	if actual != expected {
		return ErrRevisionConflict
	}
	return d.Edit(ctx, func(draft *Document) error {
		// Edit creates a separate node map and fresh derived caches. Apply
		// the complete delta before graph validation, not one node at a time.
		for _, entry := range c.nodes {
			if err := ctx.Err(); err != nil {
				return err
			}
			n := entry.after
			if reverse {
				n = entry.before
			}
			if n == nil {
				delete(draft.nodes, entry.id)
			} else {
				draft.nodes[entry.id] = cloneNode(*n)
			}
		}
		for _, entry := range c.assets {
			if err := ctx.Err(); err != nil {
				return err
			}
			data := entry.after
			if reverse {
				data = entry.before
			}
			if data == nil {
				delete(draft.assets, entry.id)
			} else {
				draft.assets[entry.id] = data
			}
		}
		if err := draft.Validate(ctx); err != nil {
			return err
		}
		rev, err := draft.Revision(ctx)
		if err != nil {
			return err
		}
		if rev != target {
			return fmt.Errorf("%w: resulting revision", ErrRevisionConflict)
		}
		return ctx.Err()
	})
}
