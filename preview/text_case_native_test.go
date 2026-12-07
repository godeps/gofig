//go:build gofig_native && cgo

package preview

import (
	"bytes"
	"testing"

	figcodec "github.com/godeps/gofig/codec"
	figrender "github.com/godeps/gofig/render"
)

func TestNativeMaterialTextCaseSurvivesReopen(t *testing.T) {
	ctx := t.Context()
	doc := openEffectFixture(t, "material3")
	id := figcodec.ID{Session: 53379, Local: 35533}
	source, found := doc.Node(id)
	if !found || source.Kind != "TEXT" || source.TextFormat.Case == "ORIGINAL" {
		t.Fatalf("真实设计稿的文字大小写样例已经改变: %q", source.TextFormat.Case)
	}
	renderer := cornerTestRenderer(t)
	render := func(d *figcodec.Document, shown string) []byte {
		t.Helper()
		node, _ := d.Node(id)
		world, _ := d.WorldTransform(id)
		view := Viewport{Bounds: figcodec.Bounds{X: world[2] - 2, Y: world[5] - 2, Width: node.Width + 4, Height: node.Height + 4}, Width: 320, Height: 96}
		frame, err := Frame(ctx, d, id, view)
		if err != nil {
			t.Fatal(err)
		}
		for _, draw := range frame.Draws {
			if draw.Op == figrender.Text && draw.Characters == shown {
				png, err := renderer.PNG(ctx, frame)
				if err != nil {
					t.Fatal(err)
				}
				return png
			}
		}
		t.Fatalf("未按真实源字符排版为 %q", shown)
		return nil
	}
	const literal = "MiXeD BOX"
	if err := doc.SetText(ctx, id, literal); err != nil {
		t.Fatal(err)
	}
	changeCase := func(mode string) {
		t.Helper()
		node, _ := doc.Node(id)
		effective, err := figcodec.NewStyleResolver(doc).TextNode(ctx, node)
		if err != nil {
			t.Fatal(err)
		}
		format := effective.TextFormat
		format.Case = mode
		if err := doc.SetTextFormat(ctx, id, format); err != nil {
			t.Fatal(err)
		}
	}
	changeCase("UPPER")
	upper := render(doc, "MIXED BOX")
	changeCase("LOWER")
	lower := render(doc, "mixed box")
	if bytes.Equal(upper, lower) {
		t.Fatal("真实图层大小写编辑没有改变像素")
	}
	reopened := reopenEffectFixture(t, doc)
	stored, _ := reopened.Node(id)
	if stored.Text != literal || stored.TextFormat.Case != "LOWER" || !bytes.Equal(lower, render(reopened, "mixed box")) {
		t.Fatal("重开后丢失原文、大小写设置或像素")
	}
}
