package codec

import (
	"bytes"
	"errors"
	"reflect"
	"testing"
)

func TestOccurrenceInlineTextPersistsOnlyAtNestedOwnerPath(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	doc, err := NewDocument(ctx, "实例 Markdown")
	if err != nil {
		t.Fatal(err)
	}
	page := doc.Pages()[0]
	master := occurrenceTestLayer(t, doc, page, "SYMBOL", 120, 48, 0, 0, nil)
	label, err := doc.AddLayer(ctx, LayerSpec{
		Parent: master, Kind: "TEXT", Name: "原文", Text: "Previous",
		Bounds: Bounds{Width: 110, Height: 24}, FontFamily: "Inter", FontStyle: "Regular", FontSize: 16,
	})
	if err != nil {
		t.Fatal(err)
	}
	outer := occurrenceTestLayer(t, doc, page, "SYMBOL", 120, 48, 0, 0, nil)
	nested := occurrenceTestLayer(t, doc, outer, "INSTANCE", 120, 48, 0, 0, map[string]any{
		"symbolData": map[string]any{"symbolID": encodeID(master)},
	})
	guid := map[string]any{"guids": []any{encodeID(nested), encodeID(label)}}
	derived := map[string]any{"layoutSize": map[string]any{"x": float32(110), "y": float32(23)}}
	place := func() ID {
		return occurrenceTestLayer(t, doc, page, "INSTANCE", 120, 48, 0, 0, map[string]any{
			"symbolData": map[string]any{"symbolID": encodeID(outer), "symbolOverrides": []any{
				map[string]any{"guidPath": guid, "name": "放置标签"},
			}},
			"derivedSymbolData": []any{map[string]any{"guidPath": guid, "derivedTextData": derived}},
		})
	}
	owner, sibling := place(), place()
	doc = reopenOccurrenceTest(t, doc)
	path := owner.String() + "/" + nested.String() + "/" + label.String()
	check := func(content string, runs []InlineTextRun, paragraphs []InlineTextParagraph) (string, error) {
		return doc.ReplaceOccurrenceInlineText(ctx, path, func(node Node) (string, []InlineTextRun, []InlineTextParagraph) {
			if node.FontSize != 16 || node.Width != 110 {
				t.Fatalf("相对样式的基础字号或几何不正确: %+v", node)
			}
			return content, runs, paragraphs
		}, nil)
	}
	before, err := doc.occurrenceAppearanceTarget(ctx, owner, path)
	if err != nil || len(before.Edits) != 2 || before.Edits[1].TextMetrics == nil {
		t.Fatalf("原稿缺少待清除的派生缓存: %+v / %v", before.Edits, err)
	}
	untouched := make(map[ID][]byte)
	for _, id := range []ID{master, label, outer, nested, sibling} {
		untouched[id] = bytes.Clone(doc.records[doc.nodes[id].recordIndex])
	}
	const text = "Head\na 🙂strong"
	runs := []InlineTextRun{
		{Start: 0, End: 5, Style: InlineTextStyle{Size: new(float32(40)), Weight: new(float32(700))}},
		{Start: 7, End: 15, Style: InlineTextStyle{Weight: new(float32(700))}},
	}
	if got, err := check(text, runs, []InlineTextParagraph{{}, {List: "unordered", Level: 1}}); err != nil || got != text {
		t.Fatalf("写入实例文字 = %q / %v", got, err)
	}
	doc = reopenOccurrenceTest(t, doc)
	after, err := doc.occurrenceAppearanceTarget(ctx, owner, path)
	if err != nil || after.OccurrenceCharacters() != text || after.Layer.Name != "放置标签" || after.Layer.Height != before.Layer.Height {
		t.Fatalf("重开后实例子层的文字、名称或尺寸不符: %+v / %v", after.Layer, err)
	}
	data := after.Edits[0].TextData
	want := []TextStyleRange{{Start: 0, End: 5, StyleID: 1}, {Start: 5, End: 7}, {Start: 7, End: 15, StyleID: 2}}
	lines := data["lines"].([]any)
	if !reflect.DeepEqual(TextStyleRanges(text, data), want) || TextStyleTable(data)[1]["fontSize"] != float32(40) ||
		lines[1].(map[string]any)["lineType"] != "UNORDERED_LIST" || after.Edits[1].TextMetrics != nil {
		t.Fatalf("重开后字符区间、列表或缓存不符: %+v / %+v", data, after.Edits[1].TextMetrics)
	}
	record := bytes.Clone(doc.records[doc.nodes[owner].recordIndex])
	if _, err := check("🙂", []InlineTextRun{{Start: 0, End: 1, Style: runs[0].Style}}, nil); err == nil ||
		!bytes.Equal(doc.records[doc.nodes[owner].recordIndex], record) {
		t.Fatal("非法代理对区间改变了实例记录")
	}
	if _, err := check("", nil, nil); err != nil {
		t.Fatal(err)
	}
	doc = reopenOccurrenceTest(t, doc)
	empty, err := doc.occurrenceAppearanceTarget(ctx, owner, path)
	if err != nil || !reflect.DeepEqual(empty.Edits[0].TextData, map[string]any{"characters": ""}) || empty.OccurrenceCharacters() != "" {
		t.Fatalf("重开后空覆盖未替换原字符、样式及段落: %+v / %v", empty.Edits, err)
	}
	for id, raw := range untouched {
		if !bytes.Equal(doc.records[doc.nodes[id].recordIndex], raw) {
			t.Fatalf("编辑改写了目标放置之外的图层 %s", id)
		}
	}
}

