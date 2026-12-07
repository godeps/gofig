package prepare

import (
	"testing"

	figcodec "github.com/godeps/gofig/codec"
)

func TestMaterialSavedVectorCornerBindingProjection(t *testing.T) {
	ctx := t.Context()
	doc := openSceneFixture(t, "material3.fig")
	id := figcodec.ID{Session: 58548, Local: 7200}
	node, found := doc.Node(id)
	if !found || node.Kind != "VECTOR" || node.StrokeAlign != "OUTSIDE" {
		t.Fatalf("Material 样例的原始描边语义不符: %v", found)
	}
	projection, err := newSceneProjection(ctx, doc)
	if err != nil {
		t.Fatal(err)
	}
	layer, err := projection.projectNode(ctx, node, false)
	if err != nil || projection.nativeBlock != "" {
		t.Fatalf("保存的外侧描边轮廓未通过原生判定: %s / %v", projection.nativeBlock, err)
	}
	binding, _ := layer["boundVariables"].(map[string]string)
	raw := layer["source"].(sourceRecord).FIG.RawNodeFields
	if binding["cornerRadius"] != "58548:7157" || raw["variableConsumptionMap"] == nil {
		t.Fatalf("可编辑的节点层圆角声明丢失: %+v", binding)
	}
	// 居中描边可能改走中心路径，不能沿用该外侧描边的兼容判定。
	resolver, err := projection.styles.Variables(ctx, projection.values.index)
	if err != nil {
		t.Fatal(err)
	}
	scope, err := resolver.Scope(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	entries, err := resolver.Entries(ctx, node)
	if err != nil {
		t.Fatal(err)
	}
	node.StrokeAlign = "CENTER"
	if err := projection.styles.CheckSavedVectorCornerBinding(ctx, node, scope, entries["CORNER_RADIUS"]); err == nil {
		t.Fatal("未知的矢量圆角绘制分支被误接受")
	}
}

func TestMaterialSavedSmoothCenterVectorProjection(t *testing.T) {
	ctx := t.Context()
	doc := openSceneFixture(t, "material3.fig")
	id := figcodec.ID{Session: 58548, Local: 7185}
	node, found := doc.Node(id)
	if !found || node.Kind != "VECTOR" || node.StrokeAlign != "CENTER" || node.Radius != 20 || node.IndependentCorners || node.CornerSmoothing != .48 {
		t.Fatal("缺少真实的居中平滑矢量样例")
	}
	scene, err := newSceneProjection(ctx, doc)
	if err != nil {
		t.Fatal(err)
	}
	layer, err := scene.projectNode(ctx, node, false)
	if err != nil || scene.nativeBlock != "" {
		t.Fatalf("真实描边存档不能原生绘制: %s / %v", scene.nativeBlock, err)
	}
	bindings, _ := layer["boundVariables"].(map[string]string)
	stroke, _ := layer["strokeGeometry"].([]map[string]any)
	if bindings["cornerRadius"] != "58548:7146" || len(stroke) != 1 || layer["source"].(sourceRecord).FIG.RawNodeFields["variableConsumptionMap"] == nil {
		t.Fatal("矢量的实际圆角绑定或已保存描边丢失")
	}
	for _, edit := range []func(*figcodec.Node){
		func(n *figcodec.Node) { n.Radius = 0 }, func(n *figcodec.Node) { n.IndependentCorners = true }, func(n *figcodec.Node) { n.CornerSmoothing = 1.5 }, func(n *figcodec.Node) { n.IsMask = true },
	} {
		changed := node
		edit(&changed)
		if err := scene.styles.CheckSavedVectorSmoothing(ctx, changed); err == nil {
			t.Fatalf("错误接纳不能证明只用源稿轮廓的矢量：%+v", changed)
		}
	}
}

func TestMaterialSavedSmoothVectorFillProjection(t *testing.T) {
	ctx := t.Context()
	doc := openSceneFixture(t, "material3.fig")
	id := figcodec.ID{Session: 58548, Local: 7203}
	node, found := doc.Node(id)
	if !found || node.Kind != "VECTOR" || node.StrokeAlign != "INSIDE" || node.Radius != 4 ||
		node.IndependentCorners || node.CornerSmoothing != .48 {
		t.Fatal("缺少 Material Shape 的平滑填充矢量")
	}
	scene, err := newSceneProjection(ctx, doc)
	if err != nil {
		t.Fatal(err)
	}
	layer, err := scene.projectNode(ctx, node, false)
	if err != nil || scene.nativeBlock != "" {
		t.Fatalf("保存的平滑填充未通过原生判定: %s / %v", scene.nativeBlock, err)
	}
	fills, _ := layer["fillGeometry"].([]map[string]any)
	strokes, _ := layer["strokeGeometry"].([]map[string]any)
	if len(fills) != 1 || len(strokes) != 0 || layer["cornerSmoothing"] != node.CornerSmoothing {
		t.Fatal("填充轮廓和节点平滑度未保留")
	}
	node.IndependentCorners = true
	if err := scene.styles.CheckSavedVectorSmoothing(ctx, node); err == nil {
		t.Fatal("未验证的独立圆角被误接受")
	}
}

func TestMaterialSourceComponentVectorRetainsStoredSmoothing(t *testing.T) {
	ctx := t.Context()
	doc := openSceneFixture(t, "material3.fig")
	source := figcodec.ID{Session: 58548, Local: 7250}
	n, _ := doc.Node(source)
	if n.Parent != (figcodec.ID{Session: 58548, Local: 7249}) || n.CornerSmoothing < .47 || n.CornerSmoothing > .49 || n.Width != 320 || n.Height != 320 {
		t.Fatal("Shape 原稿的组件矢量已变")
	}
	p, err := newSceneProjection(ctx, doc)
	if err != nil {
		t.Fatal(err)
	}
	v, err := p.projectNode(ctx, n, true)
	if err != nil || p.nativeBlock != "" {
		t.Fatalf("主组件自身不能按源轮廓展示：%s / %v", p.nativeBlock, err)
	}
	if g, _ := v["fillGeometry"].([]map[string]any); len(g) != 1 {
		t.Fatalf("主组件的保存轮廓丢失：%d", len(g))
	}
}
