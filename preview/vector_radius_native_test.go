//go:build gofig_native && cgo

package preview

import (
	"bytes"
	"reflect"
	"testing"

	figcodec "github.com/godeps/gofig/codec"
)

func TestNativeMaterialSavedVectorCornerBindingPixels(t *testing.T) {
	r := nativeEffectRenderer(t)
	ctx := t.Context()
	doc := openEffectFixture(t, "material3")
	id := figcodec.ID{Session: 58548, Local: 7200}
	binding := func(doc *figcodec.Document) map[string]any {
		t.Helper()
		node, _ := doc.Node(id)
		entries, err := doc.PropertyBindings(ctx, node)
		if err != nil {
			t.Fatal(err)
		}
		return entries["CORNER_RADIUS"]
	}
	original := binding(doc)
	if original == nil {
		t.Fatal("原稿没有节点层圆角声明")
	}
	render := func(doc *figcodec.Document, rgb [3]int) []byte {
		t.Helper()
		view := NewLayoutView(doc, r)
		world, visible, err := view.WorldTransform(ctx, id)
		if err != nil || !visible {
			t.Fatalf("无法确定原稿矢量的绘制位置: %v", err)
		}
		frame, err := view.SelectionFrame(ctx, []figcodec.ID{id}, Viewport{
			Bounds: figcodec.Bounds{X: world[2] - 20, Y: world[5] - 20, Width: 82, Height: 82},
			Width:  82, Height: 82,
		})
		if err != nil {
			t.Fatal(err)
		}
		// 在 CanvasKit 中独立解码并填充原稿的 312 字节描边轮廓，取不受抗锯齿影响的采样点。
		return compareEffectPixels(t, r, frame, []effectPixel{
			{40, 40, 255, 255, 255}, {59, 39, 255, 255, 255}, {61, 39, rgb[0], rgb[1], rgb[2]},
			{40, 61, rgb[0], rgb[1], rgb[2]}, {61, 61, rgb[0], rgb[1], rgb[2]}, {64, 64, 255, 255, 255},
		}, 0)
	}
	render(doc, [3]int{103, 80, 164})
	resources, err := doc.VariableResources(ctx)
	if err != nil {
		t.Fatal(err)
	}
	index, err := figcodec.IndexVariables(resources)
	if err != nil {
		t.Fatal(err)
	}
	if err := doc.SetVariableMode(ctx, id, figcodec.ID{Session: 54778, Local: 406}, figcodec.ID{Session: 54778, Local: 2}, index); err != nil {
		t.Fatal(err)
	}
	contrast := [3]int{39, 23, 78}
	changed := render(doc, contrast)
	doc = reopenEffectFixture(t, doc)
	if !reflect.DeepEqual(original, binding(doc)) || !bytes.Equal(changed, render(doc, contrast)) {
		t.Fatal("切换描边模式并重开后，圆角声明或预期像素发生变化")
	}
	if err := doc.SetGeometry(ctx, id, figcodec.GeometryChange{Radius: new(float32(12))}); err != nil {
		t.Fatal(err)
	}
	if binding(doc) != nil || !bytes.Equal(changed, render(doc, contrast)) {
		t.Fatal("显式更改节点圆角应解除绑定并保留保存的描边像素")
	}
	doc = reopenEffectFixture(t, doc)
	node, _ := doc.Node(id)
	if node.Radius != 12 || binding(doc) != nil || !bytes.Equal(changed, render(doc, contrast)) {
		t.Fatal("显式圆角和轮廓在归档重开后不一致")
	}
}

