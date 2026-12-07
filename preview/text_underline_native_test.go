//go:build gofig_native && cgo

package preview

import (
	"math"
	"os"
	"testing"

	"github.com/godeps/gofig/codec"
	"github.com/godeps/gofig/render"
)

func TestSavedUnderlineUsesActualFontAndIntersectsArchivedInk(t *testing.T) {
	manifest := os.Getenv("GOFIG_TEST_FONT_MANIFEST")
	if manifest == "" {
		t.Skip("set GOFIG_TEST_FONT_MANIFEST for DM Sans metrics")
	}
	files, _, err := render.LoadFontManifest(manifest, "Noto Sans SC")
	if err != nil {
		t.Fatal(err)
	}
	renderer, err := render.NewRenderer(files)
	if err != nil {
		t.Fatal(err)
	}
	defer renderer.Close()
	top, size, ok := renderer.UnderlineMetrics("DM Sans", 500, false)
	if !ok || top != .125 || size != .05 {
		t.Fatalf("DM Sans post metrics %v %g %g", ok, top, size)
	}
	if _, _, ok := renderer.UnderlineMetrics("A missing archive face", 500, false); ok {
		t.Fatal("fallback metrics used under another face name")
	}
	b := frameBuilder{layout: &LayoutView{renderer: renderer}}
	style := codec.TextRunStyle{Node: codec.Node{FontFamily: "DM Sans", FontSize: 20}, Weight: 500}
	glyph := codec.TextOutline{Y: 9.7, FontSize: 20, Advance: 20, HasAdvance: true, Commands: occurrenceTestRectBlob(.4, -.5, .6, .2)["bytes"].([]byte)}
	got, err := b.rebuildSavedUnderline(t.Context(), []codec.TextOutline{glyph}, style, true)
	near := func(a, b float32) bool { return math.Abs(float64(a-b)) < .0001 }
	if err != nil || len(got) != 2 || !near(got[0].Y, 12.5) || !near(got[0].Height, 1) || !near(got[0].Width, 7) || !near(got[1].X, 13) || !near(got[1].Width, 7) {
		t.Fatalf("two spans around intersecting glyph: %+v %v", got, err)
	}
	got, err = b.rebuildSavedUnderline(t.Context(), []codec.TextOutline{glyph}, style, false)
	if err != nil || len(got) != 1 || got[0].Width != 20 {
		t.Fatalf("continuous underline: %+v %v", got, err)
	}
}
