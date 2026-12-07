package preview

import (
	"slices"
	"testing"

	figcodec "github.com/godeps/gofig/codec"
)

func TestMaterialStoredOccurrenceAppearance(t *testing.T) {
	ctx := t.Context()
	doc := openEffectFixture(t, "material3")
	styles := figcodec.NewStyleResolver(doc)
	vector, ok := doc.Node(figcodec.ID{Session: 58548, Local: 7296})
	if !ok {
		t.Fatal("缺少带源轮廓样式的形状")
	}
	paths, err := doc.Geometry(ctx, vector.ID, false)
	if err != nil || len(paths) != 1 || paths[0].Style != 1 {
		t.Fatalf("未读到归档 1 号样式轮廓: %v / %v", len(paths), err)
	}
	if err := styles.CheckSavedVectorSmoothing(ctx, vector); err != nil {
		t.Fatal(err)
	}

	stops := figcodec.ID{Session: 58008, Local: 10361}
	if err := NewLayoutView(doc, nil).CheckInstanceDrawing(ctx, stops); err != nil {
		t.Fatal(err)
	}
	g, err := doc.InstanceGeometry(ctx, stops)
	if err != nil {
		t.Fatal(err)
	}
	child := figcodec.ID{Session: 58008, Local: 12371}
	source, _ := doc.Node(child)
	ed := g.Overrides[child.String()]
	if source.IndependentStrokeWeights || ed.SeparateBorder != nil {
		t.Fatal("存档已开启独立边宽")
	}
	for _, weight := range ed.BorderWidths {
		if weight == nil || *weight != 1 {
			t.Fatal("原始四边必须分别声明 1")
		}
	}
	var o figcodec.InstanceOccurrence
	if err := doc.WalkInstance(ctx, stops, func(placed figcodec.InstanceOccurrence, next func() error) error {
		if placed.Path == stops.String()+"/"+child.String() {
			o = placed
		}
		return next()
	}); err != nil {
		t.Fatal(err)
	}
	var found bool
	for i, edit := range o.Edits {
		if edit.BorderWidths[0] != nil {
			if edit.PlacementUnits() != 1 {
				t.Fatalf("意外的边框长度缩放: %v", edit.PlacementUnits())
			}
			outer := float32(3)
			o.Edits[i].BorderWidths[0] = &outer
			found = true
		}
	}
	if !found {
		t.Fatal("真实放置缺少显式边宽")
	}
	o.Layer.Kind, o.Layer.IndependentStrokeWeights = "RECTANGLE", true
	shape, err := doc.OccurrenceStrokeShape(ctx, o)
	if err != nil || shape.Sides == nil || *shape.Sides != [4]float32{3, 1, 1, 1} {
		t.Fatalf("启用后的原生各边宽度不匹配: %+v / %v", shape.Sides, err)
	}
	source.Kind, source.IndependentStrokeWeights = "ELLIPSE", true
	if err := ed.CheckOccurrenceAppearance(source, source); err == nil {
		t.Fatal("椭圆误用了矩形四边宽度")
	}

	button := figcodec.ID{Session: 53923, Local: 36617}
	g, err = doc.InstanceGeometry(ctx, button)
	if err != nil {
		t.Fatal(err)
	}
	ed = g.Overrides["53923:36942"]
	features := ed.ApplyFontFeatures([]figcodec.FontFeature{{Tag: "LIGA"}, {Tag: "KERN", Enabled: true}})
	// 当前 FIG 显式列出的标签组会覆盖旧的 LIGA，保留组之外的 KERN。
	if !slices.Contains(features, figcodec.FontFeature{Tag: "LIGA", Enabled: true}) || !slices.Contains(features, figcodec.FontFeature{Tag: "KERN", Enabled: true}) || slices.Contains(features, figcodec.FontFeature{Tag: "LIGA"}) {
		t.Fatalf("显式特性组的替换顺序无效: %+v", features)
	}
}

