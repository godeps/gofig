package codec

import (
	"bytes"
	"testing"
)

func TestSharedTextStylePersistsUntilDecorationIsOverridden(t *testing.T) {
	ctx := t.Context()
	doc, err := NewDocument(ctx, "样式编辑")
	if err != nil {
		t.Fatal(err)
	}
	spec := LayerSpec{Parent: doc.Pages()[0], Kind: "TEXT", Name: "标题", Bounds: Bounds{Width: 160, Height: 36},
		Text: "Title", FontFamily: "Inter", FontStyle: "Regular", FontSize: 17}
	id, err := doc.AddLayer(ctx, spec)
	if err != nil {
		t.Fatal(err)
	}
	spec.FontFamily, spec.FontStyle, spec.FontSize = "Roboto", "Bold", 24
	definition, err := doc.AddLayer(ctx, spec)
	if err != nil {
		t.Fatal(err)
	}
	if err := doc.patchFields(ctx, doc.nodes[definition], map[string]any{"styleType": "TEXT", "textDecoration": "UNDERLINE",
		"lineHeight": map[string]any{"units": "PIXELS", "value": float32(30)}}); err != nil {
		t.Fatal(err)
	}
	if err := doc.patchFields(ctx, doc.nodes[id], map[string]any{"styleIdForText": map[string]any{"guid": encodeID(definition)}}); err != nil {
		t.Fatal(err)
	}
	reopen := func() {
		t.Helper()
		var saved bytes.Buffer
		if err := doc.Write(ctx, &saved); err != nil {
			t.Fatal(err)
		}
		archive, err := OpenArchive(bytes.NewReader(saved.Bytes()), int64(saved.Len()))
		if err != nil {
			t.Fatal(err)
		}
		doc, err = OpenDocument(ctx, archive)
		if err != nil {
			t.Fatal(err)
		}
	}
	reopen()
	if err := doc.SetText(ctx, id, "Edited title"); err != nil {
		t.Fatal(err)
	}
	raw, _ := doc.Node(id)
	styled, err := NewStyleResolver(doc).TextNode(ctx, raw)
	if err != nil || raw.FontFamily != "Inter" || styled.FontFamily != "Roboto" || styled.FontSize != 24 || styled.Text != "Edited title" {
		t.Fatalf("文字修改未保留外观和原始引用: %+v %v", styled, err)
	}
	format := styled.TextFormat
	format.Horizontal = "CENTER"
	if err := doc.SetTextFormat(ctx, id, format); err != nil {
		t.Fatal(err)
	}
	reopen()
	resolver := NewStyleResolver(doc)
	style, err := resolver.TextStyle(ctx, id)
	if err != nil || style.Node.ID != definition {
		t.Fatalf("对齐调整改变了共享文字样式: %+v %v", style, err)
	}
	format.Case = "UPPER"
	if err := doc.SetTextFormat(ctx, id, format); err != nil {
		t.Fatal(err)
	}
	reopen()
	caseChanged, _ := doc.Node(id)
	if caseChanged.TextFormat.Decoration != "UNDERLINE" || caseChanged.TextFormat.Case != "UPPER" {
		t.Fatalf("修改共享样式的大小写后丢失原装饰: %+v", caseChanged.TextFormat)
	}
	format.Decoration = "NONE"
	if err := doc.SetTextFormat(ctx, id, format); err != nil {
		t.Fatal(err)
	}
	reopen()
	style, err = NewStyleResolver(doc).TextStyle(ctx, id)
	local, _ := doc.Node(id)
	unchanged, _ := doc.Node(definition)
	if err != nil || style.Kind != "" || local.TextFormat != format || local.FontFamily != "Roboto" ||
		local.FontSize != 24 || local.LineHeight.Pixels(local.FontSize) != 30 || unchanged.TextFormat.Decoration != "UNDERLINE" {
		t.Fatalf("装饰覆盖未保留共享字体、行高或未修改的样式定义: %+v %+v %v", local, unchanged, err)
	}
}

func TestRecoloringSharedFillAndStrokeKeepsTheLibraryDefinition(t *testing.T) {
	ctx := t.Context()
	doc, err := NewDocument(ctx, "共享颜料")
	if err != nil {
		t.Fatal(err)
	}
	local := Color{R: 1, A: 1}
	shared := Color{B: 1, A: .5}
	spec := LayerSpec{Parent: doc.Pages()[0], Kind: "RECTANGLE", Name: "色块", Bounds: Bounds{Width: 60, Height: 60}, Solid: &local}
	id, err := doc.AddLayer(ctx, spec)
	if err != nil {
		t.Fatal(err)
	}
	spec.Solid = &shared
	definition, err := doc.AddLayer(ctx, spec)
	if err != nil {
		t.Fatal(err)
	}
	if err := doc.patchFields(ctx, doc.nodes[definition], map[string]any{"styleType": "FILL"}); err != nil {
		t.Fatal(err)
	}
	ref := map[string]any{"guid": encodeID(definition)}
	if err := doc.patchFields(ctx, doc.nodes[id], map[string]any{"styleIdForFill": ref, "styleIdForStrokeFill": ref}); err != nil {
		t.Fatal(err)
	}
	resolver := NewStyleResolver(doc)
	checkPaint := func(r *StyleResolver, layer ID, strokes bool, expected Color) {
		t.Helper()
		paints, err := r.Paints(ctx, layer, strokes)
		if err != nil || len(paints) != 1 || paints[0].Color != expected {
			t.Fatalf("图层 %s 的共享颜色不符: %+v %v", layer, paints, err)
		}
	}
	checkPaint(resolver, id, false, shared)
	checkPaint(resolver, id, true, shared)
	changed := Color{G: 1, A: .5}
	counts, err := resolver.ReplaceSolidColors(ctx, id, map[[3]byte]Color{RGBKey(shared): {G: 1, A: 1}})
	if err != nil || counts[RGBKey(shared)] != (PaintCount{Fills: 1, Strokes: 1}) {
		t.Fatalf("替换未找到有效的共享填充和描边: %v %v", counts, err)
	}
	var saved bytes.Buffer
	if err := doc.Write(ctx, &saved); err != nil {
		t.Fatal(err)
	}
	archive, err := OpenArchive(bytes.NewReader(saved.Bytes()), int64(saved.Len()))
	if err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenDocument(ctx, archive)
	if err != nil {
		t.Fatal(err)
	}
	resolver = NewStyleResolver(reopened)
	checkPaint(resolver, id, false, changed)
	checkPaint(resolver, id, true, changed)
	checkPaint(resolver, definition, false, shared)
}
