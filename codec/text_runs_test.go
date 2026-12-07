package codec

import (
	"reflect"
	"strings"
	"testing"
)

func TestTextRunPaintsAdmitsComplexLayerFillWithSolidOverride(t *testing.T) {
	doc, err := NewDocument(t.Context(), "文字颜料")
	if err != nil {
		t.Fatal(err)
	}
	gradient := Paint{
		Kind: "GRADIENT_LINEAR", Visible: true, Opacity: 1,
		Gradient: &Gradient{Stops: []ColorStop{
			{Position: 0, Color: Color{R: 1, A: 1}},
			{Position: 1, Color: Color{B: 1, A: 1}},
		}},
	}
	image := Paint{Kind: "IMAGE", Visible: true, Opacity: 1, ImageHash: "01", ImageMode: "FILL"}
	override := Paint{Kind: "SOLID", Visible: true, Opacity: 1, Color: Color{G: 1, A: 1}}
	styles := map[uint32]TextRunStyle{
		0: {},
		1: {Fills: []Paint{override}},
	}

	paints, err := NewStyleResolver(doc).TextRunPaints(t.Context(), doc.Pages()[0], styles, []Paint{gradient, image}, nil, nil)
	if err != nil {
		t.Fatalf("有效的文字渐变和图片填充被拒绝: %v", err)
	}
	if paints[0].Kind != gradient.Kind || paints[1] != override {
		t.Fatalf("继承或覆盖颜料丢失: %+v", paints)
	}
}

func TestTextStyleReplacementUTF16(t *testing.T) {
	toIDs := func(input ...uint32) []any {
		ids := make([]any, 0, len(input))
		for _, id := range input {
			ids = append(ids, id)
		}
		return ids
	}
	for _, tc := range []struct {
		name, before, after string
		ids, want           []any
	}{
		{"替换区间内的代理对", "A😀BC", "A😃字BC", toIDs(1, 2, 2, 3, 4), toIDs(1, 2, 2, 2, 3, 4)},
		{"代理对低位相同时仍替换整字符", "A😀B", "A🨀B", toIDs(1, 2, 2, 3), toIDs(1, 2, 2, 3)},
		{"区间边界插入继承左侧", "AB", "A😀B", toIDs(1, 2), toIDs(1, 1, 1, 2)},
		{"开头插入继承首字符", "AB", "éAB", toIDs(1, 2), toIDs(1, 1, 2)},
		{"删除时保留共同后缀", "A😀BC", "ABC", toIDs(1, 2, 2, 3, 4), toIDs(1, 3, 4)},
		{"未写入的尾部仍继承基础外观", "ABCD", "A😀BCD", toIDs(1, 2), toIDs(1, 1, 1, 2)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := replaceTextStyleIDs(tc.before, tc.after, tc.ids)
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("样式编号为 %v，期望 %v", got, tc.want)
			}
		})
	}
}

