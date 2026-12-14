package figadapter

import (
	"strings"
	"testing"

	"github.com/godeps/gofig/design"
)

func TestNativePaintAndVectorRoundTrip(t *testing.T) {
	ctx := t.Context()
	d, err := design.New("Page")
	if err != nil {
		t.Fatal(err)
	}
	page := d.Pages()[0].ID
	n := design.Node{Parent: page, Type: "RECTANGLE", Width: 120, Height: 80}
	opacity := float32(.7)
	style := design.PaintStyle{Fills: []design.Paint{
		{Kind: "LINEAR", Gradient: &design.PaintGradient{Transform: [6]float32{1, .2, 0, 0, 1, 0}, Stops: []design.PaintStop{{Position: 0, Color: design.Color{R: 1, A: 1}}, {Position: 1, Color: design.Color{B: 1, A: 1}}}}},
		{Kind: "SOLID", Color: &design.Color{G: 1, A: .2}, Opacity: &opacity},
		{Kind: "SOLID", Color: &design.Color{R: 1, G: 1, A: 1}, Hidden: true},
	}, Stroke: &design.PaintStroke{Color: design.Color{A: 1}, Width: 4, Align: "CENTER"}}
	if err = n.SetAppearance(design.Appearance{Radius: 8}); err != nil {
		t.Fatal(err)
	}
	if err = n.SetPaintStyle(style); err != nil {
		t.Fatal(err)
	}
	rect, err := d.Add(n)
	if err != nil {
		t.Fatal(err)
	}
	vector := design.Vector{Width: 100, Height: 80, Winding: "NONZERO", Vertices: []design.VectorPoint{{X: 0, Y: 40}, {X: 50, Y: 0}, {X: 100, Y: 40}, {X: 50, Y: 80}},
		Edges: []design.VectorEdge{{Start: 0, End: 1, TangentStart: design.VectorPoint{X: 0, Y: -20}, TangentEnd: design.VectorPoint{X: -28, Y: 0}}, {Start: 1, End: 2, TangentStart: design.VectorPoint{X: 28, Y: 0}, TangentEnd: design.VectorPoint{X: 0, Y: -20}}, {Start: 2, End: 3, TangentStart: design.VectorPoint{X: 0, Y: 20}, TangentEnd: design.VectorPoint{X: 28, Y: 0}}, {Start: 3, End: 0, TangentStart: design.VectorPoint{X: -28, Y: 0}, TangentEnd: design.VectorPoint{X: 0, Y: 20}}},
		Loops: [][]uint32{{0, 1, 2, 3}}}
	n = design.Node{Parent: page, Type: "VECTOR", X: 150, Width: 100, Height: 80, Fill: &design.Color{R: 1, A: 1}}
	if err = n.SetVector(vector); err != nil {
		t.Fatal(err)
	}
	vec, err := d.Add(n)
	if err != nil {
		t.Fatal(err)
	}
	f, r, err := Project(ctx, d, false)
	if err != nil || r.LossCount != 0 {
		t.Fatal(r, err)
	}
	f = reopenFIG(t, f)
	imported, ir, err := Import(ctx, f, strings.Repeat("5a", 32), false)
	if err != nil || ir.LossCount != 0 {
		t.Fatal("strict paint/vector round trip", err, ir)
	}
	for _, id := range []string{rect, vec} {
		before, _ := d.Node(id)
		mapped, _ := r.ResolveNativeID(id)
		after, ok := imported.Node(ir.IDMapping[mapped])
		if !ok {
			t.Fatal("missing layer")
		}
		for _, key := range []string{design.PaintExtension, design.VectorExtension} {
			if string(before.Extensions[key]) != string(after.Extensions[key]) {
				t.Fatal("extension changed", key, string(before.Extensions[key]), string(after.Extensions[key]))
			}
		}
	}
	if _, rr, e := Project(ctx, imported, false); e != nil || rr.LossCount != 0 {
		t.Fatal("re-export failed", rr, e)
	}
}