func TestMaterialSliderUsesTheEffectiveTrackCorners(t *testing.T) {
	ctx := t.Context()
	doc := openEffectFixture(t, "material3")
	view := NewLayoutView(doc, nil)
	root, _ := doc.Node(figcodec.ID{Session: 58008, Local: 10413})
	variables, err := view.styles.Variables(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	scope, err := variables.Scope(ctx, root.Parent)
	if err != nil {
		t.Fatal(err)
	}
	var checked bool
	err = doc.WalkInstancePlacement(ctx, root, func(o figcodec.InstanceOccurrence, children func() error) error {
		prior := scope
		before := o.Layer.ResolvedCornerRadii()
		paths := len(o.FillOutline.Paths)
		next, _, err := view.applyOccurrenceVariables(ctx, variables, &o, scope)
		if err != nil {
			return err
		}
		if o.Path == "58008:10413/58008:12383" {
			if paths != 1 || before != [4]float32{16, 2, 2, 16} || o.Layer.ResolvedCornerRadii() != [4]float32{8, 2, 2, 8} || o.FillOutline.Paths != nil {
				t.Fatalf("轨道的缓存轮廓或有效圆角不符: %d %+v %+v", paths, before, o.Layer.ResolvedCornerRadii())
			}
			checked = true
		}
		scope = next
		err = children()
		scope = prior
		return err
	})
	if err != nil || !checked {
		t.Fatalf("未验证原稿的可见滑轨: %v", err)
	}
}

func TestMaterialBadgeRetainsMatchingDerivedLimits(t *testing.T) {
	ctx := t.Context()
	doc := openEffectFixture(t, "material3")
	root := figcodec.ID{Session: 57547, Local: 1799}
	node, _ := doc.Node(root)
	g, err := doc.InstanceGeometry(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	entry := g.Derived["51592:4770"]
	if entry.Presentation["minSize"] == nil || entry.Presentation["maxSize"] == nil {
		t.Fatal("徽标缺少真实的缓存最小和最大轴")
	}
	if err := entry.CheckDerivedPresentation(node, figcodec.InstanceEdit{}, 1, false, nil); err != nil {
		t.Fatal(err)
	}
	other := float32(33)
	node.SizeLimits.MaxWidth = &other
	if err := entry.CheckDerivedPresentation(node, figcodec.InstanceEdit{}, 1, false, nil); err == nil {
		t.Fatal("激活宽度不同的缓存错误地通过验证")
	}
}

func TestMaterialChipStoredTracking(t *testing.T) {
	doc := openEffectFixture(t, "material3")
	root := figcodec.ID{Session: 53923, Local: 27885}
	layer := figcodec.ID{Session: 52040, Local: 21484}
	g, err := doc.InstanceGeometry(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	ed := g.Overrides[layer.String()]
	n, _ := doc.Node(layer)
	if track, ok := ed.Typography["textTracking"].(float32); !ok || track != 0 {
		t.Fatalf("旧间距声明未从原件读出: %v", ed.Typography["textTracking"])
	}
	if err := NewLayoutView(doc, nil).CheckInstanceDrawing(t.Context(), root); err != nil {
		t.Fatal(err)
	}
	ed.Typography = map[string]any{"letterSpacing": ed.Typography["letterSpacing"], "textTracking": ed.Typography["textTracking"]}
	if _, err := applyOccurrenceTypography(n, ed); err != nil {
		t.Fatal(err)
	}
	ed.Typography["textTracking"] = float32(1)
	if _, err := applyOccurrenceTypography(n, ed); err == nil {
		t.Fatal("与有效字距不一致的旧声明不应使用原稿字形")
	}
}

func TestMaterialNavigationIconRetainsUnchangedPlacedRadius(t *testing.T) {
	doc := openEffectFixture(t, "material3")
	ctx := t.Context()
	root := figcodec.ID{Session: 57547, Local: 4144}
	nodeID := figcodec.ID{Session: 54616, Local: 25412}
	g, err := doc.InstanceGeometry(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	g, err = doc.ResolveInstanceEditsForReview(ctx, g)
	if err != nil {
		t.Fatal(err)
	}
	ed, stored := g.Overrides[nodeID.String()], g.Derived[nodeID.String()]
	n, _ := doc.Node(nodeID)
	if ed.CornerRadius == nil || *ed.CornerRadius != 0 || n.Radius != 0 || len(stored.FillGeometry) != 1 || len(stored.StrokeGeometry) != 0 {
		t.Fatal("原件的未改变半径或填充轮廓不符")
	}
	if err := ed.CheckOccurrenceAppearanceWithGeometry(n, ed.ApplyAppearance(n, 1), stored); err != nil {
		t.Fatal(err)
	}
	prior := n
	prior.Radius = 6
	if err := ed.CheckOccurrenceAppearanceWithGeometry(prior, n, stored); err == nil {
		t.Fatal("改变圆角时误用了保存的旧填充轮廓")
	}
}

func TestMaterialDateLinePaintsOnlyItsSavedStroke(t *testing.T) {
	ctx := t.Context()
	doc := openEffectFixture(t, "material3")
	id := figcodec.ID{Session: 54504, Local: 34172}
	placed := materialTextOccurrence(t, doc, id, "54504:34172/54504:33976/52949:28096/52949:28250")
	view := NewLayoutView(doc, nil)
	builder := frameBuilder{doc: doc, layout: view, styles: view.styles}
	fills, err := view.styles.OccurrencePaints(ctx, placed, false)
	if err != nil || len(fills) != 1 || !fills[0].Bound || len(placed.FillOutline.Paths) != 0 || len(placed.StrokeOutline.Paths) != 1 {
		t.Fatalf("原稿的线条填充或描边不符: %d / %d / %v", len(placed.FillOutline.Paths), len(placed.StrokeOutline.Paths), err)
	}
	if err := builder.drawVector(ctx, placed.Layer, placed.Layer.Transform, &placed, nil, true); err != nil {
		t.Fatal(err)
	}
	if len(builder.frame.Draws) != 1 || !builder.frame.Draws[0].ShadowStroke || !slices.Equal(builder.frame.Draws[0].Encoded, placed.StrokeOutline.Paths[0].Commands) {
		t.Fatalf("线条应使用其唯一保存的描边轮廓，实际有 %d 个绘制操作", len(builder.frame.Draws))
	}
}
