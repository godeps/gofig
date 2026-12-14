package visualexport

import (
	"bytes"
	"image"
	imgcolor "image/color"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/godeps/gofig/codec"
	"github.com/godeps/gofig/design"
	"github.com/godeps/gofig/preview"
	"github.com/godeps/gofig/render/fontfallback"
)

func pdfFixture(t *testing.T) (*design.Document, Options) {
	t.Helper()
	d, err := design.New("Page")
	if err != nil {
		t.Fatal(err)
	}
	page := d.Pages()[0].ID
	add := func(n design.Node) {
		t.Helper()
		if _, err := d.Add(n); err != nil {
			t.Fatal(err)
		}
	}
	add(design.Node{Parent: page, Type: "RECTANGLE", Width: 100, Height: 20, Fill: &design.Color{R: 1, A: 1}})
	add(design.Node{Parent: page, Type: "ELLIPSE", X: 20, Y: 30, Width: 40, Height: 30, Fill: &design.Color{G: 1, A: .5}})
	im := image.NewNRGBA(image.Rect(0, 0, 8, 8))
	for y := 0; y < 8; y++ {
		for x := 0; x < 8; x++ {
			c := imgcolor.NRGBA{R: 255, A: 255}
			if y >= 4 {
				c = imgcolor.NRGBA{B: 255, A: 255}
			}
			if x < 2 {
				c.A = 128
			}
			im.SetNRGBA(x, y, c)
		}
	}
	var raw bytes.Buffer
	if err := png.Encode(&raw, im); err != nil {
		t.Fatal(err)
	}
	asset, err := d.AddAsset(raw.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	add(design.Node{Parent: page, Type: "RECTANGLE", X: 70, Y: 30, Width: 40, Height: 40, Image: asset})
	add(design.Node{Parent: page, Type: "TEXT", X: 8, Y: 80, Width: 110, Height: 35, Text: "Vector text", Font: "Inter", FontStyle: "Regular", FontSize: 14})
	path, err := filepath.Abs("../../testdata/fonts/InterVariable.ttf")
	if err != nil {
		t.Fatal(err)
	}
	catalog, err := fontfallback.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	return d, Options{Selection: page, Viewport: preview.Viewport{Bounds: codec.Bounds{Width: 120, Height: 120}, Width: 120, Height: 120}, Fonts: catalog}
}

func TestVectorPDF(t *testing.T) {
	d, o := pdfFixture(t)
	var first, second bytes.Buffer
	if err := Write(t.Context(), &first, d, PDF, o); err != nil {
		t.Fatal(err)
	}
	if err := Write(t.Context(), &second, d, PDF, o); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(first.Bytes(), second.Bytes()) {
		t.Fatal("PDF not deterministic")
	}
	raw := first.String()
	for _, value := range []string{"%PDF-1.4", "/MediaBox [0 0 120 120]", "/Subtype /Image", "/SMask", "/ExtGState", "xref", "startxref", " c\n"} {
		if !strings.Contains(raw, value) {
			t.Fatal("missing PDF element", value)
		}
	}
	if strings.Contains(raw, "/FontFile") || strings.Contains(raw, "/JavaScript") {
		t.Fatal("unexpected embedded font/action")
	}
	// Explicitly distinguish text outlines from embedded/searchable text.
	o.Fonts = nil
	var failed bytes.Buffer
	if err := Write(t.Context(), &failed, d, PDF, o); err == nil || failed.Len() != 0 {
		t.Fatal("missing fonts should not emit output", err)
	}
}

func TestVectorPDFGhostscript(t *testing.T) {
	gs, err := exec.LookPath("gs")
	if err != nil {
		t.Skip("Ghostscript is not installed")
	}
	d, o := pdfFixture(t)
	var pdf bytes.Buffer
	if err := Write(t.Context(), &pdf, d, PDF, o); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	in := filepath.Join(dir, "a.pdf")
	out := filepath.Join(dir, "a.png")
	if err := os.WriteFile(in, pdf.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), gs, "-q", "-dSAFER", "-dBATCH", "-dNOPAUSE", "-sDEVICE=png16m", "-r72", "-dGraphicsAlphaBits=4", "-dTextAlphaBits=4", "-sOutputFile="+out, in)
	if log, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("PDF render: %v %s", err, log)
	}
	f, err := os.Open(out)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	im, err := png.Decode(f)
	if err != nil {
		t.Fatal(err)
	}
	if im.Bounds().Dx() != 120 || im.Bounds().Dy() != 120 {
		t.Fatal("page dimensions", im.Bounds())
	}
	pixel := func(x, y int) imgcolor.NRGBA { return imgcolor.NRGBAModel.Convert(im.At(x, y)).(imgcolor.NRGBA) }
	if c := pixel(10, 10); c.R < 250 || c.G > 5 || c.B > 5 {
		t.Fatal("red rectangle", c)
	}
	if c := pixel(40, 45); c.G < 250 || c.R < 120 || c.R > 140 || c.B < 120 || c.B > 140 {
		t.Fatal("ellipse alpha", c)
	}
	if c := pixel(95, 35); c.R < 250 || c.B > 5 {
		t.Fatal("image top/orientation", c)
	}
	if c := pixel(95, 65); c.B < 250 || c.R > 5 {
		t.Fatal("image bottom/orientation", c)
	}
	if c := pixel(72, 35); c.R < 250 || c.G < 120 || c.G > 140 {
		t.Fatal("image alpha", c)
	}
	dark := 0
	for y := 80; y < 115; y++ {
		for x := 8; x < 118; x++ {
			c := pixel(x, y)
			if c.R < 64 && c.G < 64 && c.B < 64 {
				dark++
			}
		}
	}
	if dark < 30 {
		t.Fatal("vector glyph outlines missing", dark)
	}
}

