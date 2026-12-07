//go:build gofig_native && cgo

package preview

import (
	"bytes"
	"testing"

	"github.com/godeps/gofig/codec"
	"github.com/godeps/gofig/prepare"
	"github.com/godeps/gofig/render"
)

func TestSourceFontAxesRequireOriginalGlyphsForTheirCurrentLiteral(t *testing.T) {
	ctx := t.Context()
	id := codec.ID{Local: 2}
	axes := []any{map[string]any{"axisTag": uint32(0x6f70737a), "axisName": "OpticalSize", "value": float32(14)}, map[string]any{"axisTag": uint32(0x77676874), "axisName": "Weight", "value": float32(400)}}
	glyph := map[string]any{"commandsBlob": uint32(0), "fontSize": float32(12), "firstCharacter": uint32(0), "position": map[string]any{"x": float32(0), "y": float32(8)}}
	doc := func(axes, glyphs []any) *codec.Document {
		return occurrenceTestDocument(t, []any{occurrenceTestRectBlob(0, -.5, .5, 0)}, occurrenceTestLayer(2, 1, "TEXT", 0, 0, 20, 20, map[string]any{
			"fontVariations": axes, "detachOpticalSizeFromFontSize": true, "fontSize": float32(12), "fontName": map[string]any{"family": "DM Sans", "style": "Regular", "postscript": "DMSans-Regular"},
			"textData": map[string]any{"characters": "A"}, "derivedTextData": map[string]any{"glyphs": glyphs},
		}))
	}
	valid := doc(axes, []any{glyph})
	if err := prepare.CheckCompatibility(ctx, valid); err != nil {
		t.Fatal(err)
	}
	before, err := Frame(ctx, valid, id, Viewport{Bounds: codec.Bounds{Width: 20, Height: 20}, Width: 20, Height: 20})
	if err != nil || len(before.Draws) != 1 || before.Draws[0].Op != render.Path {
		t.Fatalf("expected original source shape: %+v %v", before.Draws, err)
	}
	edited := doc(axes, []any{glyph})
	if err := edited.SetText(ctx, id, "B"); err != nil {
		t.Fatal(err)
	}
	if outlines, err := edited.SavedTextOutlines(ctx, id); err != nil || len(outlines) != 0 {
		t.Fatalf("新文本沿用过期字形: %v %v", outlines, err)
	}
	if node, _ := edited.Node(id); len(node.FontAxes) != 2 {
		t.Fatal("修改正文后丢失变体轴")
	}
	if err := valid.SetGeometry(ctx, id, codec.GeometryChange{Opacity: new(float32(.5))}); err != nil {
		t.Fatal(err)
	}
	reopened := reopenEffectFixture(t, valid)
	out, err := reopened.SavedTextOutlines(ctx, id)
	if err != nil || len(out) != 1 || !bytes.Equal(out[0].Commands, before.Draws[0].Encoded) {
		t.Fatalf("saved glyph changed: %v", err)
	}
	for _, blocked := range []*codec.Document{doc(axes, nil), doc([]any{map[string]any{"axisTag": uint32(0x77777777), "value": float32(1)}}, []any{glyph})} {
		if err := prepare.CheckCompatibility(ctx, blocked); err == nil {
			t.Fatal("unproven variation coordinates or missing glyph accepted")
		}
	}
}
