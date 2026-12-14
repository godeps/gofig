package visualexport

import (
	"bytes"
	"encoding/xml"
	"github.com/godeps/gofig/codec"
	"github.com/godeps/gofig/design"
	"github.com/godeps/gofig/preview"
	"github.com/godeps/gofig/render/fontfallback"
	"image"
	"image/png"
	"io"
	"path/filepath"
	"strings"
	"testing"
)

func TestSVGAndHTML(t *testing.T) {
	ctx := t.Context()
	d, e := design.New("page")
	if e != nil {
		t.Fatal(e)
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
	frame := add(design.Node{Parent: page, Type: "FRAME", Width: 240, Height: 180, Fill: &design.Color{A: 1}})
	textID := add(design.Node{Parent: frame, Type: "TEXT", Name: "<script>alert(1)</script>", Width: 220, Height: 40, Text: "Hello <world> & SVG", Font: "Inter", FontStyle: "Regular", FontSize: 16, Fill: &design.Color{R: 1, G: 1, B: 1, A: 1}})
	add(design.Node{Parent: frame, Type: "ELLIPSE", X: 4, Y: 45, Width: 50, Height: 30, Fill: &design.Color{R: 1, A: .5}})
	var img bytes.Buffer
	if e := png.Encode(&img, image.NewRGBA(image.Rect(0, 0, 4, 8))); e != nil {
		t.Fatal(e)
	}
	asset, e := d.AddAsset(img.Bytes())
	if e != nil {
		t.Fatal(e)
	}
	add(design.Node{Parent: frame, Type: "RECTANGLE", X: 60, Y: 45, Width: 40, Height: 40, Image: asset})
	font, e := filepath.Abs("../../testdata/fonts/InterVariable.ttf")
	if e != nil {
		t.Fatal(e)
	}
	catalog, e := fontfallback.Open(font)
	if e != nil {
		t.Fatal(e)
	}
	options := Options{Selection: frame, Viewport: preview.Viewport{Bounds: codec.Bounds{Width: 240, Height: 180}, Width: 240, Height: 180}, Fonts: catalog}
	before, e := d.Revision(ctx)
	if e != nil {
		t.Fatal(e)
	}
	for _, format := range []Format{SVG, HTML} {
		var b bytes.Buffer
		if e := Write(ctx, &b, d, format, options); e != nil {
			t.Fatal(e)
		}
		out := b.String()
		if strings.Contains(out, "<script>") || !strings.Contains(out, "Hello &lt;world&gt; &amp; SVG") || !strings.Contains(out, textID) || !strings.Contains(out, "data:image/png;base64,") {
			t.Fatal("unsafe or incomplete export", out)
		}
		if format == SVG {
			decoder := xml.NewDecoder(strings.NewReader(out))
			for {
				_, e := decoder.Token()
				if e == io.EOF {
					break
				}
				if e != nil {
					t.Fatal("SVG XML", e)
				}
			}
			if !strings.Contains(out, "<ellipse") || !strings.Contains(out, "<text") || !strings.Contains(out, "xMidYMid slice") {
				t.Fatal("SVG not vector/text")
			}
		} else if !strings.Contains(out, "object-fit:cover") || !strings.Contains(out, "Content-Security-Policy") {
			t.Fatal("HTML safety/layout")
		}
	}
	after, e := d.Revision(ctx)
	if e != nil || before != after {
		t.Fatal("export mutated source", e)
	}
	options.Fonts = nil
	var b bytes.Buffer
	if e := Write(ctx, &b, d, SVG, options); e == nil || b.Len() != 0 {
		t.Fatal("unsupported text should publish nothing", e)
	}
}

func TestGroupedAppearanceFailsBeforePublication(t *testing.T) {
	d, err := design.New("Page")
	if err != nil {
		t.Fatal(err)
	}
	n := design.Node{Parent: d.Pages()[0].ID, Type: "FRAME", Width: 60, Height: 60, Fill: &design.Color{R: 1, A: 1}}
	alpha := float32(.5)
	if err = n.SetAppearance(design.Appearance{Opacity: &alpha}); err != nil {
		t.Fatal(err)
	}
	id, err := d.Add(n)
	if err != nil {
		t.Fatal(err)
	}
	o := Options{Selection: id, Viewport: preview.Viewport{Bounds: codec.Bounds{Width: 100, Height: 100}, Width: 100, Height: 100}}
	for _, format := range []Format{SVG, HTML, PDF} {
		var b bytes.Buffer
		if err = Write(t.Context(), &b, d, format, o); err == nil || b.Len() != 0 {
			t.Fatal("unsupported group exported", format, err)
		}
	}
}
