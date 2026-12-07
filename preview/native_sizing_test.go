//go:build gofig_native && cgo

package preview

import (
	"github.com/godeps/gofig/internal/testfixture"

	"bytes"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	figcodec "github.com/godeps/gofig/codec"
	figrender "github.com/godeps/gofig/render"
)

func TestRealSourceSizingRendersAfterFIGRoundTrip(t *testing.T) {
	font := os.Getenv("GOFIG_TEST_FONT")
	if font == "" {
		t.Skip("设置 GOFIG_TEST_FONT 以运行原生像素测试")
	}
	renderer, err := figrender.NewRenderer([]string{font})
	if err != nil {
		t.Fatal(err)
	}
	defer renderer.Close()
	ctx := t.Context()

	t.Run("Gold Legend Indicator", func(t *testing.T) {
		doc := openSizingFixture(t, "gold-preview.fig")
		occurrence := sizingID(t, "1:269")
		original, _ := doc.Node(occurrence)
		if original.TargetAspectRatio == nil || *original.TargetAspectRatio != (figcodec.AspectRatioTarget{X: 46, Y: 46}) ||
			original.Width != 44 || original.Height != 44 {
			t.Fatal("Gold 实例应保留源锁和独立的放置尺寸")
		}
		request := float32(55)
		if err := doc.Resize(ctx, occurrence, figcodec.GeometryChange{Width: &request}, true, nil); err == nil || !strings.Contains(err.Error(), "重排组件") {
			t.Fatalf("缺少自动布局实例重排门禁: %v", err)
		}
		unchanged, _ := doc.Node(occurrence)
		if unchanged.Width != 44 || unchanged.Height != 44 || *unchanged.TargetAspectRatio != *original.TargetAspectRatio {
			t.Fatal("实例重排被拒绝后仍修改了尺寸或宽高比")
		}
		id, parent, sibling := sizingID(t, "1:2109"), sizingID(t, "1:2108"), sizingID(t, "1:2110")
		before, _ := doc.Node(id)
		oldSibling, _ := doc.Node(sibling)
		if before.TargetAspectRatio == nil || *before.TargetAspectRatio != (figcodec.AspectRatioTarget{X: 8, Y: 8}) || oldSibling.Transform[2] != 18 {
			t.Fatal("Gold 原稿的 Legend Indicator 或兄弟位置不同")
		}
		viewport := sizingViewport(t, doc, parent, 90, 24)
		initial := renderSizingFixture(t, renderer, doc, viewport, id, sibling)
		width, height := float32(16), float32(8)
		if err := doc.Resize(ctx, id, figcodec.GeometryChange{Width: &width, Height: &height}, false, nil); err != nil {
			t.Fatal(err)
		}
		doc = saveSizingFixture(t, doc)
		layer, _ := doc.Node(id)
		peer, _ := doc.Node(sibling)
		if layer.Width != 16 || layer.Height != 8 || *layer.TargetAspectRatio != (figcodec.AspectRatioTarget{X: 16, Y: 8}) || peer.Transform[2] != 26 {
			t.Fatalf("Gold 重开后的尺寸、比例和兄弟布局有误: %+v / %+v", layer, peer)
		}
		after := renderSizingFixture(t, renderer, doc, viewport, id, sibling)
		assertSizingPixelChanged(t, initial, after, 12, 12)
	})

	t.Run("Material Badge and Bluetooth", func(t *testing.T) {
		doc := openSizingFixture(t, "material3.fig")
		id, parent, sibling := sizingID(t, "51592:4777"), sizingID(t, "51592:4775"), sizingID(t, "51592:4776")
		badge, _ := doc.Node(id)
		limits := badge.SizeLimits
		if limits.MinWidth == nil || *limits.MinWidth != 16 || limits.MaxWidth == nil || *limits.MaxWidth != 34 || limits.MaxHeight != nil {
			t.Fatal("Material Badge 的真实宽度限制或 +Inf 高度哨兵不同")
		}
		badgeView := sizingViewport(t, doc, parent, 80, 82)
		initialBadge := renderSizingFixture(t, renderer, doc, badgeView, parent)
		width, height := float32(1), float32(16)
		if err := doc.Resize(ctx, id, figcodec.GeometryChange{Width: &width, Height: &height}, false, nil); err != nil {
			t.Fatal(err)
		}
		badge, _ = doc.Node(id)
		if badge.Width != 16 {
			t.Fatalf("Material Badge 未应用原稿最小宽度: %g", badge.Width)
		}
		width = 70
		if err := doc.Resize(ctx, id, figcodec.GeometryChange{Width: &width, Height: &height}, false, nil); err != nil {
			t.Fatal(err)
		}

		iconID := sizingID(t, "58001:59485")
		icon, _ := doc.Node(iconID)
		if icon.TargetAspectRatio == nil || *icon.TargetAspectRatio != (figcodec.AspectRatioTarget{X: 12.7, Y: 20}) {
			t.Fatal("Material 蓝牙原稿缺少矢量宽高比")
		}
		iconView := sizingViewport(t, doc, iconID, 52, 52)
		initialIcon := renderSizingFixture(t, renderer, doc, iconView, iconID)
		height = 40
		if err := doc.Resize(ctx, iconID, figcodec.GeometryChange{Height: &height}, true, nil); err != nil {
			t.Fatal(err)
		}
		doc = saveSizingFixture(t, doc)
		badge, _ = doc.Node(id)
		peer, _ := doc.Node(sibling)
		root, _ := doc.Node(parent)
		icon, _ = doc.Node(iconID)
		if badge.Width != 34 || badge.Height != 16 || peer.Transform[2] != 34 || root.Width != 74 || badge.SizeLimits.MaxHeight != nil {
			t.Fatalf("Material 重开后的上限、内容适应宽度或兄弟位置有误: %+v / %+v", badge, peer)
		}
		if icon.Width != 25.4 || icon.Height != 40 || *icon.TargetAspectRatio != (figcodec.AspectRatioTarget{X: 12.7, Y: 20}) {
			t.Fatalf("Material 图标重开后的尺寸或锁有误: %+v", icon)
		}
		afterBadge := renderSizingFixture(t, renderer, doc, badgeView, parent)
		beforePixel := color.RGBAModel.Convert(initialBadge.At(48, 54))
		afterPixel := color.RGBAModel.Convert(afterBadge.At(48, 54))
		if beforePixel != (color.RGBA{20, 18, 24, 255}) || afterPixel != (color.RGBA{242, 184, 181, 255}) {
			t.Fatalf("Material Badge 未将新边缘绘制在原底色之上: %v → %v", beforePixel, afterPixel)
		}
		afterIcon := renderSizingFixture(t, renderer, doc, iconView, iconID)
		if sizingInk(afterIcon) <= 2*sizingInk(initialIcon) {
			t.Fatal("原始矢量轮廓的原生墨迹面积未随两个轴增长")
		}
	})
}

