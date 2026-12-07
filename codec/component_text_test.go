package codec

import (
	"reflect"
	"strings"
	"testing"
)

func TestPlacedTextPropertyEditInvalidatesSavedLayout(t *testing.T) {
	ctx := t.Context()
	doc, err := NewDocument(ctx, "实例文字缓存")
	if err != nil {
		t.Fatal(err)
	}
	page, property := doc.Pages()[0], ID{Session: 9, Local: 1}
	literal := func(text string) map[string]any {
		return map[string]any{"textValue": map[string]any{"characters": text}}
	}
	master := occurrenceTestLayer(t, doc, page, "SYMBOL", 60, 48, 0, 0, map[string]any{
		"componentPropDefs": []any{map[string]any{"id": encodeID(property), "type": "TEXT", "name": "Label", "initialValue": literal("AB")}},
	})
	label := occurrenceTestLayer(t, doc, master, "TEXT", 60, 48, 0, 0, map[string]any{
		"textData":       map[string]any{"characters": "AB"},
		"textAutoResize": "NONE",
		"parameterConsumptionMap": map[string]any{"entries": []any{map[string]any{
			"variableField": "TEXT_DATA", "variableData": map[string]any{
				"dataType": "PROP_REF", "value": map[string]any{"propRefValue": map[string]any{"defId": encodeID(property)}},
			},
		}}},
	})
	placement := func(x float32) ID {
		return occurrenceTestLayer(t, doc, page, "INSTANCE", 60, 48, x, 0, map[string]any{
			"symbolData": map[string]any{"symbolID": encodeID(master)},
			"componentPropAssignments": []any{
				map[string]any{"defID": encodeID(property), "value": literal("CD")},
			},
			"derivedSymbolData": []any{map[string]any{
				"guidPath": occurrenceTestPath(label), "transform": encodeMatrix([6]float32{1, 0, 3, 0, 1, 0}),
				"derivedTextData": map[string]any{
					"layoutSize": map[string]any{"x": float32(60), "y": float32(48)},
					"glyphs":     []any{map[string]any{"firstCharacter": uint32(0)}, map[string]any{"firstCharacter": uint32(1)}},
					"baselines": []any{map[string]any{
						"firstCharacter": uint32(0), "endCharacter": uint32(2), "lineHeight": float32(20),
						"position": map[string]any{"x": float32(0), "y": float32(15)},
					}},
				},
			}},
		})
	}
	edited, sibling := placement(0), placement(70)
	doc = reopenOccurrenceTest(t, doc)
	cache := func(id ID) InstanceEdit {
		t.Helper()
		g, err := doc.InstanceGeometry(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return g.Derived[label.String()]
	}
	before := cache(edited)
	if before.TextMetrics == nil || before.Transform == nil {
		t.Fatal("初始实例缺少保存的排版或位置")
	}
	if err := doc.WalkInstance(ctx, edited, func(o InstanceOccurrence, children func() error) error {
		if o.Layer.ID == label && (o.Layer.Text != "CD" || o.TextChanged || o.PropertyTextData["characters"] != "CD") {
			t.Fatal("归档赋值应使用自身路径的排版")
		}
		return children()
	}); err != nil {
		t.Fatal(err)
	}
	// 改回主组件文字，字长相同，仍应永久清除原放置缓存。
	if err := doc.SetComponentProperty(ctx, edited, property, "AB"); err != nil {
		t.Fatal(err)
	}
	doc = reopenOccurrenceTest(t, doc)
	if after := cache(edited); after.TextMetrics != nil || !reflect.DeepEqual(after.Transform, before.Transform) {
		t.Fatal("重开未清除过期文字排版，或误改变换")
	}
	if peer := cache(sibling); !reflect.DeepEqual(peer.TextMetrics, before.TextMetrics) {
		t.Fatal("文字编辑清除了兄弟放置的缓存")
	}
	if err := doc.WalkInstance(ctx, edited, func(o InstanceOccurrence, children func() error) error {
		if o.Layer.ID == label && (o.Layer.Text != "AB" || o.TextChanged || o.Layer.Transform[2] != 3) {
			t.Fatal("重开后未恢复有效字符和原放置位置")
		}
		return children()
	}); err != nil {
		t.Fatal(err)
	}
}

func TestPlacedTextValidatesFontAndParagraphCache(t *testing.T) {
	font := map[string]any{"family": "Avenir", "style": "Book Oblique", "postscript": "Avenir-BookOblique"}
	derived := map[string]any{
		"fontMetaData": []any{
			map[string]any{"key": font, "fontWeight": int32(350), "fontStyle": "ITALIC"},
		},
		"baselines": []any{
			map[string]any{"firstCharacter": uint32(0), "endCharacter": uint32(2), "lineHeight": float32(20),
				"position": map[string]any{"x": float32(7), "y": float32(16)}},
			map[string]any{"firstCharacter": uint32(2), "endCharacter": uint32(4), "lineHeight": float32(20),
				"position": map[string]any{"x": float32(7), "y": float32(43)}},
		},
	}
	family, style, err := OccurrenceFontName(font)
	if err != nil || family != "Avenir" || style != "Book Oblique" {
		t.Fatalf("未读取原字体族和样式: %q / %q / %v", family, style, err)
	}
	if err := CheckPlacedFontFace(font, derived); err != nil {
		t.Fatal(err)
	}
	if weight, italic := RecordedFontFace(family, style, derived); weight != 350 || !italic {
		t.Fatalf("必须采用保存的字重和斜体: %d / %v", weight, italic)
	}
	if err := CheckPlacedFontFace(map[string]any{"family": "Avenir", "style": "Regular"}, derived); err == nil {
		t.Fatal("错误字体覆盖复用了缓存")
	}
	if err := CheckPlacedFontFace(map[string]any{"family": family, "style": style, "postscript": "OtherFace"}, derived); err == nil {
		t.Fatal("不同 PostScript 名复用了缓存")
	}
	if err := checkPlacedTextBaselines("A\nBC", derived); err != nil {
		t.Fatal(err)
	}
	if err := checkPlacedTextBaselines("A\nB", derived); err == nil {
		t.Fatal("缩短字面量后旧行范围仍然通过")
	}
	if err := checkPlacedTextBaselines("A\nBCD", derived); err == nil {
		t.Fatal("旧行未覆盖新增字符却仍然通过")
	}
}

func TestNestedLiteralSelectsItsOwnPlacedGlyphs(t *testing.T) {
	ctx := t.Context()
	doc, err := NewDocument(ctx, "放置的同长度文字")
	if err != nil {
		t.Fatal(err)
	}
	source := Node{Kind: "TEXT", Text: "base"}
	makeMetrics := func(x float32) map[string]any {
		return map[string]any{
			"glyphs":    []any{map[string]any{"firstCharacter": uint32(0)}},
			"baselines": []any{map[string]any{"firstCharacter": uint32(0), "endCharacter": uint32(4), "lineHeight": float32(16), "position": map[string]any{"x": x, "y": float32(12)}}},
		}
	}
	value := "text"
	property := occurrenceProperty{value: ComponentPropertyValue{Text: &value, TextData: map[string]any{"characters": value}}}
	for chosen := 0; chosen < 2; chosen++ {
		pose := [6]float32{1, 0, 30, 0, 1, 0}
		o := InstanceOccurrence{Layer: source, Edits: []InstanceEdit{{TextMetrics: makeMetrics(3), Transform: &pose}, {TextMetrics: makeMetrics(9), Transform: &pose}}}
		expected := o.Edits[chosen].TextMetrics
		if err := o.applyPropertyText(ctx, NewStyleResolver(doc), source, property, chosen, true); err != nil {
			t.Fatal(err)
		}
		if o.TextChanged || o.Layer.Text != "text" || !reflect.DeepEqual(o.Edits[chosen].TextMetrics, expected) || o.Edits[1-chosen].TextMetrics != nil || o.Edits[1-chosen].Transform != &pose {
			t.Fatal("使用了非赋值作用域的同字长缓存，或移除了几何覆盖")
		}
	}
}

func TestPlacedListPropertyRequiresMatchingParagraphCache(t *testing.T) {
	const text = "A\nB"
	plain := map[string]any{"lineType": "PLAIN"}
	item := map[string]any{"lineType": "UNORDERED_LIST", "indentationLevel": int32(1), "isFirstLineOfList": true}
	data := map[string]any{"characters": text, "lines": []any{plain, item}}
	source := Node{Kind: "TEXT", Text: "原稿占位文字"}
	property := occurrenceProperty{value: ComponentPropertyValue{Text: new(text), TextData: data}}
	baseline := func(start, end uint32, x, y float32) map[string]any {
		return map[string]any{"firstCharacter": start, "endCharacter": end, "lineHeight": float32(20),
			"position": map[string]any{"x": x, "y": y}}
	}
	glyph := func(y float32) map[string]any {
		return map[string]any{"position": map[string]any{"y": y}}
	}
	a, b, marker := glyph(14), glyph(34), glyph(34)
	a["firstCharacter"], b["firstCharacter"] = uint32(0), uint32(2)
	metrics := map[string]any{
		"baselines": []any{baseline(0, 2, 0, 14), baseline(2, 3, 21, 34)},
		"glyphs":    []any{a, marker, b},
	}
	check := func(index int) (InstanceOccurrence, error) {
		o := InstanceOccurrence{Layer: source, Edits: []InstanceEdit{{TextMetrics: metrics}}}
		err := o.applyPropertyText(t.Context(), nil, source, property, index, true)
		return o, err
	}
	if o, err := check(0); err != nil || o.Layer.Text != text || o.PropertyTextData["characters"] != text {
		t.Fatalf("同一放置保存的列表赋值无法应用: %v", err)
	}
	if _, err := check(-1); err == nil || !strings.Contains(err.Error(), "baselines") {
		t.Fatalf("属性赋值借用了其他作用域的缓存: %v", err)
	}
	item["unknown"] = true
	if _, err := check(0); err == nil || !strings.Contains(err.Error(), "unknown") {
		t.Fatalf("已有缓存掩盖了未知段落字段: %v", err)
	}
	delete(item, "unknown")
	property.value.Text = new("A\nBB")
	data["characters"] = *property.value.Text
	if _, err := check(0); err == nil || !strings.Contains(err.Error(), "baselines") {
		t.Fatalf("改字后仍使用旧列表行范围: %v", err)
	}
}

func TestHiddenArchivedPropertyTextKeepsLiteralWithoutBorrowingCache(t *testing.T) {
	const text = "New"
	style := map[string]any{"styleID": uint32(2), "textDecoration": "UNDERLINE"}
	data := map[string]any{"characters": text, "styleOverrideTable": []any{style},
		"characterStyleIDs": []any{uint32(2), uint32(2), uint32(2)}}
	property := occurrenceProperty{value: ComponentPropertyValue{Text: new(text), TextData: data}}
	source := Node{Kind: "TEXT", Text: "Old", Visible: true}
	check := func(visible bool, index int) (InstanceOccurrence, error) {
		o := InstanceOccurrence{Layer: source, Edits: []InstanceEdit{{TextMetrics: map[string]any{"glyphs": []any{}}}}}
		o.applyPropertyVisibility(occurrenceProperty{value: ComponentPropertyValue{Visible: &visible}})
		err := o.applyPropertyText(t.Context(), nil, source, property, index, true)
		return o, err
	}
	if o, err := check(false, -1); err != nil || o.Layer.Visible || o.Layer.Text != text ||
		!reflect.DeepEqual(o.PropertyTextData, data) || o.Edits[0].TextMetrics != nil {
		t.Fatalf("隐藏的原稿赋值未保留文字和样式，或借用了缓存: %v", err)
	}
	if _, err := check(true, -1); err == nil || !strings.Contains(err.Error(), "baselines") {
		t.Fatalf("可见的分段赋值没有要求匹配放置缓存: %v", err)
	}
	if _, err := check(false, 0); err == nil || !strings.Contains(err.Error(), "baselines") {
		t.Fatalf("隐藏的分段赋值接受脏缓存: %v", err)
	}
	data["styleOverrideTable"] = []any{style, style}
	if _, err := check(false, -1); err == nil || !strings.Contains(err.Error(), "重复") {
		t.Fatalf("隐藏的分段赋值接受歧义样式: %v", err)
	}
	data["styleOverrideTable"] = []any{style}
	style["unknown"] = true
	if _, err := check(false, -1); err == nil || !strings.Contains(err.Error(), "unknown") {
		t.Fatalf("隐藏的分段赋值接受未知字符样式: %v", err)
	}
	delete(style, "unknown")
	data["unknown"] = true
	if _, err := check(false, -1); err == nil || !strings.Contains(err.Error(), "unknown") {
		t.Fatalf("隐藏的分段赋值接受未知文字字段: %v", err)
	}
}

func TestPlainScalarIndexedBaselineRequiresEveryArchivedScalar(t *testing.T) {
	derived := map[string]any{"baselines": []any{map[string]any{"firstCharacter": uint32(0), "endCharacter": uint32(3), "lineHeight": float32(16), "position": map[string]any{"x": float32(0), "y": float32(12)}}}}
	glyphs := []any{map[string]any{"firstCharacter": uint32(0)}, map[string]any{"firstCharacter": uint32(1)}, map[string]any{"firstCharacter": uint32(2)}}
	derived["glyphs"] = glyphs
	const text = "𝐓 A"
	if err := checkPlainPlacedBaselines(text, derived); err != nil || !SavedGlyphsCoverLiteral(text, derived) {
		t.Fatalf("verified scalar glyphs failed: %v", err)
	}
	if err := checkPlacedTextBaselines(text, derived); err == nil {
		t.Fatal("styled UTF-16 runs used a scalar baseline")
	}
	glyphs[2].(map[string]any)["firstCharacter"] = uint32(1)
	if err := checkPlainPlacedBaselines(text, derived); err == nil || SavedGlyphsCoverLiteral(text, derived) {
		t.Fatal("duplicated offset accepted")
	}
}

func TestHiddenRichAssignmentRetainsContentUntilItsAncestorIsVisible(t *testing.T) {
	const label = "Learn more"
	data := map[string]any{"characters": label, "characterStyleIDs": []any{uint32(2)}, "styleOverrideTable": []any{map[string]any{"styleID": uint32(2), "hyperlink": map[string]any{"url": "https://example.test"}, "textDecoration": "UNDERLINE"}}}
	property := occurrenceProperty{value: ComponentPropertyValue{Text: new(label), TextData: data}}
	makeOccurrence := func() InstanceOccurrence {
		return InstanceOccurrence{Layer: Node{Kind: "TEXT", Text: "Button"}, Edits: []InstanceEdit{{TextMetrics: map[string]any{"glyphs": []any{map[string]any{"firstCharacter": uint32(0)}}}}}}
	}
	hidden := makeOccurrence()
	if err := hidden.applyPropertyText(t.Context(), nil, hidden.Layer, property, -1, false); err != nil || hidden.Layer.Text != label || hidden.Edits[0].TextMetrics != nil || !hidden.TextChanged {
		t.Fatalf("hidden rich property or old glyph isolation: %v", err)
	}
	visible := makeOccurrence()
	if err := visible.applyPropertyText(t.Context(), nil, visible.Layer, property, -1, true); err == nil {
		t.Fatal("visible assignment used unrelated Button glyphs")
	}
}
