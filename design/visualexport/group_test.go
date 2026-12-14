package visualexport

import (
	"bytes"
	"encoding/xml"
	"image"
	imgcolor "image/color"
	"image/png"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/godeps/gofig/codec"
	"github.com/godeps/gofig/design"
	"github.com/godeps/gofig/preview"
	"github.com/godeps/gofig/render/textshape"
)

func groupedFixture(t *testing.T) (*design.Document, Options) {
	t.Helper()
	d, err := design.New("Page")
	if err != nil {
		t.Fatal(err)
	}
	add := func(n design.Node) string {
		t.Helper()
		id, e := d.Add(n)
		if e != nil {
			t.Fatal(e)
		}
		return id
	}
	p := d.Pages()[0].ID
	alpha := float32(.5)
	n := design.Node{Parent: p, Type: "FRAME", X: 10, Y: 10, Width: 80, Height: 60}
	if err = n.SetAppearance(design.Appearance{Opacity: &alpha, ClipContent: true}); err != nil {
		t.Fatal(err)
	}
	parent := add(n)
	// Red overlap must receive the group alpha just once. The last
	// rectangle extends past the parent clip, which must remain white.
	add(design.Node{Parent: parent, Type: "RECTANGLE", X: 0, Y: 0, Width: 50, Height: 45, Fill: &design.Color{R: 1, A: 1}})
	add(design.Node{Parent: parent, Type: "RECTANGLE", X: 25, Y: 0, Width: 80, Height: 45, Fill: &design.Color{R: 1, A: 1}})
	n = design.Node{Parent: parent, Type: "FRAME", X: 5, Y: 45, Width: 50, Height: 10}
	if err = n.SetAppearance(design.Appearance{Opacity: &alpha, ClipContent: true}); err != nil {
		t.Fatal(err)
	}
	nested := add(n)
	add(design.Node{Parent: nested, Type: "RECTANGLE", Width: 60, Height: 20, Fill: &design.Color{B: 1, A: 1}})
	return d, Options{Selection: p, Viewport: preview.Viewport{Bounds: codec.Bounds{Width: 120, Height: 100}, Width: 120, Height: 100}}
}

func ghostscript(t *testing.T, raw []byte) image.Image {
	t.Helper()
	gs, err := exec.LookPath("gs")
	if err != nil {
		t.Skip("Ghostscript not installed")
	}
	dir := t.TempDir()
	src, out := filepath.Join(dir, "a.pdf"), filepath.Join(dir, "a.png")
	if err = os.WriteFile(src, raw, 0600); err != nil {
		t.Fatal(err)
	}
	if log, err := exec.CommandContext(t.Context(), gs, "-q", "-dSAFER", "-dBATCH", "-dNOPAUSE", "-sDEVICE=png16m", "-r72", "-dGraphicsAlphaBits=4", "-dTextAlphaBits=4", "-sOutputFile="+out, src).CombinedOutput(); err != nil {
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
	return im
}
func TestGroupedPDFGhostscript(t *testing.T) {
	d, o := groupedFixture(t)
	var pdf bytes.Buffer
	if err := Write(t.Context(), &pdf, d, PDF, o); err != nil {
		t.Fatal(err)
	}
	im := ghostscript(t, pdf.Bytes())
	pixel := func(x, y int) imgcolor.NRGBA { return imgcolor.NRGBAModel.Convert(im.At(x, y)).(imgcolor.NRGBA) }
	red := pixel(15, 15)
	if red.R < 250 || red.G < 120 || red.G > 140 || red.B < 120 || red.B > 140 {
		t.Fatal("group alpha", red)
	}
	if overlap := pixel(40, 15); overlap != red {
		t.Fatal("alpha applied per child", overlap, red)
	}
	if outside := pixel(100, 15); outside.R < 250 || outside.G < 250 || outside.B < 250 {
		t.Fatal("clip failed", outside)
	}
	blue := pixel(20, 57)
	if blue.B < 250 || blue.R < 182 || blue.R > 200 || blue.G < 182 || blue.G > 200 {
		t.Fatal("nested alpha", blue)
	}
	if outside := pixel(20, 68); outside.R < 250 || outside.G < 250 || outside.B < 250 {
		t.Fatal("nested clip failed", outside)
	}
}

func TestShapedVectorExports(t *testing.T) {
	d, err := design.New("Page")
	if err != nil {
		t.Fatal(err)
	}
	text := "Hello العربية"
	n := design.Node{Parent: d.Pages()[0].ID, Type: "TEXT", Text: text, Font: "Inter", FontStyle: "Regular", FontSize: 24, Width: 320, Height: 100}
	ty := design.Typography{Horizontal: "CENTER", Runs: []design.StyledTextRun{
		{End: len("Hello "), Font: "Inter", Size: 24, Weight: 400, Fill: design.Color{R: 1, A: 1}},
		{End: len(text), Font: "Noto Naskh Arabic", Size: 30, Weight: 400, Fill: design.Color{B: 1, A: 1}},
	}}
	if err = n.SetTypography(ty); err != nil {
		t.Fatal(err)
	}
	id, err := d.Add(n)
	if err != nil {
		t.Fatal(err)
	}
	a, _ := filepath.Abs("../../testdata/fonts/InterVariable.ttf")
	b, _ := filepath.Abs("../../testdata/fonts/NotoNaskhArabic-Regular.ttf")
	catalog, err := textshape.Open(a, b)
	if err != nil {
		t.Fatal(err)
	}
	o := Options{Selection: id, Viewport: preview.Viewport{Bounds: codec.Bounds{Width: 320, Height: 100}, Width: 320, Height: 100}, Shaping: catalog}
	for _, format := range []Format{SVG, HTML, PDF} {
		var out bytes.Buffer
		if err = Write(t.Context(), &out, d, format, o); err != nil {
			t.Fatal(format, err)
		}
		if format == PDF {
			im := ghostscript(t, out.Bytes())
			red, blue := 0, 0
			for y := 0; y < 100; y++ {
				for x := 0; x < 320; x++ {
					r, _, b, _ := im.At(x, y).RGBA()
					if r > b {
						red++
					}
					if b > r {
						blue++
					}
				}
			}
			if red < 30 || blue < 30 {
				t.Fatal("missing rich vector text colors", red, blue)
			}
		} else {
			s := out.String()
			if !strings.Contains(s, "<path ") || !strings.Contains(s, "#ff0000") || !strings.Contains(s, "#0000ff") || !strings.Contains(s, text) || strings.Contains(s, "data:image/") {
				t.Fatal("missing shaped outlines", format, s)
			}
			if format == SVG {
				dec := xml.NewDecoder(bytes.NewReader(out.Bytes()))
				for {
					_, err := dec.Token()
					if err == io.EOF {
						break
					}
					if err != nil {
						t.Fatal(err)
					}
				}
			}
		}
	}
	o.Shaping = nil
	var failed bytes.Buffer
	if err = Write(t.Context(), &failed, d, PDF, o); err == nil || failed.Len() != 0 {
		t.Fatal("advanced typography accepted without shaping", err)
	}
}