func TestMaterialRichTextSourceRanges(t *testing.T) {
	ctx := t.Context()
	doc, err := OpenDocument(ctx, openFixture(t, "material3"))
	if err != nil {
		t.Fatal(err)
	}
	id := ID{Session: 54727, Local: 23655}
	node, found := doc.Node(id)
	if !found || node.Width != 655 || node.Height != 288 {
		t.Fatalf("原稿文字边界变化: %+v", node)
	}
	source, derived, err := doc.TextData(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	resolver := NewStyleResolver(doc)
	ranges, styles, err := resolver.NativeTextRuns(ctx, node, source, derived, nil)
	want := []TextStyleRange{{0, 16, 24}, {16, 268, 0}, {268, 291, 25}, {291, 389, 0}}
	if err != nil || !reflect.DeepEqual(ranges, want) {
		t.Fatalf("源样式区间 = %v，期望 %v，错误 %v", ranges, want, err)
	}
	if styles[24].Weight != 600 || styles[24].Node.FontFamily != "Roboto" || styles[25].Weight != 400 {
		t.Fatalf("Roboto 字形粗细不符: %d / %d", styles[24].Weight, styles[25].Weight)
	}
	glyphs, rects, err := doc.DecodeSavedTextDrawing(ctx, node.Text, source, derived)
	wantRects := []TextDecorationRect{
		{Bounds: Bounds{X: 0, Y: 26.34375, Width: 187.96875, Height: 1.171875}, StyleID: 24},
		{Bounds: Bounds{X: 106.2421875, Y: 218.34375, Width: 256.546875, Height: 1.171875}, StyleID: 25},
	}
	if err != nil || len(glyphs) != 383 || !reflect.DeepEqual(rects, wantRects) {
		t.Fatalf("源字形或装饰不符: %d / %v / %v", len(glyphs), rects, err)
	}
	glyphStyles, err := SavedGlyphStyles(ranges, styles, glyphs, rects)
	if err != nil || len(glyphStyles) != 383 || glyphStyles[0] != 24 || glyphStyles[382] != 0 {
		t.Fatalf("字形与原文的关联无效: %v", err)
	}
	newText := strings.Replace(node.Text, "Symbols", "Icon🚀", 1)
	if err := doc.SetText(ctx, id, newText); err != nil {
		t.Fatal(err)
	}
	updated, metrics, err := doc.TextData(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if updated["characters"] != newText || metrics["glyphs"] != nil || metrics["decorations"] != nil ||
		!reflect.DeepEqual(derived["fontMetaData"], metrics["fontMetaData"]) ||
		!reflect.DeepEqual(source["styleOverrideTable"], updated["styleOverrideTable"]) {
		t.Fatal("文字编辑没有保留源样式表和字体元数据，或留下过期的绘制记录")
	}
	for i := range want {
		want[i].End--
		if i > 0 {
			want[i].Start--
		}
	}
	if got := TextStyleRanges(newText, updated); !reflect.DeepEqual(want, got) {
		t.Fatalf("编辑后 UTF-16 样式区间 = %v，期望 %v", got, want)
	}
}

func TestMaterialRichTextSharedStylesAndBaseDecoration(t *testing.T) {
	ctx := t.Context()
	doc, err := OpenDocument(ctx, openFixture(t, "material3"))
	if err != nil {
		t.Fatal(err)
	}
	resolver := NewStyleResolver(doc)
	check := func(id ID) (map[uint32]TextRunStyle, []TextDecorationRect) {
		t.Helper()
		node, found := doc.Node(id)
		if !found {
			t.Fatalf("源图层 %s 不存在", id)
		}
		node, err := resolver.TextNode(ctx, node)
		if err != nil {
			t.Fatal(err)
		}
		source, derived, err := doc.TextData(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if err := doc.CheckNativeTextRuns(ctx, node, source, derived); err != nil {
			t.Fatal(err)
		}
		ranges, styles, err := resolver.NativeTextRuns(ctx, node, source, derived, nil)
		if err != nil {
			t.Fatal(err)
		}
		glyphs, rects, err := doc.DecodeSavedTextDrawing(ctx, node.Text, source, derived)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := SavedGlyphStyles(ranges, styles, glyphs, rects); err != nil {
			t.Fatal(err)
		}
		return styles, rects
	}
	styles, rects := check(ID{Session: 58956, Local: 9362})
	if len(rects) != 8 || styles[55].Node.FontSize != 24 || styles[55].Weight != 400 ||
		styles[57].Weight != 500 || styles[57].Node.TextFormat.Decoration != "UNDERLINE" {
		t.Fatalf("共享排版样式、链接样式或保存的装饰不符: %v", rects)
	}
	styles, rects = check(ID{Session: 54727, Local: 23677})
	if len(rects) != 1 || rects[0].StyleID != 0 || styles[4].Node.TextFormat.Decoration != "UNDERLINE" {
		t.Fatalf("Figma 合并到样式 0 的整行下划线没有保留: %v", rects)
	}
}
