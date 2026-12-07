package codec

import (
	"bytes"
	"os"
	"slices"
	"testing"
)

func TestOccurrenceContentDraftRoundTrip(t *testing.T) {
	ctx := t.Context()
	doc, err := NewDocument(ctx, "实例文字")
	if err != nil {
		t.Fatal(err)
	}
	page := doc.Pages()[0]
	master := occurrenceTestLayer(t, doc, page, "SYMBOL", 120, 40, 0, 0, nil)
	text, err := doc.AddLayer(ctx, LayerSpec{
		Parent: master, Name: "原文", Kind: "TEXT", Text: "Original label",
		Bounds: Bounds{Width: 110, Height: 24}, FontFamily: "Inter", FontStyle: "Regular", FontSize: 12,
	})
	if err != nil {
		t.Fatal(err)
	}
	placement := func() ID {
		return occurrenceTestLayer(t, doc, page, "INSTANCE", 120, 40, 0, 0, map[string]any{
			"symbolData": map[string]any{"symbolID": encodeID(master)},
		})
	}
	owner, sibling := placement(), placement()
	doc = reopenOccurrenceTest(t, doc)
	unchanged := make(map[ID][]byte)
	for _, id := range []ID{master, text, sibling} {
		unchanged[id] = bytes.Clone(doc.records[doc.nodes[id].recordIndex])
	}
	path := owner.String() + "/" + text.String()
	content := "新区间 🙂"
	err = doc.SetOccurrenceContent(ctx, path, OccurrenceContentChange{
		Text: &content, Name: new("标签"), FontSize: new(float32(18)), FontWeight: new(float32(700)),
		Visible: new(false), Opacity: new(float32(.6)),
	})
	if err != nil {
		t.Fatal(err)
	}
	reopened := reopenOccurrenceTest(t, doc)
	got, err := reopened.occurrenceAppearanceTarget(ctx, owner, path)
	if err != nil {
		t.Fatal(err)
	}
	if got.OccurrenceCharacters() != content || got.Layer.Name != "标签" || got.Layer.Visible || got.Layer.Opacity != .6 {
		t.Fatalf("实例字面量丢失: %+v", got)
	}
	if !slices.ContainsFunc(got.Edits, func(edit InstanceEdit) bool {
		_, style, err := OccurrenceFontName(edit.Typography["fontName"])
		return err == nil && style == "Bold" && edit.Typography["fontSize"] == float32(18)
	}) {
		t.Fatal("实例字号或字重未保存")
	}
	for id, want := range unchanged {
		if !bytes.Equal(reopened.records[reopened.nodes[id].recordIndex], want) {
			t.Fatalf("编辑改写了主组件或兄弟实例 %s", id)
		}
	}
}

func TestOccurrenceContentCompatLiteralClearsOnlyPlacementCache(t *testing.T) {
	src := os.Getenv("PEEK_FIG_OCCURRENCE_COMPAT")
	if src == "" {
		t.Skip("设置 PEEK_FIG_OCCURRENCE_COMPAT 以验证原稿放置")
	}
	fixture, err := os.Open(src)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = fixture.Close() })
	stat, err := fixture.Stat()
	if err != nil {
		t.Fatal(err)
	}
	archive, err := OpenArchive(fixture, stat.Size())
	if err != nil {
		t.Fatal(err)
	}
	doc, err := OpenDocument(t.Context(), archive)
	if err != nil {
		t.Fatal(err)
	}
	owner := ID{Session: 9, Local: 1466}
	source := ID{Session: 9, Local: 1462}
	path := owner.String() + "/" + source.String()
	original := bytes.Clone(doc.records[doc.nodes[source].recordIndex])
	before, err := doc.occurrenceAppearanceTarget(t.Context(), owner, path)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(before.Edits, func(edit InstanceEdit) bool { return edit.TextMetrics != nil }) {
		t.Fatal("原稿缺少放置字形缓存")
	}
	content := "Go 改写"
	if err := doc.SetOccurrenceContent(t.Context(), path, OccurrenceContentChange{Text: &content}); err != nil {
		t.Fatal(err)
	}
	reopened := reopenOccurrenceTest(t, doc)
	got, err := reopened.occurrenceAppearanceTarget(t.Context(), owner, path)
	if err != nil {
		t.Fatal(err)
	}
	if got.OccurrenceCharacters() != content || !got.Layer.Visible || !bytes.Equal(original, reopened.records[reopened.nodes[source].recordIndex]) {
		t.Fatal("实例字面量、可见性或源记录发生意外变化")
	}
	var cleared bool
	for _, edit := range got.Edits {
		if edit.TextMetrics != nil {
			t.Fatal("重新打开后放置实例仍携带旧字形缓存")
		}
		bindings, err := edit.PropertyVariableEntries()
		if err != nil {
			t.Fatal(err)
		}
		value, written := bindings["TEXT_DATA"]
		cleared = cleared || written && value == nil
	}
	if !cleared {
		t.Fatal("放置文字的变量绑定未被清除")
	}
}
