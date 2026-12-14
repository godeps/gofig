package design

import (
	"bytes"
	"testing"
)

func TestNativeGridArchiveAndRollback(t *testing.T) {
	ctx := t.Context()
	d, err := New("Grid")
	if err != nil {
		t.Fatal(err)
	}
	n := Node{Type: "FRAME", Parent: d.Pages()[0].ID, Width: 200, Height: 100}
	grid := Grid{Columns: []GridTrack{{Sizing: "FIXED", Value: 50}, {Sizing: "FLEX", Value: 1}}, Rows: []GridTrack{{Sizing: "FIXED", Value: 30}}, ColumnGap: 10}
	if err = n.SetNativeLayout(NativeLayout{Grid: &grid}); err != nil {
		t.Fatal(err)
	}
	id, err := d.Add(n)
	if err != nil {
		t.Fatal(err)
	}
	n = Node{Type: "RECTANGLE", Parent: id, Width: 20, Height: 20}
	if err = n.SetNativeLayout(NativeLayout{Cell: &GridCell{Column: 2, Row: 1}, Grow: 1, Stretch: true}); err != nil {
		t.Fatal(err)
	}
	child, err := d.Add(n)
	if err != nil {
		t.Fatal(err)
	}
	v, err := d.ResolveNative(ctx)
	if err != nil {
		t.Fatal(err)
	}
	actual, _ := v.Node(child)
	if actual.X != 60 || actual.Width != 140 || actual.Height != 30 {
		t.Fatal(actual)
	}
	revision, err := d.Revision(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var raw bytes.Buffer
	if err = d.WriteArchive(ctx, &raw); err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenArchive(ctx, bytes.NewReader(raw.Bytes()), int64(raw.Len()))
	if err != nil {
		t.Fatal(err)
	}
	after, err := reopened.Revision(ctx)
	if err != nil || after != revision {
		t.Fatal("archive changed logical revision", err)
	}
	if err = reopened.SetNativeLayout(ctx, child, NativeLayout{Cell: &GridCell{Column: 3, Row: 1}}); err == nil {
		t.Fatal("invalid cell accepted")
	}
	after, err = reopened.Revision(ctx)
	if err != nil || after != revision {
		t.Fatal("invalid grid edit committed", err)
	}
}
