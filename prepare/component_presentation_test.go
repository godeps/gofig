package prepare

import (
	"testing"

	figcodec "github.com/godeps/gofig/codec"
)

func TestInstanceSizeLimitClaimsClearBothBindings(t *testing.T) {
	p := sceneProjection{nativeOnly: true}
	original := map[string]string{"minWidth": "1:1", "minHeight": "1:2", "maxWidth": "1:3", "maxHeight": "1:4"}
	scales := map[string]float64{"minWidth": 1, "minHeight": 1, "maxWidth": 2, "maxHeight": 2}
	layer := map[string]any{"boundVariables": original, "variableBindingScales": scales}
	claims := p.projectInstancePresentation(layer, figcodec.Node{}, map[string]any{
		"maxSize": map[string]any{"value": map[string]any{"x": float32(180), "y": float32(0)}},
	}, 2)
	bindings := layer["boundVariables"].(map[string]string)
	effectiveScales := layer["variableBindingScales"].(map[string]float64)
	for _, axis := range []string{"maxWidth", "maxHeight"} {
		_, stillBound := bindings[axis]
		_, stillScaled := effectiveScales[axis]
		if stillBound || stillScaled || original[axis] == "" || scales[axis] != 2 {
			t.Fatalf("显式最大值没有清除放置绑定或改写了源声明: %s", axis)
		}
		cleared := false
		for _, claim := range claims {
			cleared = cleared || claim[0] == "boundVariables/"+axis && claim[1] == nil
		}
		if !cleared {
			t.Fatalf("缺少 %s 的清除声明", axis)
		}
	}
	if p.nativeBlock != "" || layer["maxWidth"] != float32(360) || layer["maxHeight"] != float32(0) ||
		bindings["minWidth"] != "1:1" || bindings["minHeight"] != "1:2" {
		t.Fatalf("尺寸限制与绑定来源不符: %v / %s", layer, p.nativeBlock)
	}
}

func TestMaterialAppBarsProjectsExplicitMaxSizeClear(t *testing.T) {
	ctx := t.Context()
	doc := openSceneFixture(t, "material3.fig")
	owner, master := figcodec.ID{Session: 58116, Local: 19769}, figcodec.ID{Session: 52977, Local: 33948}
	node, _ := doc.Node(owner)
	definition, _ := doc.Node(master)
	geometry, err := doc.InstanceGeometry(ctx, owner)
	if err != nil {
		t.Fatal(err)
	}
	scene, err := newSceneProjection(ctx, doc)
	if err != nil {
		t.Fatal(err)
	}
	scene.nativeOnly = true
	scene.nodes[master], err = scene.projectNode(ctx, definition, true)
	if err != nil {
		t.Fatal(err)
	}
	layer, err := scene.projectNode(ctx, node, true)
	if err != nil {
		t.Fatal(err)
	}
	if err := scene.inheritComponentEdits(ctx, layer, &node, definition, false, geometry.Scale); err != nil {
		t.Fatal(err)
	}
	if layer["maxWidth"] != float32(720) {
		t.Fatalf("清除前缺少母版最大宽度: %v", layer["maxWidth"])
	}
	layer["componentScale"] = geometry.Scale
	edits, err := scene.projectInstanceRootEdit(ctx, layer, node, geometry.Overrides[master.String()], geometry.Derived[master.String()])
	if err != nil || scene.nativeBlock != "" {
		t.Fatalf("放置的尺寸覆盖被拒绝: %v / %s", err, scene.nativeBlock)
	}
	axes := map[string]any{}
	for _, entry := range edits {
		axes[entry[0].(string)] = entry[1]
	}
	for _, axis := range []string{"maxWidth", "maxHeight"} {
		if value, declared := axes[axis]; !declared || value != nil || layer[axis] != nil {
			t.Fatalf("准备包未把 %s 的清除保留为显式覆盖: %v", axis, value)
		}
	}
	if layer["width"] != float64(292) || layer["height"] != float64(56) || scene.nodes[master]["maxWidth"] != float32(720) {
		t.Fatal("准备放置时改写了保存尺寸或母版限制")
	}
}

func TestOccurrenceSizeClaimsUseNativePlacementUnits(t *testing.T) {
	fields := map[string]any{"maxSize": map[string]any{"value": map[string]any{"x": float32(60), "y": float32(0)}}}
	for _, test := range []struct {
		name       string
		nativeOnly bool
		width      float32
	}{
		{"审阅", false, 60},
		{"原生", true, 90},
	} {
		t.Run(test.name, func(t *testing.T) {
			scene := sceneProjection{nativeOnly: test.nativeOnly}
			layer := map[string]any{"boundVariables": map[string]string{"maxWidth": "2:3"}}
			claims := scene.projectInstancePresentation(layer, figcodec.Node{}, fields, 1.5)
			if layer["maxWidth"] != test.width || layer["maxHeight"] != float32(0) || scene.nativeBlock != "" {
				t.Fatalf("放置的尺寸度量或覆盖声明不符: %v / %v / %s", layer, claims, scene.nativeBlock)
			}
			_, bound := layer["boundVariables"].(map[string]string)["maxWidth"]
			if bound == test.nativeOnly {
				t.Fatalf("放置的最大宽度绑定与投影模式不符: %v", layer)
			}
			layer["source"] = sourceRecord{Format: "fig", FIG: sourceFIG{RawNodeFields: fields}}
			placed := occurrenceSource(figcodec.Node{}, layer, scene.occurrenceMetadataKeys()...)
			if _, present := placed.FIG.RawNodeFields["maxSize"]; present != test.nativeOnly {
				t.Fatalf("放置的原始尺寸记录与投影范围不符: %v", placed.FIG.RawNodeFields)
			}
		})
	}
}

