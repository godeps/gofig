package preview

import (
	"bytes"
	"maps"
	"math"
	"reflect"
	"slices"
	"strings"
	"testing"

	figcodec "github.com/godeps/gofig/codec"
	figrender "github.com/godeps/gofig/render"
)

func TestMaterialIconsPlacedLinksKeepInkAndGeometry(t *testing.T) {
	doc := openEffectFixture(t, "material3")
	ctx := t.Context()
	root := figcodec.ID{Session: 55594, Local: 2486}
	path := root.String() + "/52040:21484"
	occurrence := materialTextOccurrence(t, doc, root, path)
	node := occurrence.Layer
	source := occurrence.PropertyTextData
	metrics := occurrence.Edits[1].TextMetrics
	wantRanges := []figcodec.TextStyleRange{
		{Start: 0, End: 23, StyleID: 6}, {Start: 23, End: 57, StyleID: 4}, {Start: 57, End: 59, StyleID: 6},
		{Start: 59, End: 65, StyleID: 7}, {Start: 65, End: 88, StyleID: 10}, {Start: 88, End: 121, StyleID: 7},
	}
	if node.Text != "Find more icons in the Material Design Icons Stickersheet or the Material Symbols plugin for access to over 2,500 glyphs." ||
		node.Width != 842 || node.Height != 48 || !slices.Equal(figcodec.TextStyleRanges(node.Text, source), wantRanges) {
		t.Fatalf("Icons 的有效文字、字符区间或放置尺寸不符: %q / %g×%g", node.Text, node.Width, node.Height)
	}
	styles := figcodec.NewStyleResolver(doc)
	_, runs, err := styles.NativeTextRuns(ctx, node, source, metrics, nil)
	if err != nil || runs[4].Node.TextFormat.Decoration != "UNDERLINE" || runs[10].Node.TextFormat.Decoration != "UNDERLINE" ||
		runs[4].Weight != 400 || runs[10].Weight != 400 {
		t.Fatalf("链接有效文字样式不符: %v", err)
	}
	table := figcodec.TextStyleTable(source)
	boxes, _ := metrics["hyperlinkBoxes"].([]any)
	if len(boxes) != 2 {
		t.Fatalf("原稿记录的链接框数: %d", len(boxes))
	}
	for i, styleID := range []uint32{4, 10} {
		box := boxes[i].(map[string]any)
		wantURL := table[styleID]["hyperlink"].(map[string]any)["url"]
		if box["url"] != wantURL || box["hyperlinkID"] != int32(i+1) {
			t.Fatalf("链接框目标与属性样式不符: %d / %d", i, styleID)
		}
	}
	glyphs, rects, err := doc.DecodePlacedTextDrawing(ctx, node.Text, metrics)
	if err != nil || len(glyphs) != 121 || len(rects) != 2 || rects[0].StyleID != 13 || rects[1].StyleID != 11 {
		t.Fatalf("原稿的两组派生编号或字形不符: %d / %v / %v", len(glyphs), rects, err)
	}
	if glyphs[0].Y != 18.15234375 || glyphs[103].Y != 42.15234375 || glyphs[120].X != 139.67578125 {
		t.Fatal("保存的两行字形与 TS 准备包坐标不符")
	}
	if err := NewLayoutView(doc, nil).CheckInstanceDrawing(ctx, root); err != nil {
		t.Fatalf("真实 Header 无法生成原生绘制: %v", err)
	}
	draws, err := drawMaterialText(t, doc, styles, occurrence, source)
	if err != nil {
		t.Fatal(err)
	}
	const bodyInk, linkInk = 0xff1d1b20, 0xff6750a4
	ink := func(char uint32) uint32 {
		if char >= 23 && char < 57 || char >= 65 && char < 88 {
			return linkInk
		}
		return bodyInk
	}
	paths := checkMaterialGlyphDraws(t, glyphs, draws, ink)
	if len(draws) != paths+2 {
		t.Fatalf("应绘制两个真实下划线矩形，实际装饰数量 %d", len(draws)-paths)
	}
	for i, rect := range rects {
		got := draws[paths+i]
		if got.Op != figrender.Rectangle || got.ARGB != linkInk || got.Transform[2] != rect.X ||
			got.Transform[5] != rect.Y || got.Width != rect.Width || got.Height != rect.Height {
			t.Fatalf("链接装饰 %d 未保留原始油墨和矩形: %+v / %+v", i, got, rect)
		}
	}
}

