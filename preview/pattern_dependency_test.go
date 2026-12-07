package preview

import (
	"strings"
	"testing"

	"github.com/godeps/gofig/codec"
	"github.com/godeps/gofig/render"
)

func TestCyclicPatternUsesTheRepeatedSourceColor(t *testing.T) {
	ctx := t.Context()
	doc, err := codec.NewDocument(ctx, "图案循环")
	if err != nil {
		t.Fatal(err)
	}
	box := codec.Bounds{Width: 12, Height: 10}
	root, err := doc.AddLayer(ctx, codec.LayerSpec{Kind: "FRAME", Parent: doc.Pages()[0], Bounds: box})
	if err != nil {
		t.Fatal(err)
	}
	add := func(source codec.ID, color codec.Color) codec.ID {
		t.Helper()
		id, err := doc.AddLayer(ctx, codec.LayerSpec{Kind: "RECTANGLE", Parent: root, Bounds: box,
			Visual: codec.LayerVisual{Fills: []codec.LayerPaint{{Paint: codec.Paint{Kind: "PATTERN", Color: color, Opacity: 1, Visible: true, PatternSource: &source}}}}})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	red, blue := codec.Color{R: 1, A: 1}, codec.Color{B: 1, A: 1}
	// 原生文件的普通图层顺序分配 ID，前向引用使两个真实记录成环。
	expectedB := codec.ID{Session: root.Session, Local: root.Local + 2}
	a := add(expectedB, red)
	b := add(a, blue)
	if b != expectedB {
		t.Fatalf("构造的原始引用没有指向第二层: %s / %s", b, expectedB)
	}
	frame, err := Frame(ctx, doc, a, Viewport{Bounds: box, Width: 12, Height: 10})
	if err != nil {
		t.Fatal(err)
	}
	draws := frame.Draws
	for i := 0; i < 2; i++ {
		if len(draws) != 1 || draws[0].Pattern == nil {
			t.Fatalf("第 %d 层缺少源矢量图块: %+v", i, draws)
		}
		draws = draws[0].Pattern.Draws
	}
	if len(draws) != 1 || draws[0].Pattern != nil || draws[0].Op != render.Rectangle || draws[0].ARGB != 0xffff0000 {
		t.Fatalf("循环边应采用其引用颜料的回退色: %+v", draws)
	}
	// 长的无环记录链须在建图时被界定，避免到渲染器才发现递归过深。
	last := a
	for range 34 {
		last = add(last, blue)
	}
	_, err = Frame(ctx, doc, last, Viewport{Bounds: box, Width: 12, Height: 10})
	if err == nil || !strings.Contains(err.Error(), "引用层数超限") {
		t.Fatalf("深层图案的返回值 %v", err)
	}
}
