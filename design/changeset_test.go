package design

import (
	"bytes"
	"errors"
	"image"
	"image/png"
	"testing"
)

func TestChangeSetUndoRedo(t *testing.T) {
	ctx := t.Context()
	d, err := New("page")
	if err != nil {
		t.Fatal(err)
	}
	page := d.Pages()[0].ID
	base, err := d.Revision(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var bitmap bytes.Buffer
	if err := png.Encode(&bitmap, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	var id, asset string
	delta, err := d.EditWithChanges(ctx, func(draft *Document) error {
		var err error
		asset, err = draft.AddAsset(bitmap.Bytes())
		if err != nil {
			return err
		}
		id, err = draft.Add(Node{Parent: page, Type: "RECTANGLE", Width: 2, Height: 2, Image: asset})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if n, a := delta.Counts(); n != 1 || a != 1 {
		t.Fatal(n, a)
	}
	a, b := delta.Revisions()
	if a != base || a == b {
		t.Fatal(a, b)
	}
	if len(d.Children(page)) != 1 {
		t.Fatal("add missing")
	}
	if err = delta.Undo(ctx, d); err != nil {
		t.Fatal(err)
	}
	if len(d.Children(page)) != 0 {
		t.Fatal("undo left child index")
	}
	if _, ok := d.Asset(asset); ok {
		t.Fatal("undo left asset")
	}
	if err = delta.Apply(ctx, d); err != nil {
		t.Fatal(err)
	}
	if _, ok := d.Node(id); !ok {
		t.Fatal("redo lost node")
	}
	if err = delta.Apply(ctx, d); !errors.Is(err, ErrRevisionConflict) {
		t.Fatal("stale redo", err)
	}
	n, _ := d.Node(id)
	n.Name = "independent edit"
	if err = d.Update(n); err != nil {
		t.Fatal(err)
	}
	if err = delta.Undo(ctx, d); !errors.Is(err, ErrRevisionConflict) {
		t.Fatal("stale undo", err)
	}
	n, _ = d.Node(id)
	if n.Name != "independent edit" {
		t.Fatal("overwrote intervening edit")
	}
}

func TestChangeSetFailedTransaction(t *testing.T) {
	d, err := New("page")
	if err != nil {
		t.Fatal(err)
	}
	stop := errors.New("stop")
	page := d.Pages()[0].ID
	c, err := d.EditWithChanges(t.Context(), func(draft *Document) error {
		if _, err := draft.Add(Node{Type: "RECTANGLE", Parent: page}); err != nil {
			return err
		}
		return stop
	})
	if c != nil || !errors.Is(err, stop) || len(d.Children(page)) != 0 {
		t.Fatal(c, err)
	}
}
