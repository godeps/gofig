package preview

import (
	"bytes"
	figcodec "github.com/godeps/gofig/codec"
	figrender "github.com/godeps/gofig/render"
	"maps"
	"math"
	"slices"
	"strings"
	"testing"
)

func TestMaterialDateYearPreservesPlacedGlyphOrder(t *testing.T) {
	ctx := t.Context()
	doc := openEffectFixture(t, "material3")
	root := figcodec.ID{Session: 51954, Local: 18227}
	label := figcodec.ID{Session: 51954, Local: 18922}
	var o figcodec.InstanceOccurrence
	if err := doc.WalkInstance(ctx, root, func(child figcodec.InstanceOccurrence, children func() error) error {
		if child.Layer.ID == label {
			o = child
		}
		return children()
	}); err != nil {
		t.Fatal(err)
	}
	source, masterMetrics, err := doc.TextData(ctx, label)
	if err != nil {
		t.Fatal(err)
	}
	if source["characters"] != "2025" || o.Layer.Text != "2021" || len(o.Edits) != 2 || o.Edits[0].Typography["textBidiVersion"] != uint32(1) {
		t.Fatal("原稿的年份、版本或覆盖层级改变")
	}
	glyphs, _, err := doc.DecodePlacedTextDrawing(ctx, o.Layer.Text, o.Edits[1].TextMetrics)
	master, _, masterErr := doc.DecodePlacedTextDrawing(ctx, "2025", masterMetrics)
	if err != nil || masterErr != nil || len(glyphs) != 4 || len(master) != 4 || bytes.Equal(glyphs[3].Commands, master[3].Commands) {
		t.Fatalf("放置必须有不同于主层 2025 的末字形：%v / %v", err, masterErr)
	}
	draw := func(placed figcodec.InstanceOccurrence) ([]figrender.Draw, error) {
		b := frameBuilder{doc: doc, styles: figcodec.NewStyleResolver(doc)}
		_, err := b.drawOccurrenceText(ctx, placed.Layer, [6]float32{1, 0, 0, 0, 1, 0}, source, defaultTextFills(nil), placed, nil, false)
		return b.frame.Draws, err
	}
	draws, err := draw(o)
	if err != nil || len(draws) != 4 {
		t.Fatalf("年份绘制 %d / %v", len(draws), err)
	}
	for i, g := range glyphs {
		if draws[i].Op != figrender.Path || draws[i].Transform[2] != g.X || !bytes.Equal(draws[i].Encoded, g.Commands) {
			t.Fatalf("第 %d 个字形的原始轮廓或视觉位置不同", i)
		}
	}
	b := frameBuilder{doc: doc}
	for _, version := range []uint32{1, 2} {
		yes, err := matchesSourceTextVersions(ctx, b.doc, label, map[string]any{"textBidiVersion": version})
		if err != nil || yes != (version == 1) {
			t.Fatalf("主层不能借用版本 %d 的不匹配字形：%v / %v", version, yes, err)
		}
	}
	// 一个同样有四个 UTF-16 单元的 RTL 新值不能复用四个已保存的年份字形。
	rtl := o
	rtl.Layer.Text = "שלום"
	rtl.Layer.TextFormat.Direction = "RTL"
	rtl.TextChanged = true
	rtl.PropertyTextData = map[string]any{"characters": rtl.Layer.Text, "lines": []any{map[string]any{"sourceDirectionality": "RTL"}}}
	if got, err := draw(rtl); err == nil || len(got) != 0 || !strings.Contains(err.Error(), "derivedTextData") {
		t.Fatalf("变化后的 RTL 字符复用了旧年份字形：%d / %v", len(got), err)
	}
	unknown := o
	unknown.Edits = slices.Clone(o.Edits)
	unknown.Edits[0].Typography = maps.Clone(o.Edits[0].Typography)
	unknown.Edits[0].Typography["textBidiVersion"] = uint32(2)
	if got, err := draw(unknown); err == nil || len(got) != 0 || !strings.Contains(err.Error(), "textBidiVersion") {
		t.Fatalf("未知排版版本未给出字段诊断：%d / %v", len(got), err)
	}
}

func TestDateDetachedAMUsesItsSourceGlyphs(t *testing.T) {
	ctx := t.Context()
	doc := openEffectFixture(t, "material3")
	id := figcodec.ID{Session: 52949, Local: 27994}
	o := materialTextOccurrence(t, doc, id, "52949:27994/52949:28179")
	src, metrics, err := doc.TextData(ctx, o.Layer.ID)
	if err != nil {
		t.Fatal(err)
	}
	glyphs, _, err := doc.DecodePlacedTextDrawing(ctx, "AM", metrics)
	if err != nil || len(glyphs) != 2 {
		t.Fatalf("原稿 AM 字形: %v", err)
	}
	draw := func(o figcodec.InstanceOccurrence) ([]figrender.Draw, error) {
		view := NewLayoutView(doc, nil)
		b := frameBuilder{doc: doc, styles: view.styles, layout: view}
		_, e := b.drawOccurrenceText(ctx, o.Layer, [6]float32{1, 0, 0, 0, 1, 0}, src, defaultTextFills(nil), o, nil, false)
		return b.frame.Draws, e
	}
	got, err := draw(o)
	if err != nil || len(got) != 2 {
		t.Fatalf("原稿实例 %s 未绘出 AM: %d/%v", id, len(got), err)
	}
	for i, g := range glyphs {
		if !bytes.Equal(got[i].Encoded, g.Commands) || got[i].Transform[2] != g.X || got[i].Transform[5] != float32(math.Floor(float64(g.Y)+0.5)) {
			t.Fatalf("字形 %d 与原始位置或路径不符: (%g,%g) 预期 (%g,%g), 路径相同 %t", i, got[i].Transform[2], got[i].Transform[5], g.X, g.Y, bytes.Equal(got[i].Encoded, g.Commands))
		}
	}
	secondRoot := figcodec.ID{Session: 52949, Local: 28063}
	second := materialTextOccurrence(t, doc, secondRoot, "52949:28063/52949:28136")
	if len(second.Edits) != 2 || second.Edits[1].Transform == nil {
		t.Fatal("第二个 AM 应有独立的平移记录")
	}
	if err := NewLayoutView(doc, nil).CheckInstanceDrawing(ctx, secondRoot); err != nil {
		t.Fatal(err)
	}
	changed := o
	changed.Edits = slices.Clone(o.Edits)
	changed.Edits[0].Typography = maps.Clone(o.Edits[0].Typography)
	changed.Edits[0].Typography["fontSize"] = float32(19)
	if _, err := draw(changed); err == nil {
		t.Fatal("改变字号后误用了旧字形")
	}
	changed = o
	changed.Edits = slices.Clone(o.Edits)
	changed.Edits[0].FontFeatures = append(slices.Clone(o.Edits[0].FontFeatures), figcodec.FontFeature{Tag: "SMCP", Enabled: true})
	if _, err := draw(changed); err == nil {
		t.Fatal("启用小型大写后误用了旧字形")
	}
}