func TestNativeMaterialSavedSmoothCenterVectorPixels(t *testing.T) {
	ctx := t.Context()
	renderer := nativeEffectRenderer(t)
	doc := openEffectFixture(t, "material3")
	id := figcodec.ID{Session: 58548, Local: 7185}
	node, ok := doc.Node(id)
	if !ok || node.CornerSmoothing != .48 || node.IndependentCorners {
		t.Fatal("缺少 Material Shape 的居中平滑描边")
	}
	paths, err := doc.Geometry(ctx, id, true)
	if err != nil || len(paths) != 1 || len(paths[0].Commands) != 710 {
		t.Fatalf("原稿描边不符: %v", err)
	}
	bindings, err := doc.PropertyBindings(ctx, node)
	if err != nil || bindings["CORNER_RADIUS"] == nil {
		t.Fatalf("缺少节点圆角声明: %v", err)
	}
	render := func(doc *figcodec.Document, ink [3]int) []byte {
		t.Helper()
		view := NewLayoutView(doc, renderer)
		m, visible, err := view.WorldTransform(ctx, id)
		if err != nil || !visible {
			t.Fatalf("缺少可见绘制位置: %v", err)
		}
		frame, err := view.SelectionFrame(ctx, []figcodec.ID{id}, Viewport{Bounds: figcodec.Bounds{X: m[2] - 4, Y: m[5] - 4, Width: 50, Height: 50}, Width: 50, Height: 50})
		if err != nil {
			t.Fatal(err)
		}
		// CanvasKit 在原图两臂及圆角内部、内侧空白和画布外取样。
		return compareEffectPixels(t, renderer, frame, []effectPixel{{0, 0, 255, 255, 255}, {30, 38, 255, 255, 255}, {10, 46, ink[0], ink[1], ink[2]}, {46, 4, ink[0], ink[1], ink[2]}, {40, 40, ink[0], ink[1], ink[2]}}, 0)
	}
	purple := [3]int{103, 80, 164}
	original := render(doc, purple)
	if err := doc.SetGeometry(ctx, id, figcodec.GeometryChange{CornerSmoothing: new(float32(.2))}); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(original, render(doc, purple)) {
		t.Fatal("修改节点层平滑度错误地替换了已保存矢量轮廓")
	}
	if err := doc.SetGeometry(ctx, id, figcodec.GeometryChange{Radius: new(float32(0))}); err == nil {
		t.Fatal("当前零半径需要中心线，不能继续套用原稿轮廓")
	}
	if err := doc.SetGeometry(ctx, id, figcodec.GeometryChange{Opacity: new(float32(.4))}); err != nil {
		t.Fatal(err)
	}
	faded := [3]int{193, 184, 218}
	changed := render(doc, faded)
	if bytes.Equal(original, changed) {
		t.Fatal("透明度更改未反映在 PNG 中")
	}
	doc = reopenEffectFixture(t, doc)
	node, _ = doc.Node(id)
	savedPaths, err := doc.Geometry(ctx, id, true)
	if err != nil {
		t.Fatal(err)
	}
	savedBindings, err := doc.PropertyBindings(ctx, node)
	if err != nil {
		t.Fatal(err)
	}
	if node.CornerSmoothing != .2 || node.Radius != 20 || !reflect.DeepEqual(paths, savedPaths) || !reflect.DeepEqual(bindings, savedBindings) || !bytes.Equal(changed, render(doc, faded)) {
		t.Fatal("重开后圆角字段、原始轮廓、绑定或像素发生变化")
	}
}

func TestNativeMaterialSavedSmoothVectorFillPixels(t *testing.T) {
	ctx := t.Context()
	renderer := nativeEffectRenderer(t)
	doc := openEffectFixture(t, "material3")
	id := figcodec.ID{Session: 58548, Local: 7203}
	paths, err := doc.Geometry(ctx, id, false)
	if err != nil || len(paths) != 1 || len(paths[0].Commands) != 346 || paths[0].Style != 0 {
		t.Fatalf("Material Shape 保存的填充轮廓不符: %v", err)
	}
	render := func(doc *figcodec.Document) []byte {
		t.Helper()
		view := NewLayoutView(doc, renderer)
		m, visible, err := view.WorldTransform(ctx, id)
		if err != nil || !visible {
			t.Fatalf("缺少可见绘制位置: %v", err)
		}
		frame, err := view.SelectionFrame(ctx, []figcodec.ID{id}, Viewport{
			Bounds: figcodec.Bounds{X: m[2] - 4, Y: m[5] - 4, Width: 53, Height: 54}, Width: 53, Height: 54,
		})
		if err != nil {
			t.Fatal(err)
		}
		return compareEffectPixels(t, renderer, frame, []effectPixel{
			{0, 0, 255, 255, 255}, {4, 4, 255, 255, 255}, {8, 8, 232, 222, 248},
			{26, 27, 232, 222, 248}, {48, 49, 255, 255, 255},
		}, 1)
	}
	original := render(doc)
	if err := doc.SetGeometry(ctx, id, figcodec.GeometryChange{CornerSmoothing: new(float32(.2))}); err != nil {
		t.Fatal(err)
	}
	doc = reopenEffectFixture(t, doc)
	node, _ := doc.Node(id)
	saved, err := doc.Geometry(ctx, id, false)
	if err != nil || node.CornerSmoothing != .2 || !reflect.DeepEqual(paths, saved) || !bytes.Equal(original, render(doc)) {
		t.Fatalf("重开后平滑度或已存填充像素发生变化: %v", err)
	}
}
