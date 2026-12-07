//go:build gofig_native && cgo

package preview

import (
	"bytes"
	"image"
	"image/png"
	"reflect"
	"slices"
	"testing"

	figcodec "github.com/godeps/gofig/codec"
	figrender "github.com/godeps/gofig/render"
)

func TestGoldSourceGradientModeAndVisibilityPixels(t *testing.T) {
	r := nativeEffectRenderer(t)
	doc := openSizingFixture(t, "gold-preview.fig")
	root := sizingID(t, "1:2108")
	target, sibling := sizingID(t, "1:2111"), sizingID(t, "1:2110")
	viewport := sizingViewport(t, doc, root, 60, 24)
	paint, err := figcodec.NewStyleResolver(doc).Paints(t.Context(), target, false)
	if err != nil || len(paint) != 1 || paint[0].Gradient == nil || len(paint[0].Gradient.Stops) != 13 {
		t.Fatalf("真实渐变的 13 个锚点不符: %v", err)
	}
	initial, first := variableRaster(t, r, doc, viewport, sibling, target)
	setGoldVariableMode(t, doc, target, "38465:4")
	dark, second := variableRaster(t, r, doc, viewport, sibling, target)
	firstGradient, secondGradient := findVariableGradient(t, first), findVariableGradient(t, second)
	if firstGradient.Transform != secondGradient.Transform || len(firstGradient.Stops) != len(secondGradient.Stops) ||
		firstGradient.Stops[2].ARGB == secondGradient.Stops[2].ARGB {
		t.Fatal("变更模式后，真实渐变未在原坐标及锚点位置重新着色")
	}
	for i, stop := range firstGradient.Stops {
		if stop.Position != secondGradient.Stops[i].Position {
			t.Fatalf("渐变锚点 %d 的位置变更", i)
		}
	}
	assertVariablePixels(t, initial, dark, image.Rect(40, 9, 52, 15))
	doc = saveSizingFixture(t, doc)
	reopened, _ := variableRaster(t, r, doc, viewport, sibling, target)
	if !variablePixelsEqual(dark, reopened, dark.Bounds()) {
		t.Fatal("写回重开后的渐变像素有变化")
	}
	remaining, err := figcodec.NewStyleResolver(doc).Paints(t.Context(), target, false)
	if err != nil || !reflect.DeepEqual(paint, remaining) {
		t.Fatalf("模式写回改动了渐变声明: %v", err)
	}
	if err := doc.SetGeometry(t.Context(), target, figcodec.GeometryChange{Visible: new(false)}); err != nil {
		t.Fatal(err)
	}
	doc = saveSizingFixture(t, doc)
	hidden, _ := variableRaster(t, r, doc, viewport, sibling, target)
	assertVariablePixels(t, reopened, hidden, image.Rect(40, 9, 52, 15))
	siblingOnly, _ := variableRaster(t, r, doc, viewport, sibling)
	if !variablePixelsEqual(hidden, siblingOnly, hidden.Bounds()) {
		t.Fatal("隐藏后的像素仍包含原渐变图层")
	}
}

func TestGoldNestedVariableModeAndMovePixels(t *testing.T) {
	r := nativeEffectRenderer(t)
	doc := openSizingFixture(t, "gold-preview.fig")
	parent := sizingID(t, "1:1685")
	target, sibling := sizingID(t, "1:1687"), sizingID(t, "1:1688")
	viewport := sizingViewport(t, doc, parent, 112, 44)
	var nested bool
	if err := doc.WalkInstance(t.Context(), target, func(layer figcodec.InstanceOccurrence, children func() error) error {
		if layer.Path == "1:1687/1:1608/1:1610" {
			nested = true
		}
		return children()
	}); err != nil || !nested {
		t.Fatalf("原稿实例缺少替换后的真实嵌套矢量: %v", err)
	}
	initial, _ := variableRaster(t, r, doc, viewport, target, sibling)
	setGoldVariableMode(t, doc, target, "38465:4")
	dark, _ := variableRaster(t, r, doc, viewport, target, sibling)
	assertVariablePixels(t, initial, dark, image.Rect(42, 8, 74, 40))
	if err := doc.SetGeometry(t.Context(), target, figcodec.GeometryChange{X: new(float32(36))}); err != nil {
		t.Fatal(err)
	}
	doc = saveSizingFixture(t, doc)
	moved, _ := variableRaster(t, r, doc, viewport, target, sibling)
	assertVariablePixels(t, dark, moved, image.Rect(36, 8, 74, 40))
	node, _ := doc.Node(target)
	peer, _ := doc.Node(sibling)
	if node.Transform[2] != 36 || peer.Transform[2] != 76 {
		t.Fatalf("重开后实例或未编辑兄弟的位置不符: %g / %g", node.Transform[2], peer.Transform[2])
	}
}

