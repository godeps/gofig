//go:build gofig_native && cgo

package preview

import (
	"bytes"
	"image/png"
	"math"
	"os"
	"testing"

	"github.com/godeps/gofig/codec"
	"github.com/godeps/gofig/prepare"
	"github.com/godeps/gofig/render"
)

func TestNuxtSourceSymbolsUseBundledFallback(t *testing.T) {
	manifest := os.Getenv("GOFIG_TEST_FONT_MANIFEST")
	if manifest == "" {
		t.Skip("设置 GOFIG_TEST_FONT_MANIFEST 验证真实的 DM Sans 和内置 Inter")
	}
	files, _, err := render.LoadFontManifest(manifest, "DM Sans")
	if err != nil {
		t.Fatal(err)
	}
	renderer, err := render.NewRenderer(files)
	if err != nil {
		t.Fatal(err)
	}
	defer renderer.Close()
	doc := openEffectFixture(t, "nuxtui")
	ctx := t.Context()
	view := NewLayoutView(doc, renderer)
	for _, tc := range []struct {
		id         codec.ID
		text, face string
	}{
		{codec.ID{Session: 1890, Local: 30690}, "⌘", "DMSans-Medium"},
		{codec.ID{Session: 2082, Local: 4}, "○", "DMSans-9ptRegular"},
	} {
		node, _ := doc.Node(tc.id)
		matrix, visible, err := view.WorldTransform(ctx, tc.id)
		if err != nil || !visible {
			t.Fatalf("%s: visibility %v, %v", tc.id, visible, err)
		}
		width, height := float32(math.Ceil(float64(node.Width)))+4, float32(math.Ceil(float64(node.Height)))+4
		vp := Viewport{Bounds: codec.Bounds{X: matrix[2] - 2, Y: matrix[5] - 2, Width: width, Height: height}, Width: int(width * 8), Height: int(height * 8)}
		frame, err := view.SelectionFrame(ctx, []codec.ID{tc.id}, vp)
		if err != nil || len(frame.Draws) != 1 {
			t.Fatalf("%s: %d draws, %v", tc.id, len(frame.Draws), err)
		}
		draw := frame.Draws[0]
		if draw.Op != render.Text || draw.Characters != tc.text || draw.FontFamily != "DM Sans" || draw.NamedPostScript != tc.face {
			t.Fatalf("%s: face %q/%q for %q", tc.id, draw.FontFamily, draw.NamedPostScript, draw.Characters)
		}
		pixels, err := renderer.PNG(ctx, frame)
		if err != nil {
			t.Fatal(err)
		}
		img, err := png.Decode(bytes.NewReader(pixels))
		if err != nil {
			t.Fatal(err)
		}
		ink := 0
		for y := 0; y < img.Bounds().Dy(); y++ {
			for x := 0; x < img.Bounds().Dx(); x++ {
				r, g, b, _ := img.At(x, y).RGBA()
				if r != 0xffff || g != 0xffff || b != 0xffff {
					ink++
				}
			}
		}
		if ink < 200 {
			t.Fatalf("missing visible %q: %d pixels", tc.text, ink)
		}
		if err := prepare.CheckCompatibilityWithDrawing(ctx, doc, view.CheckInstanceDrawing, tc.id); err != nil {
			t.Fatal(err)
		}
		draw.NamedPostScript += "-unavailable"
		if _, _, ok := renderer.MeasureTextBox(ctx, draw, width); ok {
			t.Fatal("未安装的字体实例意外通过")
		}
	}
	id := codec.ID{Session: 2082, Local: 4}
	if err := prepare.CheckCompatibilityWithDrawing(ctx, doc, NewLayoutView(doc, nil).CheckInstanceDrawing, id); err == nil {
		t.Fatal("没有原生字体时不应准入无存档字形的源文字")
	}
}