func TestMaterialPlacedSharedTextStyleUsesCachedGlyphs(t *testing.T) {
	doc := openEffectFixture(t, "material3")
	ctx := t.Context()
	styles := figcodec.NewStyleResolver(doc)
	for _, sample := range []struct {
		path, literal, style string
		glyphs               int
		firstX, lastX        float32
		ink                  uint32
		checkInstance        bool
	}{
		{"53977:33580/53977:33618", "Longer Action", "53699:36029", 13, .02695465087890625, 81.1800765991211, 0xffd0bcff, false},
		{"54877:30902/54061:33874", "Title", "53699:36025", 5, 0, 20.730077743530273, 0xff49454f, true},
	} {
		t.Run(sample.literal, func(t *testing.T) {
			rootText, relative, _ := strings.Cut(sample.path, "/")
			root, err := figcodec.ParseID(rootText)
			if err != nil {
				t.Fatal(err)
			}
			if sample.checkInstance {
				if err := NewLayoutView(doc, nil).CheckInstanceDrawing(ctx, root); err != nil {
					t.Fatalf("真实 Tooltip 无法生成原生绘制: %v", err)
				}
			}
			occurrence := materialTextOccurrence(t, doc, root, sample.path)
			node := occurrence.Layer
			source, _, err := doc.TextData(ctx, node.ID)
			if err != nil {
				t.Fatal(err)
			}
			original, err := styles.TextStyle(ctx, node.ID)
			if err != nil {
				t.Fatal(err)
			}
			ref := occurrence.Edits[0].Typography["styleIdForText"].(map[string]any)
			placed, err := styles.OccurrenceTextStyle(ctx, ref)
			if err != nil || original.Node.ID.String() != sample.style || original.Node.ID != placed.Node.ID {
				t.Fatalf("实例和源图层没引用同一个文字样式: %v / %s / %s", err, original.Node.ID, placed.Node.ID)
			}
			geometry, err := doc.InstanceGeometry(ctx, root)
			if err != nil {
				t.Fatal(err)
			}
			geometry, err = doc.ResolveInstanceEditsForReview(ctx, geometry)
			if err != nil {
				t.Fatal(err)
			}
			raw := geometry.Derived[relative].TextMetrics
			if len(occurrence.Edits) != 2 || !occurrence.Edits[1].IsDerivedRecord() {
				t.Fatalf("缺少真实的派生覆盖: %s", sample.path)
			}
			if metrics := occurrence.Edits[1].TextMetrics; metrics != nil && !reflect.DeepEqual(metrics, raw) {
				t.Fatal("实际放置的字形与源派生记录不符")
			}
			// 独立验证字体语义。缓存是否能穿过组件纯文本赋值由另一个测试覆盖。
			occurrence.Edits[1].TextMetrics = raw
			occurrence.TextChanged = false
			effective := original.ApplyText(node)
			if node.Text != sample.literal || effective.FontFamily != "Roboto" || effective.FontStyle != "Medium" ||
				effective.FontSize != 14 || effective.LineHeight.Value != 20 || effective.LetterSpacing.Value != .1 {
				t.Fatalf("原稿排版与 TS 有效文字不符: %q / %s %s %g", node.Text, effective.FontFamily, effective.FontStyle, effective.FontSize)
			}
			weight, italic := figcodec.RecordedFontFace(effective.FontFamily, effective.FontStyle, raw)
			glyphs, _, err := doc.DecodePlacedTextDrawing(ctx, node.Text, raw)
			if err != nil || weight != 500 || italic || len(glyphs) != sample.glyphs ||
				glyphs[0].X != sample.firstX || glyphs[len(glyphs)-1].X != sample.lastX || glyphs[0].Y != 14.78515625 {
				t.Fatalf("字形位置、数量或字体元数据与 TS 准备包不符: %d / %d / %v", len(glyphs), weight, err)
			}
			draws, err := drawMaterialText(t, doc, styles, occurrence, source)
			if err != nil {
				t.Fatal(err)
			}
			if len(draws) != checkMaterialGlyphDraws(t, glyphs, draws, func(uint32) uint32 { return sample.ink }) {
				t.Fatal("共享样式绘制带入额外的操作")
			}
			stale := maps.Clone(raw)
			stale["fontMetaData"] = []any{}
			occurrence.Edits[1].TextMetrics = stale
			if draws, err := drawMaterialText(t, doc, styles, occurrence, source); err == nil ||
				!strings.Contains(err.Error(), "fontMetaData") || len(draws) != 0 {
				t.Fatalf("共享样式错误使用了无字体证据的缓存: %v", err)
			}
			stale["fontMetaData"] = raw["fontMetaData"]
			staleGlyphs := slices.Clone(raw["glyphs"].([]any))
			first := maps.Clone(staleGlyphs[0].(map[string]any))
			first["fontSize"], staleGlyphs[0] = float32(16), first
			stale["glyphs"] = staleGlyphs
			if draws, err := drawMaterialText(t, doc, styles, occurrence, source); err == nil ||
				!strings.Contains(err.Error(), "字号") || len(draws) != 0 {
				t.Fatalf("共享样式错误使用了不同字号的缓存: %v", err)
			}
		})
	}
}