func TestGoldSourceVariableTextLiteralPixels(t *testing.T) {
	r := nativeEffectRenderer(t)
	doc := openSizingFixture(t, "gold-preview.fig")
	id := sizingID(t, "1:1103")
	viewport := sizingViewport(t, doc, id, 132, 24)
	source, _ := doc.Node(id)
	bindings, err := doc.PropertyBindings(t.Context(), source)
	if err != nil || bindings["TEXT_DATA"] == nil {
		t.Fatalf("Gold 文字层缺少源别名: %v", err)
	}
	before, _ := variableRaster(t, r, doc, viewport, id)
	if err := doc.SetText(t.Context(), id, "New text"); err != nil {
		t.Fatal(err)
	}
	doc = saveSizingFixture(t, doc)
	updated, _ := doc.Node(id)
	afterBindings, err := doc.PropertyBindings(t.Context(), updated)
	delete(bindings, "TEXT_DATA")
	if err != nil || updated.Text != "New text" || !reflect.DeepEqual(bindings, afterBindings) {
		t.Fatalf("文字重开未保留字面量和其余绑定: %q / %v", updated.Text, err)
	}
	after, draws := variableRaster(t, r, doc, viewport, id)
	if !slices.ContainsFunc(draws, func(draw figrender.Draw) bool { return draw.Characters == "New text" }) {
		t.Fatal("原生预览未使用已写入的文字")
	}
	if variablePixelsEqual(before, after, before.Bounds()) {
		t.Fatal("文字编辑未反映到 Skia 像素")
	}
}

func setGoldVariableMode(t *testing.T, doc *figcodec.Document, layer figcodec.ID, mode string) {
	t.Helper()
	resources, err := doc.VariableResources(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	index, err := figcodec.IndexVariables(resources)
	if err != nil {
		t.Fatal(err)
	}
	if err := doc.SetVariableMode(t.Context(), layer, sizingID(t, "1:8"), sizingID(t, mode), index); err != nil {
		t.Fatal(err)
	}
}

func variableRaster(t *testing.T, r *figrender.Renderer, doc *figcodec.Document, viewport Viewport, ids ...figcodec.ID) (image.Image, []figrender.Draw) {
	t.Helper()
	frame, err := NewLayoutView(doc, r).SelectionFrame(t.Context(), ids, viewport)
	if err != nil {
		t.Fatal(err)
	}
	data, err := r.PNG(t.Context(), frame)
	if err != nil {
		t.Fatal(err)
	}
	pixels, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	return pixels, frame.Draws
}

func findVariableGradient(t *testing.T, draws []figrender.Draw) *figrender.Gradient {
	t.Helper()
	for _, draw := range draws {
		if draw.Gradient != nil && len(draw.Gradient.Stops) == 13 {
			return draw.Gradient
		}
	}
	t.Fatal("预览缺少绑定渐变")
	return nil
}

func variablePixelsEqual(a, b image.Image, region image.Rectangle) bool {
	for y := region.Min.Y; y < region.Max.Y; y++ {
		for x := region.Min.X; x < region.Max.X; x++ {
			if a.At(x, y) != b.At(x, y) {
				return false
			}
		}
	}
	return true
}

func assertVariablePixels(t *testing.T, before, after image.Image, changed image.Rectangle) {
	t.Helper()
	if before.Bounds() != after.Bounds() || variablePixelsEqual(before, after, changed) {
		t.Fatal("原稿目标区域缺少像素变化")
	}
	for y := before.Bounds().Min.Y; y < before.Bounds().Max.Y; y++ {
		for x := before.Bounds().Min.X; x < before.Bounds().Max.X; x++ {
			if !image.Pt(x, y).In(changed) && before.At(x, y) != after.At(x, y) {
				t.Fatalf("目标外像素 (%d, %d) 发生变化", x, y)
			}
		}
	}
}
