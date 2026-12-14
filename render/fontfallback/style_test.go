package fontfallback

import (
	"bytes"
	"image"
	"image/color"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/gofont/goitalic"
	"golang.org/x/image/font/gofont/goregular"
	"golang.org/x/image/math/fixed"
)

func TestRealStaticStyleSelection(t *testing.T) {
	dir := t.TempDir()
	paths := []string{filepath.Join(dir, "regular.ttf"), filepath.Join(dir, "bold.ttf"), filepath.Join(dir, "italic.ttf")}
	for i, b := range [][]byte{goregular.TTF, gobold.TTF, goitalic.TTF} {
		if err := os.WriteFile(paths[i], b, 0600); err != nil {
			t.Fatal(err)
		}
	}
	c, err := Open(paths...)
	if err != nil {
		t.Fatal(err)
	}
	if !c.HasStyle("Go", Style{Weight: 700}) || !c.HasStyle("Go", Style{Weight: 400, Italic: true}) {
		t.Fatal("real style discovery failed", c.Faces())
	}
	if got := c.chooseStyled([]rune("A"), "Go", Style{Weight: 700}); got != 1 {
		t.Fatal("bold face not selected", got)
	}
	if got := c.chooseStyled([]rune("A"), "Go", Style{Weight: 400, Italic: true}); got != 2 {
		t.Fatal("italic face not selected", got)
	}
	var images [][]byte
	for i, style := range []Style{{Weight: 400}, {Weight: 700}, {Weight: 400, Italic: true}} {
		im := image.NewRGBA(image.Rect(0, 0, 220, 60))
		width, err := c.MeasureStyledLine("Editable", 28, "Go", style)
		if err != nil || width <= 0 {
			t.Fatal(width, err)
		}
		if err := c.DrawStyledLine(im, "Editable", fixed.P(5, 40), 28, color.Black, "Go", style); err != nil {
			t.Fatal(err)
		}
		single, err := Open(paths[i])
		if err != nil {
			t.Fatal(err)
		}
		w, err := single.MeasureLine("Editable", 28, "Go")
		if err != nil || w != width {
			t.Fatal("measure selected different face", w, width, err)
		}
		ref := image.NewRGBA(im.Bounds())
		if err = single.DrawLine(ref, "Editable", fixed.P(5, 40), 28, color.Black, "Go"); err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(ref.Pix, im.Pix) {
			t.Fatal("draw selected different face")
		}
		images = append(images, im.Pix)
	}
	if bytes.Equal(images[0], images[1]) || bytes.Equal(images[0], images[2]) {
		t.Fatal("styled glyphs are identical")
	}
}
