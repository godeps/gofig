//go:build gofig_native && cgo

package preview

import (
	"bytes"
	"errors"
	"image/color"
	"image/png"
	"os"
	"testing"

	figcodec "github.com/godeps/gofig/codec"
	"github.com/godeps/gofig/codec/kiwi"
	figrender "github.com/godeps/gofig/render"
)

type effectPixel struct {
	x, y    int
	r, g, b int
}

func nativeEffectRenderer(t *testing.T) *figrender.Renderer {
	t.Helper()
	font := os.Getenv("GOFIG_TEST_FONT")
	if font == "" {
		t.Skip("设置 GOFIG_TEST_FONT 以验证原生效果像素")
	}
	renderer, err := figrender.NewRenderer([]string{font})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(renderer.Close)
	return renderer
}

func compareEffectPixels(t *testing.T, renderer *figrender.Renderer, frame figrender.Frame, pixels []effectPixel, tolerance int) []byte {
	t.Helper()
	data, err := renderer.PNG(t.Context(), frame)
	if err != nil {
		t.Fatal(err)
	}
	image, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range pixels {
		got := color.RGBAModel.Convert(image.At(p.x, p.y)).(color.RGBA)
		for i, channel := range [...]int{int(got.R), int(got.G), int(got.B)} {
			want := [...]int{p.r, p.g, p.b}[i]
			if channel < want-tolerance || channel > want+tolerance {
				t.Errorf("像素 (%d,%d) 得到 %v，参考 RGB=(%d,%d,%d)，容差 %d", p.x, p.y, got, p.r, p.g, p.b, tolerance)
				break
			}
		}
	}
	return data
}

func TestNativeGoldEffectColorVariablePixels(t *testing.T) {
	renderer := nativeEffectRenderer(t)
	doc := openEffectFixture(t, "gold-preview")
	ctx := t.Context()
	style := figcodec.ID{Session: 1, Local: 1603}
	tab := figcodec.ID{Session: 1, Local: 1711}
	parent := figcodec.ID{Session: 1, Local: 1709}
	rawEffect := func(doc *figcodec.Document, id figcodec.ID) []byte {
		t.Helper()
		var data []byte
		if err := doc.VisitFields(ctx, id, func(field *kiwi.Field, raw []byte) error {
			if field.Name == "effects" {
				data = bytes.Clone(raw)
			}
			return nil
		}); err != nil || len(data) == 0 {
			t.Fatalf("缺少图层 %s 的存档效果声明: %v", id, err)
		}
		return data
	}
	sourceRaw, tabRaw := rawEffect(doc, style), rawEffect(doc, tab)
	render := func(doc *figcodec.Document, id figcodec.ID, rgb [3]int) []byte {
		t.Helper()
		view := NewLayoutView(doc, renderer)
		world, visible, err := view.WorldTransform(ctx, id)
		if err != nil || !visible {
			t.Fatalf("图层 %s 无法用于像素验证: %v", id, err)
		}
		bounds := figcodec.Bounds{X: world[2] - 20, Y: world[5] - 20, Width: 80, Height: 48}
		frame, err := view.SelectionFrame(ctx, []figcodec.ID{id}, Viewport{Bounds: bounds, Width: 80, Height: 48})
		if err != nil {
			t.Fatal(err)
		}
		// 未偏移、未模糊的 2 px 外扩。位置和颜色直接取自原稿中的轮廓参数及所选模式的 RGB。
		return compareEffectPixels(t, renderer, frame, []effectPixel{
			{50, 17, 255, 255, 255}, {50, 18, rgb[0], rgb[1], rgb[2]}, {50, 19, rgb[0], rgb[1], rgb[2]},
		}, 0)
	}
	blue := [3]int{37, 99, 235}
	render(doc, tab, blue)
	// 原稿样式定义隐藏。单独显示它以验证用户图层和声明图层分别取各自模式。
	if err := doc.SetGeometry(ctx, style, figcodec.GeometryChange{Visible: new(true)}); err != nil {
		t.Fatal(err)
	}
	render(doc, style, blue)
	setGoldVariableMode(t, doc, parent, "38465:4")
	dark := [3]int{59, 130, 246}
	edited := render(doc, tab, dark)
	doc = reopenEffectFixture(t, doc)
	if !bytes.Equal(sourceRaw, rawEffect(doc, style)) || !bytes.Equal(tabRaw, rawEffect(doc, tab)) {
		t.Fatal("模式编辑改变了原始阴影声明或其缓存色")
	}
	if reopened := render(doc, tab, dark); !bytes.Equal(reopened, edited) {
		t.Fatal("模式变化后的像素在重开时改变")
	}
	render(doc, style, blue)
}

