package design

import (
	"errors"
	"strings"
	"testing"
)

func TestHistoryBoundedUndoRedoDryRun(t *testing.T) {
	ctx := t.Context()
	d, e := New("Page")
	if e != nil {
		t.Fatal(e)
	}
	page := d.Pages()[0].ID
	id, e := d.Add(Node{Parent: page, Type: "RECTANGLE", Name: "start", Width: 10, Height: 10})
	if e != nil {
		t.Fatal(e)
	}
	h, e := NewHistory(ctx, d, HistoryOptions{MaxEntries: 2, MaxBytes: 4096})
	if e != nil {
		t.Fatal(e)
	}
	edit := func(name string) func(*Document) error {
		return func(draft *Document) error { n, _ := draft.Node(id); n.Name = name; return draft.Update(n) }
	}
	initial := h.State()
	change, e := h.DryRun(ctx, initial.Revision, edit("candidate"))
	if e != nil {
		t.Fatal(e)
	}
	a, b := change.Revisions()
	if a != initial.Revision || a == b || h.State() != initial {
		t.Fatal("dry run changed history")
	}
	n, _ := d.Node(id)
	if n.Name != "start" {
		t.Fatal("dry run modified source")
	}
	for _, name := range []string{"one", "two", "three"} {
		if _, e := h.Edit(ctx, h.State().Revision, edit(name)); e != nil {
			t.Fatal(e)
		}
	}
	if h.State().Undo != 2 {
		t.Fatal("entry bound", h.State())
	}
	if _, e := h.Undo(ctx, "stale"); !errors.Is(e, ErrRevisionConflict) {
		t.Fatal("stale revision", e)
	}
	for range 2 {
		if _, e := h.Undo(ctx, h.State().Revision); e != nil {
			t.Fatal(e)
		}
	}
	n, _ = d.Node(id)
	if n.Name != "one" {
		t.Fatal("eviction changed earliest retained state", n.Name)
	}
	if _, e := h.Undo(ctx, ""); !errors.Is(e, ErrHistoryEmpty) {
		t.Fatal(e)
	}
	if _, e := h.Redo(ctx, ""); e != nil {
		t.Fatal(e)
	}
	n, _ = d.Node(id)
	if n.Name != "two" {
		t.Fatal(n.Name)
	}
	before := h.State()
	if _, e := h.Edit(ctx, "", edit(strings.Repeat("x", 4000))); !errors.Is(e, ErrHistoryBudget) {
		t.Fatal("large edit", e)
	}
	if h.State() != before {
		t.Fatal("failed edit mutated history")
	}
	if _, e := h.Edit(ctx, "", edit("branch")); e != nil {
		t.Fatal(e)
	}
	if h.State().Redo != 0 {
		t.Fatal("redo not cleared")
	}
	n, _ = d.Node(id)
	n.Name = "external"
	if e := d.Update(n); e != nil {
		t.Fatal(e)
	}
	if _, e := h.Undo(ctx, ""); !errors.Is(e, ErrRevisionConflict) {
		t.Fatal("external edit not detected", e)
	}
	if e := h.Reset(ctx); e != nil {
		t.Fatal(e)
	}
	if h.State().Undo != 0 || h.State().Redo != 0 || h.State().Bytes != 0 {
		t.Fatal(h.State())
	}
}
