package prepare

import (
	"testing"

	figcodec "github.com/godeps/gofig/codec"
)

func TestVariableOverridePrecedenceResolvesTextBeforeKeepingPlacedCaches(t *testing.T) {
	doc := openSceneFixture(t, "variable-override-precedence.fig")
	tests := []struct {
		name         string
		root         figcodec.ID
		text         string
		keepsLayout  bool
		keepsGlyphs  bool
		keepsHeight  bool
		glyphCount   int
		secondGlyphX float64
		layoutWidth  float64
		layoutHeight float64
	}{
		{
			name:        "nested variable binding",
			root:        figcodec.ID{Session: 9, Local: 1466},
			text:        "Button-sm",
			keepsHeight: true,
		},
		{
			name:        "same literal override",
			root:        figcodec.ID{Session: 9, Local: 1469},
			text:        "Button-sm",
			keepsHeight: true,
		},
		{
			name: "different literal override",
			root: figcodec.ID{Session: 9, Local: 1472},
			text: "Button-sm",
		},
		{
			name:        "return to inherited binding",
			root:        figcodec.ID{Session: 9, Local: 1482},
			text:        "Button-sm",
			keepsHeight: true,
		},
		{
			name:         "unbound staged placement",
			root:         figcodec.ID{Session: 9, Local: 1479},
			text:         "Learn more",
			keepsLayout:  true,
			keepsGlyphs:  true,
			keepsHeight:  true,
			glyphCount:   10,
			secondGlyphX: 6.75,
			layoutWidth:  65,
			layoutHeight: 15,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			scene := projectFixtureOccurrences(t, doc, tt.root)
			layer := placedTextDescendant(t, scene, tt.root, "9:1462")
			if layer["text"] != tt.text {
				t.Fatalf("解析后的文字为 %q，期望 %q", layer["text"], tt.text)
			}
			layout, hasLayout := layer["derivedLayout"].(map[string]any)
			if hasLayout != tt.keepsLayout {
				t.Fatalf("放置布局保留状态为 %t，期望 %t：%v", hasLayout, tt.keepsLayout, layer["derivedLayout"])
			}
			glyphs, hasGlyphs := layer["derivedTextGlyphs"].([]map[string]any)
			if hasGlyphs != tt.keepsGlyphs {
				t.Fatalf("放置字形保留状态为 %t，期望 %t：%T", hasGlyphs, tt.keepsGlyphs, layer["derivedTextGlyphs"])
			}
			if (layer["derivedTextHeight"] != nil) != tt.keepsHeight {
				t.Fatalf("文字高度缓存为 %v，期望保留状态 %t", layer["derivedTextHeight"], tt.keepsHeight)
			}
			if !tt.keepsGlyphs {
				if layer["derivedTextGlyphs"] != nil {
					t.Fatalf("解析文字变化后仍有字形缓存：%T", layer["derivedTextGlyphs"])
				}
				return
			}
			var secondGlyphX float64
			switch value := glyphs[1]["x"].(type) {
			case float32:
				secondGlyphX = float64(value)
			case float64:
				secondGlyphX = value
			}
			if len(glyphs) != tt.glyphCount || secondGlyphX != tt.secondGlyphX {
				t.Fatalf("有效放置字形丢失或被展平：count=%d second.x=%v", len(glyphs), glyphs[1]["x"])
			}
			if layout["width"] != tt.layoutWidth || layout["height"] != tt.layoutHeight {
				t.Fatalf("有效放置布局为 %v，期望 %v × %v", layout, tt.layoutWidth, tt.layoutHeight)
			}
		})
	}
}

func placedTextDescendant(t *testing.T, scene *sceneProjection, root figcodec.ID, componentID string) map[string]any {
	t.Helper()
	pending := []figcodec.ID{root}
	seen := make(map[figcodec.ID]bool)
	for len(pending) != 0 {
		id := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		if seen[id] {
			continue
		}
		seen[id] = true
		layer := scene.nodes[id]
		if layer["componentId"] == componentID {
			return layer
		}
		children, err := preparedChildIDs(layer)
		if err != nil {
			t.Fatal(err)
		}
		pending = append(pending, children...)
	}
	t.Fatalf("实例 %s 下没有源文字 %s", root, componentID)
	return nil
}

func TestSamePlacedTextRangesRetainMetricsAndMarkdownChangeClearsThem(t *testing.T) {
	p := sceneProjection{}
	node := figcodec.Node{Kind: "TEXT", Text: "Button"}
	layer := map[string]any{"text": "Button", "type": "TEXT", "styleRuns": []any{}, "textParagraphs": []any{}, "derivedTextHeight": 15}
	data := map[string]any{"characters": "Button", "lines": []any{map[string]any{"lineType": "PLAIN"}}}
	edit := figcodec.InstanceEdit{TextData: data}
	if _, err := p.projectInstanceText(t.Context(), layer, node, node.ID, edit, figcodec.InstanceEdit{}); err != nil {
		t.Fatal(err)
	}
	if layer["derivedTextHeight"] != 15 {
		t.Fatal("重复的普通行记录使有效的排版缓存失效")
	}
	data["lines"] = []any{map[string]any{"lineType": "ORDERED_LIST", "indentationLevel": int32(1)}}
	if _, err := p.projectInstanceText(t.Context(), layer, node, node.ID, edit, figcodec.InstanceEdit{}); err != nil {
		t.Fatal(err)
	}
	if layer["derivedTextHeight"] != nil {
		t.Fatal("改变段落样式后仍保留旧排版缓存")
	}
}