func TestSourceSizingYogaFillHugAndZeroMaximum(t *testing.T) {
	font := os.Getenv("GOFIG_TEST_FONT")
	if font == "" {
		t.Skip("设置 GOFIG_TEST_FONT 以运行原生像素测试")
	}
	renderer, err := figrender.NewRenderer([]string{font})
	if err != nil {
		t.Fatal(err)
	}
	defer renderer.Close()
	ctx := t.Context()
	doc, err := figcodec.NewDocument(ctx, "尺寸")
	if err != nil {
		t.Fatal(err)
	}
	add := func(parent figcodec.ID, kind string, w, h float32, solid *figcodec.Color) figcodec.ID {
		t.Helper()
		id, err := doc.AddLayer(ctx, figcodec.LayerSpec{
			Parent: parent, Kind: kind, Bounds: figcodec.Bounds{Width: w, Height: h}, Solid: solid,
		})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	root := add(doc.Pages()[0], "FRAME", 90, 20, nil)
	locked := add(root, "RECTANGLE", 80, 40, &figcodec.Color{R: 1, A: 1})
	sibling := add(root, "RECTANGLE", 20, 20, &figcodec.Color{B: 1, A: 1})
	zeroWidth := add(root, "RECTANGLE", 16, 18, &figcodec.Color{G: 1, A: 1})
	if err := doc.SetStackLayout(ctx, root, figcodec.StackLayout{
		Direction: "HORIZONTAL", PrimarySize: "FIXED", CounterSize: "RESIZE_TO_FIT", Gap: 10,
	}); err != nil {
		t.Fatal(err)
	}
	grow, maxWidth, zero := float32(1), float32(100), float32(0)
	if err := doc.SetStackChild(ctx, locked, &grow, nil); err != nil {
		t.Fatal(err)
	}
	if err := doc.SetSizeLimits(ctx, locked, figcodec.SizeLimits{MaxWidth: &maxWidth}); err != nil {
		t.Fatal(err)
	}
	if err := doc.SetSizeLimits(ctx, zeroWidth, figcodec.SizeLimits{MaxWidth: &zero}); err != nil {
		t.Fatal(err)
	}
	if err := doc.SetTargetAspectRatio(ctx, locked, &figcodec.AspectRatioTarget{X: 2, Y: 1}); err != nil {
		t.Fatal(err)
	}
	if err := doc.Reflow(ctx, root); err != nil {
		t.Fatal(err)
	}
	viewport := sizingViewport(t, doc, root, 260, 68)
	before := renderSizingFixture(t, renderer, doc, viewport, root)
	width := float32(250)
	if err := doc.Resize(ctx, root, figcodec.GeometryChange{Width: &width}, true, nil); err != nil {
		t.Fatal(err)
	}
	doc = saveSizingFixture(t, doc)
	frame, _ := doc.Node(root)
	box, _ := doc.Node(locked)
	peer, _ := doc.Node(sibling)
	empty, _ := doc.Node(zeroWidth)
	if frame.Width != 250 || frame.Height != 50 || box.Width != 100 || box.Height != 50 ||
		peer.Transform[2] != 110 || empty.Width != 0 || empty.Transform[2] != 140 || *empty.SizeLimits.MaxWidth != 0 {
		t.Fatalf("重开后 Yoga 比例、容器内容高度或兄弟位置错误: %+v / %+v / %+v / %+v", frame, box, peer, empty)
	}
	after := renderSizingFixture(t, renderer, doc, viewport, root)
	assertSizingPixelChanged(t, before, after, 115, 10)
	if pixel := color.RGBAModel.Convert(after.At(80, 40)); pixel != (color.RGBA{255, 0, 0, 255}) {
		t.Fatalf("比例约束应将红色图层绘制进新增高度，实际像素 %v", pixel)
	}
}

func openSizingFixture(t *testing.T, name string) *figcodec.Document {
	t.Helper()
	file, err := os.Open(testfixture.Require(t, filepath.Join("..", "testdata", "fixtures", name)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = file.Close() })
	info, err := file.Stat()
	if err != nil {
		t.Fatal(err)
	}
	archive, err := figcodec.OpenArchive(file, info.Size())
	if err != nil {
		t.Fatal(err)
	}
	doc, err := figcodec.OpenDocument(t.Context(), archive)
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

func saveSizingFixture(t *testing.T, doc *figcodec.Document) *figcodec.Document {
	t.Helper()
	var file bytes.Buffer
	if err := doc.Write(t.Context(), &file); err != nil {
		t.Fatal(err)
	}
	archive, err := figcodec.OpenArchive(bytes.NewReader(file.Bytes()), int64(file.Len()))
	if err != nil {
		t.Fatal(err)
	}
	saved, err := figcodec.OpenDocument(t.Context(), archive)
	if err != nil {
		t.Fatal(err)
	}
	return saved
}

func sizingViewport(t *testing.T, doc *figcodec.Document, id figcodec.ID, width, height int) Viewport {
	t.Helper()
	m, found := doc.WorldTransform(id)
	if !found {
		t.Fatalf("缺少原稿节点 %s", id)
	}
	return Viewport{Bounds: figcodec.Bounds{X: m[2], Y: m[5], Width: float32(width), Height: float32(height)}, Width: width, Height: height}
}

func renderSizingFixture(t *testing.T, renderer *figrender.Renderer, doc *figcodec.Document, viewport Viewport, ids ...figcodec.ID) image.Image {
	t.Helper()
	frame, err := SelectionFrame(t.Context(), doc, ids, viewport)
	if err != nil {
		t.Fatal(err)
	}
	rendered, err := renderer.PNG(t.Context(), frame)
	if err != nil {
		t.Fatal(err)
	}
	raster, err := png.Decode(bytes.NewReader(rendered))
	if err != nil {
		t.Fatal(err)
	}
	return raster
}

func assertSizingPixelChanged(t *testing.T, before, after image.Image, x, y int) {
	t.Helper()
	if color.RGBAModel.Convert(before.At(x, y)) != (color.RGBA{255, 255, 255, 255}) ||
		color.RGBAModel.Convert(after.At(x, y)) == (color.RGBA{255, 255, 255, 255}) {
		t.Fatalf("像素 (%d,%d) 未从背景变成图层颜色: %v → %v", x, y, before.At(x, y), after.At(x, y))
	}
}

func sizingInk(raster image.Image) int {
	var count int
	for y := range raster.Bounds().Dy() {
		for x := range raster.Bounds().Dx() {
			if color.RGBAModel.Convert(raster.At(x, y)) != (color.RGBA{255, 255, 255, 255}) {
				count++
			}
		}
	}
	return count
}

func sizingID(t *testing.T, value string) figcodec.ID {
	t.Helper()
	id, err := figcodec.ParseID(value)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestMaterialWrapPreservesSavedRowsAndUsesYogaForUnsetGap(t *testing.T) {
	ctx := t.Context()
	doc := openSizingFixture(t, "material3.fig")
	id := figcodec.ID{Session: 52767, Local: 23885}
	parent, _ := doc.Node(id)
	if !parent.Stack.Wrap || !math.IsNaN(float64(parent.Stack.CrossGap)) || !parent.Stack.Equal(parent.Stack) {
		t.Fatalf("真实换行容器的未设置间距丢失：%+v", parent.Stack)
	}
	layout := NewLayoutView(doc, nil)
	for _, tc := range []struct {
		id   uint32
		x, y float32
	}{{23942, 67, 38}, {23935, 1187, 38}, {23934, 67, 178}} {
		item, err := layout.Node(ctx, figcodec.ID{Session: 52767, Local: tc.id})
		if err != nil || item.Transform[2] != tc.x || item.Transform[5] != tc.y || item.Width != 120 || item.Height != 120 {
			t.Fatalf("源图层 52767:%d 的位置/尺寸不符：%+v %v", tc.id, item.Transform, err)
		}
	}
	// 同一 Yoga 输入的 JS 参考值：未设置行间距时第三项 y=158，显式 20px 时 y=178。
	frame := figrender.FlexFrame{Direction: figrender.Row, Width: 260, HugHeight: true, Wrap: true, Gap: 20, Padding: [4]float32{38, 0, 38, 0}}
	items := make([]figrender.FlexItem, 4)
	for i := range items {
		items[i] = figrender.FlexItem{Width: 120, Height: 120}
	}
	for _, tc := range []struct{ gap, height, y float32 }{{parent.Stack.CrossGap, 316, 158}, {20, 336, 178}} {
		frame.CrossGap = tc.gap
		size, children, err := figrender.MeasureFlex(ctx, frame, items)
		if err != nil || size.Height != tc.height || len(children) != 4 || children[2].Y != tc.y {
			t.Fatalf("重排未与 Yoga 匹配：高度 %v 子项 %v 错误 %v", size.Height, children, err)
		}
	}
}