func materialTextOccurrence(t *testing.T, doc *figcodec.Document, root figcodec.ID, path string) figcodec.InstanceOccurrence {
	t.Helper()
	var occurrence figcodec.InstanceOccurrence
	err := doc.WalkInstance(t.Context(), root, func(layer figcodec.InstanceOccurrence, children func() error) error {
		if layer.Path == path {
			occurrence = layer
		}
		return children()
	})
	if err != nil || occurrence.Path != path {
		t.Fatalf("未读取到真实放置 %s: %v", path, err)
	}
	return occurrence
}

func drawMaterialText(t *testing.T, doc *figcodec.Document, styles *figcodec.StyleResolver,
	occurrence figcodec.InstanceOccurrence, source map[string]any) ([]figrender.Draw, error) {
	t.Helper()
	ctx := t.Context()
	b := frameBuilder{doc: doc, styles: styles}
	fills, err := styles.OccurrencePaints(ctx, occurrence, false)
	if err != nil {
		t.Fatal(err)
	}
	variableResolver, err := styles.Variables(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	root, _, _ := strings.Cut(occurrence.Path, "/")
	id, err := figcodec.ParseID(root)
	if err != nil {
		t.Fatal(err)
	}
	scope, err := variableResolver.Scope(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	handled, err := b.drawOccurrenceText(ctx, occurrence.Layer, [6]float32{1, 0, 0, 0, 1, 0},
		source, defaultTextFills(fills), occurrence, scope, false)
	if !handled {
		t.Fatal("未使用放置文字绘制路径")
	}
	return b.frame.Draws, err
}

func checkMaterialGlyphDraws(t *testing.T, glyphs []figcodec.TextOutline, draws []figrender.Draw, ink func(uint32) uint32) int {
	t.Helper()
	i := 0
	for _, glyph := range glyphs {
		if len(glyph.Commands) == 0 {
			continue
		}
		y := float32(math.Floor(float64(glyph.Y) + .5))
		if i >= len(draws) || draws[i].Op != figrender.Path || draws[i].ARGB != ink(*glyph.FirstCharacter) ||
			draws[i].Transform != ([6]float32{glyph.FontSize, 0, glyph.X, 0, -glyph.FontSize, y}) ||
			!bytes.Equal(draws[i].Encoded, glyph.Commands) {
			t.Fatalf("第 %d 个字形没有保留源轮廓、坐标或有效油墨", i)
		}
		i++
	}
	return i
}

func TestMaterialRepeatedStyleUsesOnlyMatchingMasterGlyph(t *testing.T) {
	doc := openEffectFixture(t, "material3")
	ctx := t.Context()
	styles := figcodec.NewStyleResolver(doc)
	for _, path := range []string{"52112:27108/51964:62996/51964:63572/51964:70953", "52977:34053/51964:63754/51964:70953"} {
		t.Run(path, func(t *testing.T) {
			key, _, _ := strings.Cut(path, "/")
			id, err := figcodec.ParseID(key)
			if err != nil {
				t.Fatal(err)
			}
			o := materialTextOccurrence(t, doc, id, path)
			source, metrics, err := doc.TextData(ctx, o.Layer.ID)
			if err != nil {
				t.Fatal(err)
			}
			glyphs, _, err := doc.DecodePlacedTextDrawing(ctx, "A", metrics)
			if err != nil || len(glyphs) != 1 || len(glyphs[0].Commands) == 0 {
				t.Fatalf("原图层没有单个 A 轮廓: %v", err)
			}
			for _, edit := range o.Edits {
				if edit.TextMetrics != nil {
					t.Fatal("测试放置已有独立的文字缓存")
				}
			}
			draws, err := drawMaterialText(t, doc, styles, o, source)
			if err != nil || len(draws) != 1 || !bytes.Equal(draws[0].Encoded, glyphs[0].Commands) {
				t.Fatalf("相同源样式放置未使用真实 A 轮廓: %v", err)
			}
			o.Layer.Width++
			if draws, err := drawMaterialText(t, doc, styles, o, source); err == nil || len(draws) != 0 {
				t.Fatal("边界改变后误用了源排版")
			}
			o.Layer.Width--
			o.Layer.Text = "B"
			if draws, err := drawMaterialText(t, doc, styles, o, source); err == nil || len(draws) != 0 {
				t.Fatal("同长不同文字误用了源 A 轮廓")
			}
			o.Layer.Text = "A"
			o.Edits[0].Typography = map[string]any{"styleIdForText": map[string]any{"guid": map[string]any{"sessionID": uint32(53699), "localID": uint32(36029)}}}
			if draws, err := drawMaterialText(t, doc, styles, o, source); err == nil || len(draws) != 0 {
				t.Fatal("不同文字样式误用了源排版")
			}
		})
	}
}
