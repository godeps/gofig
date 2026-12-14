package textshape

import (
	"bytes"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"testing"

	ot "github.com/go-text/typesetting/font/opentype"
	"github.com/godeps/gofig/render"
)

func fonts(t *testing.T) *Catalog {
	t.Helper()
	a, e := filepath.Abs("../../testdata/fonts/InterVariable.ttf")
	if e != nil {
		t.Fatal(e)
	}
	b, e := filepath.Abs("../../testdata/fonts/NotoNaskhArabic-Regular.ttf")
	if e != nil {
		t.Fatal(e)
	}
	c, e := Open(a, b)
	if e != nil {
		t.Fatal(e)
	}
	return c
}
func textDraw(text string) render.Draw {
	return render.Draw{Op: render.Text, Transform: [6]float32{1, 0, 0, 0, 1, 0}, Width: 400, Height: 120, Characters: text, FontFamily: "Inter", FontSize: 32, FontWeight: 400, ARGB: 0xff000000}
}
func paint(t *testing.T, p Paragraph) *image.RGBA {
	t.Helper()
	im := image.NewRGBA(image.Rect(0, 0, 400, 120))
	if e := p.Paint(t.Context(), im, image.Point{}); e != nil {
		t.Fatal(e)
	}
	return im
}
func TestOpenTypeLigaturesVariableAxes(t *testing.T) {
	p := "/usr/share/fonts/truetype/dejavu/DejaVuSans.ttf"
	if _, err := os.Stat(p); err != nil {
		t.Skip("DejaVu Sans not installed")
	}
	c, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	d := textDraw("office")
	d.FontFamily = "DejaVu Sans"
	d.FontFeatures = []render.FontFeature{{Tag: "liga", Enabled: true}}
	a, e := c.Layout(t.Context(), d, 400, 120, 1)
	if e != nil {
		t.Fatal(e)
	}
	d.FontFeatures[0].Enabled = false
	b, e := c.Layout(t.Context(), d, 400, 120, 1)
	if e != nil {
		t.Fatal(e)
	}
	if len(a.Lines[0].Glyphs) >= len(b.Lines[0].Glyphs) {
		t.Fatal("ligature shaping did not combine glyphs", len(a.Lines[0].Glyphs), len(b.Lines[0].Glyphs))
	}
	c = fonts(t)
	d = textDraw("Variable")
	d.FontAxes = []render.FontAxis{{Tag: uint32(ot.MustNewTag("wght")), Value: 200}}
	light, e := c.Layout(t.Context(), d, 400, 120, 1)
	if e != nil {
		t.Fatal(e)
	}
	d.FontAxes[0].Value = 800
	bold, e := c.Layout(t.Context(), d, 400, 120, 1)
	if e != nil {
		t.Fatal(e)
	}
	if bytes.Equal(paint(t, light).Pix, paint(t, bold).Pix) {
		t.Fatal("variable weight did not change pixels")
	}
	d.FontAxes[0].Value = 10000
	if _, e = c.Layout(t.Context(), d, 400, 120, 1); e == nil {
		t.Fatal("invalid axis not rejected")
	}
}
func TestMixedBidiRichTextAndWrap(t *testing.T) {
	c := fonts(t)
	d := textDraw("Hello العربية 123")
	d.TextRuns = []render.TextRun{{End: len("Hello "), FontFamily: "Inter", FontSize: 24, FontWeight: 400, ARGB: 0xffff0000}, {End: len(d.Characters), FontFamily: "Noto Naskh Arabic", FontSize: 30, FontWeight: 400, ARGB: 0xff0000ff}}
	a, e := c.Layout(t.Context(), d, 400, 120, 1)
	if e != nil {
		t.Fatal(e)
	}
	if len(a.Lines) != 1 || len(a.Lines[0].Glyphs) < 6 {
		t.Fatal("missing shaped glyphs", a)
	}
	red, blue := 0, 0
	im := paint(t, a)
	for y := 0; y < 120; y++ {
		for x := 0; x < 400; x++ {
			p := im.RGBAAt(x, y)
			if p.A != 0 && p.R > p.B {
				red++
			}
			if p.A != 0 && p.B > p.R {
				blue++
			}
		}
	}
	if red < 20 || blue < 20 {
		t.Fatal("rich text colors missing", red, blue)
	}
	glyphs := a.Lines[0].Glyphs
	foundRTL := false
	for i := 1; i < len(glyphs); i++ {
		if glyphs[i].Cluster < glyphs[i-1].Cluster {
			foundRTL = true
		}
	}
	if !foundRTL {
		t.Fatal("no visual RTL ordering")
	}
	d = textDraw("Hello world, hello world, hello world.")
	b, e := c.Layout(t.Context(), d, 150, 300, 1)
	if e != nil || len(b.Lines) < 2 {
		t.Fatal("wrapping", len(b.Lines), e)
	}
	d.Characters = "a\u0301b"
	d.TextRuns = []render.TextRun{{End: 1, FontFamily: "Inter", FontSize: 24, FontWeight: 400}, {End: len(d.Characters), FontFamily: "Inter", FontSize: 24, FontWeight: 400}}
	if _, e = c.Layout(t.Context(), d, 400, 120, 1); e == nil {
		t.Fatal("grapheme split was accepted")
	}
}

func TestConcurrentShapingAndStableClip(t *testing.T) {
	c := fonts(t)
	d := textDraw("office العربية")
	want, err := c.Layout(t.Context(), d, 400, 120, 1)
	if err != nil {
		t.Fatal(err)
	}
	full := paint(t, want)
	for i := 0; i < 4; i++ {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			t.Parallel()
			got, e := c.Layout(t.Context(), d, 400, 120, 1)
			if e != nil {
				t.Fatal(e)
			}
			im := image.NewRGBA(image.Rect(0, 0, 400, 120))
			for x := 0; x < 400; x += 64 {
				r := image.Rect(x, 0, min(x+64, 400), 120)
				if e = got.Paint(t.Context(), im.SubImage(r).(*image.RGBA), image.Point{}); e != nil {
					t.Fatal(e)
				}
			}
			if !bytes.Equal(full.Pix, im.Pix) {
				t.Fatal("clip changed coverage")
			}
		})
	}
}