func TestMaterialCarouselPlacedAspectRatioClaim(t *testing.T) {
	ctx := t.Context()
	doc := openSceneFixture(t, "material3.fig")
	id := figcodec.ID{Session: 58973, Local: 3143}
	node, found := doc.Node(id)
	if !found || node.Kind != "INSTANCE" || node.LayoutAlign != "STRETCH" {
		t.Fatal("缺少 Carousel 的拉伸子项")
	}
	geometry, err := doc.InstanceGeometry(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	root := geometry.Definition.String()
	claim, saved := geometry.Overrides[root], geometry.Derived[root]
	ratio := figcodec.AspectRatioTarget{X: 364, Y: 205}
	if node.TargetAspectRatio == nil || *node.TargetAspectRatio != ratio ||
		node.EnforcedAspectRatio() != float64(ratio.X)/float64(ratio.Y) || saved.Size == nil || claim.Size == nil ||
		*saved.Size != *claim.Size || *saved.Size != [2]float32{node.Width, node.Height} ||
		node.Width != float32(float64(node.Height)*node.EnforcedAspectRatio()) {
		t.Fatal("宽高比锁及按该比率保存的放置尺寸不匹配")
	}
	scene, err := newSceneProjection(ctx, doc)
	if err != nil {
		t.Fatal(err)
	}
	layer, err := scene.projectNode(ctx, node, false)
	if err != nil || scene.nativeBlock != "" {
		t.Fatalf("放置层检查不通过: %s / %v", scene.nativeBlock, err)
	}
	edits, err := scene.projectInstanceRootEdit(ctx, layer, node, claim, saved)
	if err != nil || scene.nativeBlock != "" {
		t.Fatalf("重复的宽高比锁覆盖被拒绝: %s / %v", scene.nativeBlock, err)
	}
	var retained bool
	for _, entry := range edits {
		if entry[0] == "targetAspectRatio" {
			value, _ := entry[1].(map[string]float32)
			retained = value["x"] == ratio.X && value["y"] == ratio.Y
		}
	}
	if !retained {
		t.Fatal("宽高比锁的显式覆盖声明丢失")
	}
	node.TargetAspectRatio = &figcodec.AspectRatioTarget{X: 1, Y: 1}
	if err := claim.CheckOccurrenceLayout(claim.ApplyLayout(node, 1)); err == nil {
		t.Fatal("改变有效宽高比的覆盖被误接受")
	}
	if err := (figcodec.InstanceEdit{Presentation: claim.Presentation}).CheckDerivedPresentation(node, claim, 1, false, nil); err == nil {
		t.Fatal("改变有效宽高比的派生展示值被误接受")
	}
}

func TestMaterialToolbarVectorPreservesLockMode(t *testing.T) {
	ctx := t.Context()
	doc := openSceneFixture(t, "material3.fig")
	root := figcodec.ID{Session: 58694, Local: 33962}
	source := figcodec.ID{Session: 54616, Local: 25410}
	g, err := doc.InstanceGeometry(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	g, err = doc.ResolveInstanceEdits(ctx, g)
	if err != nil {
		t.Fatal(err)
	}
	field := g.Overrides[source.String()].Presentation
	if field["lockMode"] != "ALL" {
		t.Fatalf("原稿工具栏的矢量锁声明不同：%v", field)
	}
	n, _ := doc.Node(source)
	p := sceneProjection{document: doc}
	layer := map[string]any{}
	if _, err := p.projectInstanceEdit(ctx, layer, n, root, figcodec.InstanceEdit{Presentation: field}, figcodec.InstanceEdit{}, false, 1); err != nil {
		t.Fatal(err)
	}
	if p.nativeBlock != "" || occurrenceSource(n, layer).FIG.RawNodeFields["lockMode"] != "ALL" {
		t.Fatalf("矢量放置锁没有保留：%v %s", layer["source"], p.nativeBlock)
	}
	p.projectInstancePresentation(layer, n, map[string]any{"lockMode": "UNKNOWN"}, 1)
	if p.nativeBlock == "" {
		t.Fatal("不可识别的编辑器锁模式没有保留兼容性诊断")
	}
}

func TestMaterialUtilityStoredExportBackground(t *testing.T) {
	ctx := t.Context()
	doc := openSceneFixture(t, "material3.fig")
	root := figcodec.ID{Session: 52515, Local: 33928}
	g, err := doc.InstanceGeometry(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	node, _ := doc.Node(root)
	field := g.Overrides["54616:25527"].Presentation
	if field["exportBackgroundDisabled"] != false {
		t.Fatalf("源图标没有显式开启导出背景: %+v", field)
	}
	p := sceneProjection{document: doc}
	layer := map[string]any{}
	if _, err := p.projectInstanceEdit(ctx, layer, node, root, figcodec.InstanceEdit{Presentation: field}, figcodec.InstanceEdit{}, false, 1); err != nil {
		t.Fatal(err)
	}
	if p.nativeBlock != "" || occurrenceSource(node, layer).FIG.RawNodeFields["exportBackgroundDisabled"] != false {
		t.Fatalf("源导出声明未保留: %v / %s", layer["source"], p.nativeBlock)
	}
	p.projectInstancePresentation(layer, node, map[string]any{"exportBackgroundDisabled": true}, 1)
	if p.nativeBlock == "" {
		t.Fatal("未实现的图层导出不应绕过检查")
	}
}
