//go:build gofig_native && cgo

package scene_test

import (
	"bytes"
	"path/filepath"
	"testing"

	"github.com/godeps/gofig/codec"
	"github.com/godeps/gofig/design"
	"github.com/godeps/gofig/design/scene"
	"github.com/godeps/gofig/preview"
	"github.com/godeps/gofig/render"
)

func TestLiteralComponentSkiaFIGParity(t *testing.T) {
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
	n := design.Node{Parent: page, Type: "FRAME", Width: 120, Height: 60, Fill: &design.Color{R: .1, G: .2, B: .3, A: 1}}
	if err = n.SetComponent(design.Component{Definition: true}); err != nil {
		t.Fatal(err)
	}
	def := add(n)
	txt := add(design.Node{Parent: def, Type: "TEXT", X: 8, Y: 8, Width: 100, Height: 30, Text: "Original", Font: "Inter", FontStyle: "Regular", FontSize: 18, Fill: &design.Color{R: 1, G: 1, B: 1, A: 1}})
	newText := "Edited"
	n = design.Node{Parent: page, Type: "FRAME", X: 140}
	if err = n.SetComponent(design.Component{Source: def, Overrides: map[string]design.ComponentOverride{txt: {Text: &newText}}}); err != nil {
		t.Fatal(err)
	}
	add(n)
	font, e := filepath.Abs("../../testdata/fonts/InterVariable.ttf")
	if e != nil {
		t.Fatal(e)
	}
	r, e := render.NewRenderer([]string{font})
	if e != nil {
		t.Fatal(e)
	}
	defer r.Close()
	v := preview.Viewport{Bounds: codec.Bounds{Width: 270, Height: 70}, Width: 270, Height: 70}
	direct, e := scene.Project(ctx, d, page, v)
	if e != nil {
		t.Fatal(e)
	}
	f, e := reference(ctx, d, page, v, r)
	if e != nil {
		t.Fatal(e)
	}
	a, e := r.PNG(ctx, direct.Frame)
	if e != nil {
		t.Fatal(e)
	}
	b, e := r.PNG(ctx, f)
	if e != nil {
		t.Fatal(e)
	}
	if !bytes.Equal(a, b) {
		t.Fatal("native and FIG instance text pixels differ", len(a), len(b))
	}
}