func TestNativeGoldTabOccurrenceEffectColorPixels(t *testing.T) {
	renderer := nativeEffectRenderer(t)
	doc := openEffectFixture(t, "gold-preview")
	ctx := t.Context()
	placement := figcodec.ID{Session: 1, Local: 1734}
	parent := figcodec.ID{Session: 1, Local: 1709}
	tab := figcodec.ID{Session: 1, Local: 1711}
	selected := errors.New("已选中 Tab 实例的效果图层")
	render := func(doc *figcodec.Document, rgb [3]int) []byte {
		t.Helper()
		view := NewLayoutView(doc, renderer)
		variables, err := view.styles.Variables(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		root, _ := doc.Node(placement)
		scope, err := variables.Scope(ctx, root.Parent)
		if err != nil {
			t.Fatal(err)
		}
		builder := frameBuilder{doc: doc, styles: view.styles, layout: view,
			frame: figrender.Frame{Width: 80, Height: 48, BackgroundARGB: 0xffffffff}}
		err = doc.WalkInstance(ctx, placement, func(layer figcodec.InstanceOccurrence, children func() error) error {
			// 只绘制原始 Tab 的目标轮廓，排除与此验证无关的其他 Tab 和文字。
			switch layer.Layer.ID {
			case placement, parent, tab:
			default:
				return nil
			}
			next, textChanged, err := view.applyOccurrenceVariables(ctx, variables, &layer, scope)
			if err != nil {
				return err
			}
			previous := scope
			defer func() { scope = previous }()
			scope = next
			if layer.Layer.ID != tab {
				return children()
			}
			transform := [6]float32{1, 0, 20, 0, 1, 20}
			if err := builder.visitLayer(ctx, layer.Layer, transform, identityTransform, &layer, scope, textChanged, func(*paintMasks) error { return nil }); err != nil {
				return err
			}
			return selected
		})
		if !errors.Is(err, selected) {
			t.Fatalf("未能从真实实例绘制原稿路径 %s/%s: %v", placement, tab, err)
		}
		return compareEffectPixels(t, renderer, builder.frame, []effectPixel{
			{50, 17, 255, 255, 255}, {50, 18, rgb[0], rgb[1], rgb[2]}, {50, 19, rgb[0], rgb[1], rgb[2]},
		}, 0)
	}
	render(doc, [3]int{37, 99, 235})
	setGoldVariableMode(t, doc, placement, "38465:4")
	dark := [3]int{59, 130, 246}
	changed := render(doc, dark)
	if !bytes.Equal(changed, render(reopenEffectFixture(t, doc), dark)) {
		t.Fatal("原始 Tab 实例的模式变化在归档重开后改变")
	}
}

func TestNativeEffectVariableAlphaPixels(t *testing.T) {
	renderer := nativeEffectRenderer(t)
	ctx := t.Context()
	doc, err := figcodec.NewDocument(ctx, "效果透明度")
	if err != nil {
		t.Fatal(err)
	}
	set, mode, id := figcodec.ID{Local: 91}, figcodec.ID{Local: 92}, figcodec.ID{Local: 93}
	index, err := figcodec.IndexVariables([]figcodec.VariableResource{
		{ID: set, Kind: "VARIABLE_SET", Modes: []figcodec.VariableMode{{ID: mode}}},
		{ID: id, Kind: "VARIABLE", Key: "alpha", Parent: set, ValueType: "COLOR",
			Values: map[figcodec.ID]figcodec.VariableValue{mode: {Type: "COLOR", Value: figcodec.Color{R: 1, A: .5}}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	resolver := figcodec.NewStyleResolver(doc)
	if _, err := resolver.Variables(ctx, index); err != nil {
		t.Fatal(err)
	}
	effects, err := resolver.ResolveEffects(ctx, doc.Pages()[0], []any{map[string]any{
		"type": "DROP_SHADOW", "offset": map[string]any{"x": float32(20)},
		"color": map[string]any{"r": float32(0), "g": float32(1), "b": float32(0), "a": float32(.125)},
		"colorVar": map[string]any{"dataType": "ALIAS", "resolvedDataType": "COLOR",
			"value": map[string]any{"alias": map[string]any{"assetRef": map[string]any{"key": "alpha"}}}},
	}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	shape := shadowNode{node: figcodec.Node{Kind: "RECTANGLE", Visible: true, Width: 10, Height: 10, Opacity: 1},
		transform: [6]float32{1, 0, 4, 0, 1, 4}}
	ink := shape.shape(figrender.Rectangle)
	ink.ARGB, ink.CastsShadow, ink.OpaquePaint = 0xff000000, true, true
	shape.own = []figrender.Draw{ink}
	build := frameBuilder{frame: figrender.Frame{Width: 40, Height: 20, BackgroundARGB: 0xffffffff, Draws: shape.own}}
	if err := build.paintEffects(shape, effects, 0); err != nil {
		t.Fatal(err)
	}
	// 50% 红色叠在纯白上，绿色与蓝色量化到 127 或 128。
	compareEffectPixels(t, renderer, build.frame, []effectPixel{
		{8, 8, 0, 0, 0}, {28, 8, 255, 127, 127}, {35, 8, 255, 255, 255},
	}, 1)
}

func TestNativeRealEffectPixels(t *testing.T) {
	renderer := nativeEffectRenderer(t)
	// 参考来自 CanvasKit 0.41.1，按 TS 轮廓、滤镜与效果顺序独立绘制。
	t.Run("Material 元件的双层投影", func(t *testing.T) {
		doc := openEffectFixture(t, "material3")
		id := figcodec.ID{Session: 50716, Local: 11404}
		ctx := t.Context()
		viewport := effectViewport(t, doc, id)
		frame, err := Frame(ctx, doc, id, viewport)
		if err != nil {
			t.Fatal(err)
		}
		compareEffectPixels(t, renderer, frame, []effectPixel{
			{70, 18, 251, 251, 251}, {70, 19, 240, 240, 240}, {70, 60, 170, 170, 170},
			{70, 61, 214, 214, 214}, {70, 62, 240, 240, 240}, {19, 40, 215, 215, 215}, {20, 20, 255, 255, 255},
		}, 3)
		node, _ := doc.Node(id)
		x, width := node.Transform[2]+4, node.Width+8
		if err := doc.SetGeometry(ctx, id, figcodec.GeometryChange{X: &x, Width: &width}); err != nil {
			t.Fatal(err)
		}
		if err := doc.SetSolidFill(ctx, id, figcodec.Color{R: 1, A: 1}); err != nil {
			t.Fatal(err)
		}
		frame, err = Frame(ctx, doc, id, viewport)
		if err != nil {
			t.Fatal(err)
		}
		edited := compareEffectPixels(t, renderer, frame, []effectPixel{
			{70, 28, 255, 20, 20}, {70, 60, 170, 170, 170}, {19, 40, 255, 255, 255},
		}, 3)
		frame, err = Frame(ctx, reopenEffectFixture(t, doc), id, viewport)
		if err != nil {
			t.Fatal(err)
		}
		reopened, err := renderer.PNG(ctx, frame)
		if err != nil || !bytes.Equal(edited, reopened) {
			t.Fatalf("Material 正常编辑保存重开的像素发生变化: %v", err)
		}
	})
	t.Run("Gold 隐藏样式定义和真实椭圆", func(t *testing.T) {
		doc := openEffectFixture(t, "gold-preview")
		ctx := t.Context()
		id := figcodec.ID{Session: 1, Local: 185}
		viewport := effectViewport(t, doc, id)
		hidden, err := Frame(ctx, doc, id, viewport)
		if err != nil || len(hidden.Draws) != 0 {
			t.Fatalf("隐藏的样式定义出现在原稿预览: %v", err)
		}
		visible := true
		if err := doc.SetGeometry(ctx, id, figcodec.GeometryChange{Visible: &visible}); err != nil {
			t.Fatal(err)
		}
		frame, err := Frame(ctx, doc, id, viewport)
		if err != nil {
			t.Fatal(err)
		}
		compareEffectPixels(t, renderer, frame, []effectPixel{
			{50, 119, 217, 217, 217}, {50, 120, 242, 242, 242}, {50, 121, 253, 253, 253}, {50, 122, 255, 255, 255},
		}, 2)
		if err := doc.SetSolidFill(ctx, id, figcodec.Color{R: 1, A: .5}); err != nil {
			t.Fatal(err)
		}
		x, height := float32(5), float32(104)
		if err := doc.SetGeometry(ctx, id, figcodec.GeometryChange{X: &x, Height: &height}); err != nil {
			t.Fatal(err)
		}
		frame, err = Frame(ctx, reopenEffectFixture(t, doc), id, viewport)
		if err != nil {
			t.Fatal(err)
		}
		compareEffectPixels(t, renderer, frame, []effectPixel{
			{21, 70, 255, 255, 255}, {50, 123, 255, 127, 127}, {50, 124, 242, 242, 242},
		}, 2)
		id = figcodec.ID{Session: 1, Local: 1486}
		frame, err = Frame(ctx, doc, id, effectViewport(t, doc, id))
		if err != nil {
			t.Fatal(err)
		}
		compareEffectPixels(t, renderer, frame, []effectPixel{
			{27, 20, 114, 191, 80}, {27, 24, 102, 186, 64}, {27, 29, 101, 185, 63}, {27, 32, 89, 163, 56},
			{27, 33, 83, 138, 58}, {27, 34, 202, 202, 202}, {27, 35, 251, 251, 251}, {21, 21, 255, 255, 255},
		}, 4)
	})
}

func TestNativeEffectClipAndLayerBlur(t *testing.T) {
	renderer := nativeEffectRenderer(t)
	clip := shadowNode{node: figcodec.Node{Kind: "FRAME", ClipsContent: true, Width: 41, Height: 29}, transform: [6]float32{1, 0, 12, 0, 1, 10}}
	child := shadowNode{
		node:      figcodec.Node{Kind: "RECTANGLE", Width: 16, Height: 28, Opacity: 1, Transform: [6]float32{0, -1, 46, 1, 0, 0}},
		transform: [6]float32{0, -1, 58, 1, 0, 10},
	}
	ink := child.shape(figrender.Rectangle)
	ink.ARGB, ink.CastsShadow = 0x80993300, true
	child.own = []figrender.Draw{ink}
	clip.children = []shadowNode{child}
	builder := frameBuilder{frame: figrender.Frame{Width: 76, Height: 62, BackgroundARGB: 0xffffffff,
		Draws: []figrender.Draw{clip.clip(), ink, endGroup}}}
	if err := builder.paintEffects(clip, []figcodec.Effect{{
		Kind: "DROP_SHADOW", Color: figcodec.Color{G: .5, A: .6}, X: 5, Y: 2, Radius: 4, Spread: 2,
	}}, 0); err != nil {
		t.Fatal(err)
	}
	compareEffectPixels(t, renderer, builder.frame, []effectPixel{
		{52, 14, 204, 153, 128}, {53, 14, 113, 184, 113}, {55, 14, 123, 189, 123}, {59, 14, 228, 242, 228},
		{40, 28, 255, 255, 255}, {40, 38, 255, 255, 255}, {53, 28, 196, 226, 196},
	}, 4)

	inner := frameBuilder{frame: figrender.Frame{Width: 76, Height: 62, BackgroundARGB: 0xffffffff,
		Draws: []figrender.Draw{clip.clip(), ink, endGroup}}}
	if err := inner.paintEffects(clip, []figcodec.Effect{{
		Kind: "INNER_SHADOW", Color: figcodec.Color{G: .5, A: .6}, X: 5, Y: 2, Radius: 4,
	}}, 0); err != nil {
		t.Fatal(err)
	}
	compareEffectPixels(t, renderer, inner.frame, []effectPixel{
		{29, 17, 255, 255, 255}, {30, 11, 82, 138, 51}, {31, 16, 84, 138, 53}, {34, 16, 129, 144, 81},
		{42, 10, 105, 141, 66}, {42, 14, 195, 151, 122}, {42, 18, 204, 153, 128}, {53, 21, 255, 255, 255},
	}, 4)

	negative := frameBuilder{frame: figrender.Frame{Width: 76, Height: 62, BackgroundARGB: 0xffffffff, Draws: []figrender.Draw{ink}}}
	if err := negative.paintEffects(child, []figcodec.Effect{{
		Kind: "DROP_SHADOW", Color: figcodec.Color{A: .55}, Y: -5, Spread: -2, ShowBehind: true,
	}}, 0); err != nil {
		t.Fatal(err)
	}
	compareEffectPixels(t, renderer, negative.frame, []effectPixel{
		{31, 16, 204, 153, 128}, {51, 17, 134, 83, 58}, {58, 16, 115, 115, 115},
		{60, 16, 115, 115, 115}, {61, 16, 255, 255, 255}, {60, 11, 255, 255, 255},
	}, 3)

	clip.node.Width, clip.node.Height, clip.transform[5] = 43, 28, 15
	ink.Transform, ink.Width, ink.Height, ink.ARGB = [6]float32{1, 0, 27, 0, 1, 20}, 33, 18, 0xffff0000
	blur := effectGroup(clip.transform, figcodec.Effect{Radius: 8}, figrender.EffectBlur)
	frame := figrender.Frame{Width: 80, Height: 60, BackgroundARGB: 0xffffffff, Draws: []figrender.Draw{
		{Op: figrender.BeginOpacityGroup, ARGB: 0x80000000}, blur, clip.clip(), ink, endGroup, endGroup, endGroup,
	}}
	compareEffectPixels(t, renderer, frame, []effectPixel{
		{24, 28, 255, 227, 227}, {27, 28, 255, 184, 184}, {33, 28, 255, 130, 130},
		{50, 28, 255, 138, 138}, {55, 28, 255, 199, 199}, {62, 28, 255, 255, 255},
	}, 4)
}

func TestNativeShadowSilhouetteUsesMaskAndSmoothedCorners(t *testing.T) {
	r := nativeEffectRenderer(t)
	// 阴影模糊与偏移都为零时，投影应与实际生效的蒙版轮廓逐像素一致。
	area := shadowNode{
		node:      figcodec.Node{Kind: "RECTANGLE", Width: 40, Height: 40, Visible: true, Opacity: 1},
		transform: [6]float32{1, 0, 4, 0, 1, 4},
	}
	mask := area
	mask.node.IsMask, mask.node.MaskType = true, "LUMINANCE"
	mask.node.IndependentCorners, mask.node.CornerSmoothing = true, .65
	mask.node.CornerRadii = [4]float32{20, 0, 12, 0}
	mask.node.CornerRadiiSet = [4]bool{true, true, true, true}
	for _, n := range []*shadowNode{&area, &mask} {
		d := n.shape(figrender.Rectangle)
		d.CastsShadow, d.ARGB = true, 0xffffffff
		n.own = []figrender.Draw{d}
	}
	parent := shadowNode{node: figcodec.Node{Kind: "GROUP"}, transform: [6]float32{1, 0, 0, 0, 1, 0},
		children: []shadowNode{mask, area}}
	effect := figcodec.Effect{Kind: "DROP_SHADOW", Color: figcodec.Color{A: 1}, ShowBehind: true}
	group := frameBuilder{frame: figrender.Frame{Width: 48, Height: 48, BackgroundARGB: 0xffffffff}}
	if err := group.paintEffects(parent, []figcodec.Effect{effect}, 0); err != nil {
		t.Fatal(err)
	}
	pixels := []effectPixel{{5, 5, 255, 255, 255}, {41, 5, 0, 0, 0}, {25, 25, 0, 0, 0}, {42, 42, 255, 255, 255}}
	compareEffectPixels(t, r, group.frame, pixels, 1)
	// 单独绘制同一圆角形状的解析阴影覆盖相同的内部与外部。
	direct := frameBuilder{frame: figrender.Frame{Width: 48, Height: 48, BackgroundARGB: 0xffffffff}}
	if err := direct.paintEffects(mask, []figcodec.Effect{effect}, 0); err != nil {
		t.Fatal(err)
	}
	compareEffectPixels(t, r, direct.frame, pixels, 1)
}
