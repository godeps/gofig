//go:build gofig_native && cgo

package preview

import (
	"os"
	"testing"

	"github.com/godeps/gofig/codec"
	"github.com/godeps/gofig/prepare"
	"github.com/godeps/gofig/render"
)

func TestNuxtStructuralHeaderUsesPlacedFrameCornerBindings(t *testing.T) {
	manifest := os.Getenv("GOFIG_TEST_FONT_MANIFEST")
	if manifest == "" {
		t.Skip("设置 GOFIG_TEST_FONT_MANIFEST 验证原稿 Header")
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
	root := codec.ID{Session: 4199, Local: 137459}
	container, ok := doc.Node(codec.ID{Session: 1714, Local: 62827})
	if !ok || len(container.Children) != 4 || container.ResolvedCornerRadii() != [4]float32{6, 6, 6, 6} {
		t.Fatal("missing source NavigationMenuItem Container")
	}
	view := NewLayoutView(doc, renderer)
	frame, err := view.SelectionFrame(t.Context(), []codec.ID{root}, Viewport{Bounds: codec.Bounds{Width: 900, Height: 40}, Width: 900, Height: 40})
	if err != nil {
		t.Fatal(err)
	}
	found, child := false, false
	for _, draw := range frame.Draws {
		if draw.Op == render.Rectangle && draw.Width == 51 && draw.Height == 14 && draw.ARGB == 0xfff8fafc {
			if !draw.IndependentCorners || draw.CornerRadii != [4]float32{4, 4, 4, 4} {
				t.Fatalf("placed frame corners: %v", draw.CornerRadii)
			}
			found = true
		}
		if draw.Characters == "Playground" {
			child = true
		}
	}
	if !found || !child {
		t.Fatalf("missing placed frame (%t) or visible text child (%t)", found, child)
	}
	if err := prepare.CheckCompatibilityWithDrawing(t.Context(), doc, view.CheckInstanceDrawing, root); err != nil {
		t.Fatal(err)
	}
}
