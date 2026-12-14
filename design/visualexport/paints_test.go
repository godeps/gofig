package visualexport

import (
	"bytes"
	"encoding/xml"
	"io"
	"strings"
	"testing"

	"github.com/godeps/gofig/codec"
	"github.com/godeps/gofig/design"
	"github.com/godeps/gofig/preview"
)

func TestAdvancedPaintVectorExports(t *testing.T) {
	d, err := design.New("Paints")
	if err != nil {
		t.Fatal(err)
	}
	page := d.Pages()[0].ID
	n := design.Node{Type: "RECTANGLE", Parent: page, X: 10, Y: 10, Width: 100, Height: 40}
	if err = n.SetPaintStyle(design.PaintStyle{Fills: []design.Paint{{Kind: "LINEAR", Gradient: &design.PaintGradient{Transform: [6]float32{1, 0, 0, 0, 1, 0}, Stops: []design.PaintStop{{Position: 0, Color: design.Color{R: 1, A: 1}}, {Position: 1, Color: design.Color{B: 1, A: 0}}}}}}, Stroke: &design.PaintStroke{Color: design.Color{A: 1}, Width: 2, Align: "OUTSIDE"}}); err != nil {
		t.Fatal(err)
	}
	if _, err = d.Add(n); err != nil {
		t.Fatal(err)
	}
	// A solid even-odd vector with a hole, independent from native
	// raster's nonzero-only portable path support.
	n = design.Node{Type: "VECTOR", Parent: page, X: 10, Y: 60, Width: 100, Height: 40, Fill: &design.Color{G: 1, A: 1}}
	v := design.Vector{Width: 100, Height: 40, Winding: "EVENODD",
		Vertices: []design.VectorPoint{{X: 0, Y: 0}, {X: 100, Y: 0}, {X: 100, Y: 40}, {X: 0, Y: 40}, {X: 30, Y: 10}, {X: 70, Y: 10}, {X: 70, Y: 30}, {X: 30, Y: 30}},
		Edges:    []design.VectorEdge{{Start: 0, End: 1}, {Start: 1, End: 2}, {Start: 2, End: 3}, {Start: 3, End: 0}, {Start: 4, End: 5}, {Start: 5, End: 6}, {Start: 6, End: 7}, {Start: 7, End: 4}}, Loops: [][]uint32{{0, 1, 2, 3}, {4, 5, 6, 7}}}
	if err = n.SetVector(v); err != nil {
		t.Fatal(err)
	}
	if _, err = d.Add(n); err != nil {
		t.Fatal(err)
	}
	o := Options{Selection: page, Viewport: preview.Viewport{Bounds: codec.Bounds{Width: 125, Height: 110}, Width: 125, Height: 110}}
	for _, format := range []Format{SVG, HTML, PDF} {
		var b, c bytes.Buffer
		if err = Write(t.Context(), &b, d, format, o); err != nil {
			t.Fatal(format, err)
		}
		if err = Write(t.Context(), &c, d, format, o); err != nil || !bytes.Equal(b.Bytes(), c.Bytes()) {
			t.Fatal("nondeterministic", format, err)
		}
		if format == PDF {
			if !strings.Contains(b.String(), "/ShadingType 2") || !strings.Contains(b.String(), "/S /Luminosity") || !strings.Contains(b.String(), "f*") {
				t.Fatal("missing vector PDF semantics")
			}
			im := ghostscript(t, b.Bytes())
			pixel := func(x, y int) (uint32, uint32, uint32) {
				r, g, b, _ := im.At(x, y).RGBA()
				return r >> 8, g >> 8, b >> 8
			}
			r, g, z := pixel(15, 30)
			if r < 230 || g > 25 || z > 50 {
				t.Fatal("gradient left", r, g, z)
			}
			r, g, z = pixel(105, 30)
			if r < 230 || g < 230 || z < 240 {
				t.Fatal("gradient alpha right", r, g, z)
			}
			r, g, z = pixel(9, 30)
			if r > 25 || g > 25 || z > 25 {
				t.Fatal("outside stroke", r, g, z)
			}
			r, g, z = pixel(25, 80)
			if r > 25 || g < 230 || z > 25 {
				t.Fatal("vector fill", r, g, z)
			}
			r, g, z = pixel(60, 80)
			if r < 230 || g < 230 || z < 230 {
				t.Fatal("even odd hole", r, g, z)
			}
		} else {
			s := b.String()
			if !strings.Contains(s, "<linearGradient") || !strings.Contains(s, "fill-rule=\"evenodd\"") || !strings.Contains(s, "stop-opacity=\"0\"") {
				t.Fatal("missing advanced SVG semantics", format)
			}
			if format == SVG {
				ids := map[string]bool{}
				dec := xml.NewDecoder(bytes.NewReader(b.Bytes()))
				for {
					tok, e := dec.Token()
					if e == io.EOF {
						break
					}
					if e != nil {
						t.Fatal(e)
					}
					if el, ok := tok.(xml.StartElement); ok {
						for _, a := range el.Attr {
							if a.Name.Local == "id" {
								if ids[a.Value] {
									t.Fatal("duplicate SVG id", a.Value)
								}
								ids[a.Value] = true
							}
						}
					}
				}
			}
		}
	}
}
