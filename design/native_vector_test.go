package design

import (
	"bytes"
	"testing"
)

func triangle() Vector {
	return Vector{Width: 100, Height: 100, Winding: "NONZERO", Vertices: []VectorPoint{{X: 10, Y: 90}, {X: 50, Y: 10}, {X: 90, Y: 90}}, Edges: []VectorEdge{{Start: 0, End: 1}, {Start: 1, End: 2}, {Start: 2, End: 0}}, Loops: [][]uint32{{0, 1, 2}}}
}
func TestNativeVectorHistoryAndArchive(t *testing.T) {
	ctx := t.Context()
	d, err := New("Page")
	if err != nil {
		t.Fatal(err)
	}
	n := Node{Type: "VECTOR", Parent: d.Pages()[0].ID, Width: 100, Height: 100}
	v := triangle()
	if err = n.SetVector(v); err != nil {
		t.Fatal(err)
	}
	style := PaintStyle{Fills: []Paint{{Kind: "LINEAR", Gradient: &PaintGradient{Transform: [6]float32{1, 0, 0, 0, 1, 0}, Stops: []PaintStop{{Position: 0, Color: Color{R: 1, A: 1}}, {Position: 1, Color: Color{B: 1, A: 1}}}}}}}
	if err = n.SetPaintStyle(style); err != nil {
		t.Fatal(err)
	}
	id, err := d.Add(n)
	if err != nil {
		t.Fatal(err)
	}
	before, err := d.Revision(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	if err = d.WriteArchive(ctx, &b); err != nil {
		t.Fatal(err)
	}
	d, err = OpenArchive(ctx, bytes.NewReader(b.Bytes()), int64(b.Len()))
	if err != nil {
		t.Fatal(err)
	}
	after, err := d.Revision(ctx)
	if err != nil || after != before {
		t.Fatal("archive revision", err)
	}
	invalid := triangle()
	invalid.Edges[2].End = 9
	if err = d.SetVector(ctx, id, invalid); err == nil {
		t.Fatal("invalid vector committed")
	}
	bad := style
	bad.Fills[0].Gradient.Transform = [6]float32{}
	if err = d.SetPaintStyle(ctx, id, bad); err == nil {
		t.Fatal("singular paint committed")
	}
	if rev, e := d.Revision(ctx); e != nil || rev != before {
		t.Fatal("failed edit changed revision", e)
	}
	h, err := NewHistory(ctx, d, HistoryOptions{})
	if err != nil {
		t.Fatal(err)
	}
	_, err = h.Edit(ctx, before, func(draft *Document) error {
		n, _ := draft.Node(id)
		n.Width = 200
		n.Height = 150
		return draft.Update(n)
	})
	if err != nil {
		t.Fatal(err)
	}
	n, _ = d.Node(id)
	v, err = n.Vector()
	if err != nil {
		t.Fatal(err)
	}
	scaled := v.CodecNetwork(n.Width, n.Height)
	if scaled.Vertices[1].X != 100 || scaled.Vertices[1].Y != 15 {
		t.Fatal("resize did not scale geometry", scaled.Vertices)
	}
	if _, err = h.Undo(ctx, ""); err != nil {
		t.Fatal(err)
	}
	if rev, e := d.Revision(ctx); e != nil || rev != before {
		t.Fatal("undo did not restore vector", e)
	}
}
