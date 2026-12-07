//go:build gofig_native && cgo

package preview

import (
	"bytes"
	"image/png"
	"testing"

	figcodec "github.com/godeps/gofig/codec"
	figrender "github.com/godeps/gofig/render"
)

func TestMaterialSavedGlyphUnderlineEdit(t *testing.T) {
	ctx := t.Context()
	doc := openEffectFixture(t, "material3")
	id := figcodec.ID{Session: 52040, Local: 21483}
	viewport := effectViewport(t, doc, id)
	viewport.Width *= 2
	viewport.Height *= 2
	renderer := cornerTestRenderer(t)
	glyphs, rects, err := doc.SavedGlyphDrawing(ctx, id)
	if err != nil || len(glyphs) == 0 || len(rects) == 0 {
		t.Fatalf("真实稿缺少已保存的字形和下划线: 字形 %d，矩形 %d，%v", len(glyphs), len(rects), err)
	}
	paint := func(d *figcodec.Document) ([]byte, figrender.Frame) {
		t.Helper()
		frame, err := Frame(ctx, d, id, viewport)
		if err != nil {
			t.Fatal(err)
		}
		data, err := renderer.PNG(ctx, frame)
		if err != nil {
			t.Fatal(err)
		}
		return data, frame
	}
	// 此段原文字位于库中默认隐藏的主组件，先确认选择行为，再显式显示它以校验颜色。
	hiddenMaster := figcodec.ID{Session: 52040, Local: 21485}
	master, ok := doc.Node(hiddenMaster)
	if _, hidden := paint(doc); !ok || master.Visible || len(hidden.Draws) != 0 {
		t.Fatal("隐藏的 Material 主组件仍有绘制")
	}
	show := true
	if err := doc.SetGeometry(ctx, hiddenMaster, figcodec.GeometryChange{Visible: &show}); err != nil {
		t.Fatal(err)
	}
	before, _ := paint(doc)
	if err := doc.SetSolidFill(ctx, id, figcodec.Color{R: 1, A: 1}); err != nil {
		t.Fatal(err)
	}
	after, frame := paint(doc)
	if bytes.Equal(before, after) {
		t.Fatal("下划线文字填充编辑没有改变像素")
	}
	// 从完整绘制中只拿掉真实源矩形，确认原稿中的断线片段有独立可见覆盖。
	without := frame
	without.Draws = nil
	count := 0
	for _, draw := range frame.Draws {
		if draw.Op == figrender.Rectangle && draw.ARGB == 0xffff0000 {
			count++
			continue
		}
		without.Draws = append(without.Draws, draw)
	}
	if count != len(rects) {
		t.Fatalf("预览绘制了 %d 个装饰片段，原稿为 %d", count, len(rects))
	}
	data, err := renderer.PNG(ctx, without)
	if err != nil {
		t.Fatal(err)
	}
	withImage, err := png.Decode(bytes.NewReader(after))
	if err != nil {
		t.Fatal(err)
	}
	withoutImage, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	var visible int
	for y := 0; y < withImage.Bounds().Dy(); y++ {
		for x := 0; x < withImage.Bounds().Dx(); x++ {
			r, g, b, _ := withImage.At(x, y).RGBA()
			_, g0, b0, _ := withoutImage.At(x, y).RGBA()
			if r > 60000 && g+3000 < g0 && b+3000 < b0 {
				visible++
			}
		}
	}
	if visible < 20 {
		t.Fatalf("源装饰只改变 %d 个可见红色像素", visible)
	}
	reopened := reopenEffectFixture(t, doc)
	if restored, _ := paint(reopened); !bytes.Equal(after, restored) {
		t.Fatal("重开后字形或下划线改变")
	}
	if err := reopened.SetText(ctx, id, "New text"); err != nil {
		t.Fatal(err)
	}
	updated, stale, err := reopened.SavedGlyphDrawing(ctx, id)
	if err != nil || len(updated) != 0 || len(stale) != 0 {
		t.Fatalf("文字编辑留下过期的字形或装饰: %v", err)
	}
}
