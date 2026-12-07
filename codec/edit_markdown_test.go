package codec

import (
	"bytes"
	"testing"
)

func TestReplaceInlineTextRejectsUnknownSourceStyle(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	doc, err := NewDocument(ctx, "Markdown")
	if err != nil {
		t.Fatal(err)
	}
	id, err := doc.AddLayer(ctx, LayerSpec{
		Parent: doc.Pages()[0], Kind: "TEXT", Text: "old",
		FontFamily: "Inter", FontStyle: "Regular", FontSize: 16,
	})
	if err != nil {
		t.Fatal(err)
	}
	original := map[string]any{
		"characters":        "old",
		"characterStyleIDs": []any{uint32(5), uint32(5), uint32(5)},
		"styleOverrideTable": []any{
			map[string]any{"styleID": uint32(5), "textTracking": float32(6)},
		},
	}
	node := doc.nodes[id]
	if err := doc.patchFields(ctx, node, map[string]any{"textData": original}); err != nil {
		t.Fatal(err)
	}
	record := bytes.Clone(doc.records[node.recordIndex])
	if err := doc.Edit(func(draft *Document) error {
		_, err := draft.ReplaceInlineText(ctx, id, "new", nil, nil)
		return err
	}); err == nil {
		t.Fatal("替换误清除了无法解释的字符样式")
	}
	if current := doc.nodes[id]; current.Text != "old" || !bytes.Equal(doc.records[current.recordIndex], record) {
		t.Fatalf("失败后图层文字或原始编码改变: %q", current.Text)
	}
}

func TestReplaceInlineTextInvalidatesSavedLayout(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	doc, err := NewDocument(ctx, "Markdown")
	if err != nil {
		t.Fatal(err)
	}
	id, err := doc.AddLayer(ctx, LayerSpec{
		Parent: doc.Pages()[0], Kind: "TEXT", Text: "old",
		FontFamily: "Inter", FontStyle: "Regular", FontSize: 16,
	})
	if err != nil {
		t.Fatal(err)
	}
	record := map[string]any{
		"characters": "old", "layoutVersion": uint32(3),
		"layoutSize": map[string]any{"x": float32(37), "y": float32(19)},
	}
	if err := doc.patchFields(ctx, doc.nodes[id], map[string]any{
		"textData": record, "derivedTextData": map[string]any{"layoutSize": record["layoutSize"]},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := doc.ReplaceInlineText(ctx, id, "new", nil, nil); err != nil {
		t.Fatal(err)
	}
	source, derived, err := doc.TextData(ctx, id)
	if err != nil || source["characters"] != "new" || source["layoutVersion"] != uint32(3) ||
		source["layoutSize"] != nil || derived["layoutSize"] != nil || derived["characters"] == "old" {
		t.Fatalf("替换后旧排版缓存或原文元数据处理有误: %v / %v / %v", source, derived, err)
	}
}
