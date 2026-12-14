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

func TestLiteralComponentRasterFIGParity(t *testing.T) {
	ctx := t.Context()
	d, err := design.New("Page")
	if err != nil {
		t.Fatal(err)
	}
	page := d.Pages()[0].ID
	add := func(n design.Node) string {
		t.Helper()
		id, e := d.Add(n)
		if e != nil {
			t.Fatal(e)
		}
		return id
	}
	n := design.Node{Parent: page, Type: "FRAME", Name: "Card", Width: 100, Height: 80, Fill: &design.Color{R: .1, G: .2, B: .3, A: 1}}
	if err = n.SetComponent(design.Component{Definition: true}); err != nil {
		t.Fatal(err)
	}
	def := add(n)
	badge := add(design.Node{Parent: def, Type: "RECTANGLE", X: 8, Y: 10, Width: 24, Height: 16, Fill: &design.Color{R: 1, A: 1}})
	hiddenShape := add(design.Node{Parent: def, Type: "RECTANGLE", X: 40, Y: 10, Width: 20, Height: 16, Fill: &design.Color{G: 1, A: 1}})
	blue := design.Color{B: 1, A: 1}
	hidden := true
	n = design.Node{Parent: page, Type: "FRAME", X: 115}
	if err = n.SetComponent(design.Component{Source: def, Overrides: map[string]design.ComponentOverride{badge: {Fill: &blue}, hiddenShape: {Hidden: &hidden}}}); err != nil {
		t.Fatal(err)
	}
	add(n)
	n = design.Node{Parent: page, Type: "FRAME", X: 230}
	if err = n.SetComponent(design.Component{Source: def}); err != nil {
		t.Fatal(err)
	}
	add(n)
	v := preview.Viewport{Bounds: codec.Bounds{Width: 340, Height: 90}, Width: 340, Height: 90}
	direct, err := scene.Project(ctx, d, page, v)
	if err != nil {
		t.Fatal(err)
	}
	f, err := reference(ctx, d, page, v, nil)
	if err != nil {
		t.Fatal(err)
	}
	r := &raster.Renderer{}
	a, err := r.PNG(ctx, direct.Frame)
	if err != nil {
		t.Fatal(err)
	}
	b, err := r.PNG(ctx, f)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(a, b) {
		t.Fatal("native and real FIG component pixels differ", len(direct.Frame.Draws), len(f.Draws), len(a), len(b))
	}
}
