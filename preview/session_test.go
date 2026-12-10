package preview

import (
	"reflect"
	"testing"

	figcodec "github.com/godeps/gofig/codec"
)

func TestLayoutSessionInvalidatesChangedIsland(t *testing.T) {
	ctx := t.Context()
	d, e := figcodec.NewDocument(ctx, "Page")
	if e != nil {
		t.Fatal(e)
	}
	page := d.Pages()[0]
	mk := func(parent figcodec.ID, name string, x, w float32) figcodec.ID {
		t.Helper()
		kind := "RECTANGLE"
		if parent == page {
			kind = "FRAME"
		}
		color := figcodec.Color{R: .4, G: .6, B: .8, A: 1}
		id, e := d.AddLayer(ctx, figcodec.LayerSpec{Kind: kind, Name: name, Parent: parent, Bounds: figcodec.Bounds{X: x, Width: w, Height: 40}, Solid: &color})
		if e != nil {
			t.Fatal(e)
		}
		return id
	}
	a, b := mk(page, "A", 0, 150), mk(page, "B", 180, 150)
	a1, b1 := mk(a, "a1", 5, 20), mk(b, "b1", 5, 20)
	viewport := Viewport{Bounds: figcodec.Bounds{Width: 400, Height: 100}, Width: 400, Height: 100}
	ids := []figcodec.ID{a, b}
	s := NewLayoutSession(d, nil)
	check := func() {
		t.Helper()
		got, e := s.SelectionFrame(ctx, ids, viewport)
		if e != nil {
			t.Fatal(e)
		}
		want, e := NewLayoutView(d, nil).SelectionFrame(ctx, ids, viewport)
		if e != nil {
			t.Fatal(e)
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatal("cached layout differs from fresh projection")
		}
	}
	check()
	if !s.last.Eligible || !s.last.FullReset {
		t.Fatalf("initial cache scope: %+v", s.last)
	}
	check()
	if s.last.FullReset || len(s.last.Dirty) != 0 {
		t.Fatalf("unchanged cache: %+v", s.last)
	}
	w := float32(60)
	if e = d.SetGeometry(ctx, a1, figcodec.GeometryChange{Width: &w}); e != nil {
		t.Fatal(e)
	}
	check()
	dirty := map[figcodec.ID]bool{}
	for _, id := range s.last.Dirty {
		dirty[id] = true
	}
	if s.last.FullReset || !dirty[a] || !dirty[a1] || dirty[b] || dirty[b1] {
		t.Fatalf("wrong dirty islands: %+v", s.last)
	}
	if e = d.Delete(ctx, a1); e != nil {
		t.Fatal(e)
	}
	check()
	if s.last.FullReset {
		t.Fatal("local deletion reset all islands")
	}
	if e = d.Rename(ctx, page, "New page"); e != nil {
		t.Fatal(e)
	}
	check()
	if !s.last.FullReset {
		t.Fatal("boundary change did not reset")
	}
	// Unsupported layer kind causes a safe full reset, never stale cache.
	_, e = d.AddLayer(ctx, figcodec.LayerSpec{Kind: "LINE", Parent: page, Name: "Other", Bounds: figcodec.Bounds{Width: 50, Height: 1}})
	if e != nil {
		t.Fatal(e)
	}
	check()
	if s.last.Eligible || !s.last.FullReset {
		t.Fatal("unsupported document cached")
	}
}