func TestRoundedAndCropPDFGhostscript(t *testing.T) {
	gs, err := exec.LookPath("gs")
	if err != nil {
		t.Skip("Ghostscript is not installed")
	}
	d, o := pdfFixture(t)
	page := o.Selection
	nodes := d.Children(page)
	if err = d.SetAppearance(nodes[0].ID, design.Appearance{Radius: 8}); err != nil {
		t.Fatal(err)
	}
	crop := [4]float32{.25, .5, .75, .5}
	if err = d.SetAppearance(nodes[2].ID, design.Appearance{ImageMode: "crop", Crop: &crop}); err != nil {
		t.Fatal(err)
	}
	var raw bytes.Buffer
	if err = Write(t.Context(), &raw, d, PDF, o); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	in := filepath.Join(dir, "a.pdf")
	out := filepath.Join(dir, "a.png")
	if err = os.WriteFile(in, raw.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	if log, err := exec.CommandContext(t.Context(), gs, "-q", "-dSAFER", "-dBATCH", "-dNOPAUSE", "-sDEVICE=png16m", "-r72", "-dGraphicsAlphaBits=4", "-sOutputFile="+out, in).CombinedOutput(); err != nil {
		t.Fatal(err, string(log))
	}
	f, err := os.Open(out)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	im, err := png.Decode(f)
	if err != nil {
		t.Fatal(err)
	}
	pixel := func(x, y int) imgcolor.NRGBA { return imgcolor.NRGBAModel.Convert(im.At(x, y)).(imgcolor.NRGBA) }
	if c := pixel(0, 0); c.G < 240 || c.B < 240 {
		t.Fatal("rounded corner not clipped", c)
	}
	if c := pixel(20, 10); c.R < 250 || c.G > 5 || c.B > 5 {
		t.Fatal("rounded interior", c)
	}
	for _, pt := range []image.Point{{95, 35}, {95, 65}} {
		if c := pixel(pt.X, pt.Y); c.B < 250 || c.R > 5 {
			t.Fatal("normalized crop missed lower blue half", pt, c)
		}
	}
}
