package scene_test

import (
	"bytes"
	"testing"

	"github.com/godeps/gofig/codec"
	"github.com/godeps/gofig/design"
	"github.com/godeps/gofig/design/scene"
	"github.com/godeps/gofig/preview"
	"github.com/godeps/gofig/render/raster"
)

func paintScene(t testing.TB) (*design.Document, string, preview.Viewport) {
	t.Helper()
	d, err := design.New("Page")
	if err != nil {
		t.Fatal(err)
	}
	p := d.Pages()[0].ID
	add := func(n design.Node) string {
		t.Helper()
		id, e := d.Add(n)
		if e != nil {
			t.Fatal(e)
		}
		return id
	}
	gradient := func(kind string) design.Paint {
		return design.Paint{Kind: kind, Gradient: &design.PaintGradient{Transform: [6]float32{1, .2, -.1, 0, 1, 0}, Stops: []design.PaintStop{
			{Position: 0, Color: design.Color{R: 1, A: 1}}, {Position: .4, Color: design.Color{G: 1, A: .8}}, {Position: 1, Color: design.Color{B: 1, A: .3}},
		}}}
	}
	for i, align := range []string{"CENTER", "INSIDE", "OUTSIDE"} {
		n := design.Node{Parent: p, Type: "RECTANGLE", X: float32(10 + i*85), Y: 10, Width: 70, Height: 60}
		if err = n.SetAppearance(design.Appearance{Radius: 7}); err != nil {
			t.Fatal(err)
		}
		if err = n.SetPaintStyle(design.PaintStyle{Fills: []design.Paint{gradient("LINEAR"), {Kind: "SOLID", Color: &design.Color{R: 1, A: .12}}}, Stroke: &design.PaintStroke{Color: design.Color{A: .8}, Width: 4, Align: align}}); err != nil {
			t.Fatal(err)
		}
		add(n)
	}
	n := design.Node{Parent: p, Type: "ELLIPSE", X: 10, Y: 85, Width: 100, Height: 80}
	if err = n.SetPaintStyle(design.PaintStyle{Fills: []design.Paint{gradient("RADIAL")}}); err != nil {
		t.Fatal(err)
	}
	add(n)
	n = design.Node{Parent: p, Type: "VECTOR", X: 140, Y: 85, Width: 100, Height: 80}
	v := design.Vector{Width: 100, Height: 80, Winding: "NONZERO", Vertices: []design.VectorPoint{{X: 0, Y: 0}, {X: 100, Y: 10}, {X: 50, Y: 80}},
		Edges: []design.VectorEdge{{Start: 0, End: 1, TangentStart: design.VectorPoint{X: 30, Y: -8}, TangentEnd: design.VectorPoint{X: -20, Y: -5}}, {Start: 1, End: 2}, {Start: 2, End: 0}}, Loops: [][]uint32{{0, 1, 2}}}
	if err = n.SetVector(v); err != nil {
		t.Fatal(err)
	}
	if err = n.SetPaintStyle(design.PaintStyle{Fills: []design.Paint{gradient("LINEAR")}}); err != nil {
		t.Fatal(err)
	}
	add(n)
	return d, p, preview.Viewport{Bounds: codec.Bounds{Width: 270, Height: 180}, Width: 270, Height: 180}
}
func TestNativePaintRasterFIGParity(t *testing.T) {
	d, id, v := paintScene(t)
	s, err := scene.Project(t.Context(), d, id, v)
	if err != nil {
		t.Fatal(err)
	}
	f, err := reference(t.Context(), d, id, v, nil)
	if err != nil {
		t.Fatal(err)
	}
	r := &raster.Renderer{}
	a, err := r.PNG(t.Context(), s.Frame)
	if err != nil {
		t.Fatal("direct", err)
	}
	b, err := r.PNG(t.Context(), f)
	if err != nil {
		t.Fatal("FIG", err)
	}
	if !bytes.Equal(a, b) {
		t.Fatal("direct and FIG paints differ", len(a), len(b), len(s.Frame.Draws), len(f.Draws))
	}
}