func TestOccurrenceInlineTextStoresMeasuredSize(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, mode string
		width      float32
		savedSize  bool
		literal    bool
	}{
		{name: "height", mode: "HEIGHT", width: 85},
		{name: "width and height", mode: "WIDTH_AND_HEIGHT", width: 142},
		{name: "matching saved text and size", mode: "HEIGHT", width: 85, savedSize: true, literal: true},
		{name: "independent size override", mode: "HEIGHT", width: 85, savedSize: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctx := t.Context()
			doc, err := NewDocument(ctx, "实例文字自动尺寸")
			if err != nil {
				t.Fatal(err)
			}
			page := doc.Pages()[0]
			master := occurrenceTestLayer(t, doc, page, "SYMBOL", 120, 120, 0, 0, nil)
			label, err := doc.AddLayer(ctx, LayerSpec{
				Parent: master, Kind: "TEXT", Name: "原文", Text: "Previous",
				Bounds:     Bounds{X: 7, Y: 9, Width: 85, Height: 17},
				FontFamily: "Inter", FontStyle: "Regular", FontSize: 14, TextAutoResize: tc.mode,
			})
			if err != nil {
				t.Fatal(err)
			}
			guid := map[string]any{"guids": []any{encodeID(label)}}
			size := map[string]any{"x": float32(85), "y": float32(17)}
			symbol := map[string]any{"symbolID": encodeID(master)}
			if tc.savedSize {
				override := map[string]any{"guidPath": guid, "size": size}
				if tc.literal {
					override["textData"] = map[string]any{"characters": "Draft"}
				}
				symbol["symbolOverrides"] = []any{override}
			}
			owner := occurrenceTestLayer(t, doc, page, "INSTANCE", 120, 120, 220, 0, map[string]any{
				"symbolData": symbol,
				"derivedSymbolData": []any{map[string]any{
					"guidPath": guid, "size": size,
					"derivedTextData": map[string]any{"layoutSize": size},
				}},
			})
			sibling := occurrenceTestLayer(t, doc, page, "INSTANCE", 120, 120, 440, 0,
				map[string]any{"symbolData": map[string]any{"symbolID": encodeID(master)}})
			doc = reopenOccurrenceTest(t, doc)
			path := owner.String() + "/" + label.String()
			records := make(map[ID][]byte)
			for _, id := range []ID{owner, master, label, sibling} {
				records[id] = bytes.Clone(doc.records[doc.nodes[id].recordIndex])
			}
			parse := func(Node) (string, []InlineTextRun, []InlineTextParagraph) {
				return "Head", []InlineTextRun{{Start: 0, End: 4, Style: InlineTextStyle{Size: new(float32(35))}}}, nil
			}
			layoutErr := errors.New("排版失败")
			fail := func(Node, map[string]any) (Node, error) { return Node{}, layoutErr }
			unsupportedSize := tc.savedSize && !tc.literal
			if _, err := doc.ReplaceOccurrenceInlineText(ctx, path, parse, fail); err == nil ||
				(!unsupportedSize && !errors.Is(err, layoutErr)) ||
				!bytes.Equal(records[owner], doc.records[doc.nodes[owner].recordIndex]) {
				t.Fatalf("失败的测量改变了放置或返回错误不符: %v", err)
			}
			measure := func(n Node, data map[string]any) (Node, error) {
				if n.Text != "Head" || n.Width != 85 || TextStyleTable(data)[1]["fontSize"] != float32(35) {
					t.Fatalf("未测量替换后的富文本: %+v / %+v", n, data)
				}
				n.Width, n.Height = tc.width, 53
				return n, nil
			}
			_, err = doc.ReplaceOccurrenceInlineText(ctx, path, parse, measure)
			if unsupportedSize {
				if err == nil || !bytes.Equal(records[owner], doc.records[doc.nodes[owner].recordIndex]) {
					t.Fatalf("接受了未配对的尺寸覆盖: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			doc = reopenOccurrenceTest(t, doc)
			target, err := doc.occurrenceAppearanceTarget(ctx, owner, path)
			if err != nil || target.Layer.Width != tc.width || target.Layer.Height != 53 ||
				target.Layer.Transform != [6]float32{1, 0, 7, 0, 1, 9} || target.OccurrenceCharacters() != "Head" {
				t.Fatalf("重开后实例尺寸、坐标或文字不符: %+v / %v", target.Layer, err)
			}
			if err := doc.CheckOccurrenceInlineTextBase(ctx, target); err != nil {
				t.Fatal(err)
			}
			literal, cache := target.Edits[0], target.Edits[1]
			if !cache.IsDerivedRecord() || cache.Size == nil || *cache.Size != [2]float32{tc.width, 53} ||
				cache.TextMetrics != nil || (literal.Size != nil) != tc.savedSize ||
				tc.savedSize && *literal.Size != *cache.Size {
				t.Fatalf("文字尺寸及排版缓存未正确写回: %+v / %+v", literal, cache)
			}
			delete(records, owner)
			for id, original := range records {
				if !bytes.Equal(original, doc.records[doc.nodes[id].recordIndex]) {
					t.Fatalf("编辑改变了目标之外的记录 %s", id)
				}
			}
		})
	}
}
