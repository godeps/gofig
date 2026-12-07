package preview

import (
	"strings"
	"testing"

	figcodec "github.com/godeps/gofig/codec"
)

func TestBoundOccurrenceGlyphsRejectStalePlacement(t *testing.T) {
	for _, tc := range []struct {
		name, current, font, glyphFont string
		cacheWidth, fontSize           float32
		weight                         int
		want                           string
	}{
		{"current", "AB", "Regular", "Regular", 10, 12, 400, ""},
		{"same length", "BA", "Regular", "Regular", 10, 12, 400, "当前字符"},
		{"wrong run face", "AB", "Medium", "Regular", 10, 12, 400, "fontMetaData"},
		{"wrong weight", "AB", "Regular", "Regular", 10, 12, 700, "字重"},
		{"wrong cache bounds", "AB", "Regular", "Regular", 11, 12, 400, "layoutSize"},
		{"wrong glyph size", "AB", "Regular", "Regular", 10, 14, 400, "字号"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			node := figcodec.Node{Text: tc.current, Width: 20, Height: 40}
			const units = 2
			source := map[string]any{"characters": "AB"}
			cache := map[string]any{
				"layoutSize": map[string]any{"x": tc.cacheWidth, "y": float32(20)},
				"fontMetaData": []any{map[string]any{
					"key":       map[string]any{"family": "Example", "style": tc.glyphFont},
					"fontStyle": "NORMAL", "fontWeight": int32(400),
				}},
			}
			styles := map[uint32]figcodec.TextRunStyle{
				0: {Node: figcodec.Node{FontFamily: "Example", FontStyle: "Regular", FontSize: 12}, Weight: 400},
				1: {Node: figcodec.Node{FontFamily: "Example", FontStyle: tc.font, FontSize: 12}, Weight: tc.weight},
			}
			glyphs := []figcodec.TextOutline{{FontSize: 12}, {FontSize: tc.fontSize}}
			err := (&frameBuilder{}).checkBoundOccurrenceGlyphs(t.Context(), node, source, cache, units, styles, glyphs, []uint32{0, 1}, false)
			if tc.want == "" {
				if err != nil {
					t.Fatal(err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("期望 %q，实际 %v", tc.want, err)
			}
		})
	}
}

func TestMaterialExampleSharedTextStyleOwnsSavedTypeface(t *testing.T) {
	doc := openEffectFixture(t, "material3")
	id := figcodec.ID{Session: 56615, Local: 43376}
	if err := NewLayoutView(doc, nil).CheckInstanceDrawing(t.Context(), id); err != nil {
		t.Fatal(err)
	}
}

func TestMaterialButtonDrawingSkipsOnlyInactiveLayout(t *testing.T) {
	doc := openEffectFixture(t, "material3")
	root := figcodec.ID{Session: 58424, Local: 26717}
	ctx := t.Context()
	err := doc.WalkInstance(ctx, root, func(_ figcodec.InstanceOccurrence, children func() error) error { return children() })
	if err == nil || !strings.Contains(err.Error(), "58424:8307/58665:40977") {
		t.Fatalf("缺失的隱藏几何应在完整遍历中可诊断: %v", err)
	}
	if err := NewLayoutView(doc, nil).CheckInstanceDrawing(ctx, root); err != nil {
		t.Fatal(err)
	}
}
