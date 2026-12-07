package prepare

import (
	"github.com/godeps/gofig/internal/testfixture"

	"bytes"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"image"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/godeps/gofig/bundle"
	figcodec "github.com/godeps/gofig/codec"
)

func TestPreparedPNGAndTextMatchTransport(t *testing.T) {
	ctx := t.Context()
	source := writePoster(t, ctx)
	target := filepath.Join(t.TempDir(), "out")
	manifest, err := Prepare(ctx, source, target)
	if err != nil {
		t.Fatal(err)
	}
	if manifest.ParserVersion != bundle.GoParserVersion || len(manifest.Pages) != 1 ||
		len(manifest.Assets) != 1 || manifest.TotalNodes != 4 || manifest.Pages[0].NodeCount != 4 {
		t.Fatalf("准备包清单不符: %+v", manifest)
	}
	objects := make(map[string]bundle.Object)
	for _, object := range manifest.Objects {
		data, err := os.ReadFile(filepath.Join(target, object.Path))
		if err != nil || bundle.Digest(data) != object.SHA256 {
			t.Fatalf("准备包对象摘要不符 %s: %v", object.ID, err)
		}
		objects[object.ID] = object
	}
	pageResult := struct {
		Chunks []string `json:"chunks"`
	}{}
	readObject(t, &pageResult, target, objects[manifest.Pages[0].ObjectID])
	var foundTitle, foundImage bool
	for _, id := range pageResult.Chunks {
		var chunks struct {
			Nodes [][2]jsontext.Value `json:"nodes"`
		}
		readObject(t, &chunks, target, objects[id])
		for _, entry := range chunks.Nodes {
			var node struct {
				Type  string `json:"type"`
				Text  string `json:"text"`
				Fills []struct {
					Type      string `json:"type"`
					ImageHash string `json:"imageHash"`
				} `json:"fills"`
			}
			if err := json.Unmarshal(entry[1], &node); err != nil {
				t.Fatal(err)
			}
			foundTitle = foundTitle || node.Type == "TEXT" && node.Text == "独立文字层"
			foundImage = foundImage || node.Type == "RECTANGLE" && len(node.Fills) == 1 &&
				node.Fills[0].Type == "IMAGE" && node.Fills[0].ImageHash == manifest.Assets[0].ID
		}
	}
	if !foundTitle || !foundImage {
		t.Fatal("准备包缺少独立文字层或原始素材")
	}
}

func TestPageChunksReuseCanonicalLayerSequences(t *testing.T) {
	writer := preparedWriter{ctx: t.Context(), directory: t.TempDir(), ids: make(map[string]bool),
		nodeChunks: make(map[chunkStart][]writtenChunk)}
	layer := func(id string) preparedEntry {
		return preparedEntry{id, map[string]any{"id": id, "type": "FRAME"}}
	}
	a, b, c, d := layer("a"), layer("b"), layer("c"), layer("d")
	first, err := writer.writeChunks([]preparedEntry{b, c})
	if err != nil || len(first) != 1 {
		t.Fatalf("无法写入首个页面片段: %v / %v", first, err)
	}
	second, err := writer.writeChunks([]preparedEntry{a, b, c, d})
	if err != nil || len(second) != 3 || second[1] != first[0] || len(writer.objects) != 3 {
		t.Fatalf("重复的组件图层没有引用同一对象: %v / %v", second, err)
	}
	third, err := writer.writeChunks([]preparedEntry{c, b})
	if err != nil || len(third) != 1 || third[0] == first[0] {
		t.Fatalf("不同顺序的图层复用了错误的组件对象: %v / %v", third, err)
	}
}

func TestProjectionPreservesContentSizedLayout(t *testing.T) {
	ctx := t.Context()
	doc, err := figcodec.NewDocument(ctx, "布局")
	if err != nil {
		t.Fatal(err)
	}
	frame, err := doc.AddLayer(ctx, figcodec.LayerSpec{
		Parent: doc.Pages()[0], Kind: "FRAME", Bounds: figcodec.Bounds{X: 20, Y: 40, Width: 60, Height: 80},
		Solid: &figcodec.Color{R: 1, A: 1},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := doc.SetStackLayout(ctx, frame, figcodec.StackLayout{
		Direction: "HORIZONTAL", PrimarySize: "FIXED", CounterSize: "RESIZE_TO_FIT_WITH_IMPLICIT_SIZE",
		Flow: "RTL", Wrap: true, ReverseZIndex: true,
	}); err != nil {
		t.Fatal(err)
	}
	child, err := doc.AddLayer(ctx, figcodec.LayerSpec{
		Parent: frame, Kind: "RECTANGLE", Bounds: figcodec.Bounds{Width: 20, Height: 30},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := doc.SetStackChildAlign(ctx, child, "CENTER"); err != nil {
		t.Fatal(err)
	}
	projection, err := project(ctx, doc)
	if err != nil {
		t.Fatal(err)
	}
	layer := make(map[string]any)
	completeNode(layer, projection.nodes[frame], projection.defaults)
	derived, _ := layer["derivedLayout"].(map[string]any)
	if layer["primaryAxisSizing"] != "FIXED" || layer["counterAxisSizing"] != "HUG" ||
		layer["layoutWrap"] != "WRAP" || layer["layoutDirection"] != "RTL" || layer["itemReverseZIndex"] != true ||
		derived["x"] != float64(20) || derived["height"] != float64(80) ||
		projection.nodes[child]["layoutAlignSelf"] != "CENTER" {
		t.Fatalf("准备场景丢失自动布局属性: %+v", layer)
	}
	if err := CheckCompatibility(ctx, doc); err != nil {
		t.Fatalf("有效的自动布局无法通过原生门禁: %v", err)
	}
}

func TestProjectionPreservesComponentVariantAndSlotMetadata(t *testing.T) {
	guid := func(local uint32) map[string]any {
		return map[string]any{"sessionID": uint32(42), "localID": local}
	}
	fields := map[string]any{
		"componentPropDefs": []any{
			map[string]any{"id": guid(1), "name": "State", "type": "VARIANT",
				"preferredValues": map[string]any{"stringValues": []any{"Off", "On"}}},
			map[string]any{"id": guid(2), "name": "Content", "type": "SLOT",
				"slotPropConfig": map[string]any{"stretchChildOnInsert": true, "maxChildren": uint32(3)}},
		},
		"variantPropSpecs":  []any{map[string]any{"propDefId": guid(1), "value": "On"}},
		"componentPropRefs": []any{map[string]any{"defID": guid(2), "componentPropNodeField": "SLOT_CONTENT_ID"}},
		"componentPropAssignments": []any{
			map[string]any{"defID": guid(3), "value": map[string]any{"boolValue": false}},
			map[string]any{"defID": guid(4), "varValue": map[string]any{"value": map[string]any{"textValue": "说明"}}},
		},
	}
	layer := map[string]any{"type": "COMPONENT_SET", "name": "Variant library"}
	projectComponentMetadata(layer, fields)
	if !hasVariantDefinition(fields["componentPropDefs"]) ||
		!reflect.DeepEqual(layer["componentPropertyValues"], map[string]string{"State": "On"}) ||
		!reflect.DeepEqual(layer["componentPropertyAssignments"], map[string]string{"42:3": "false", "42:4": "说明"}) ||
		!reflect.DeepEqual(layer["componentPropertyReferences"], []map[string]string{{"propertyId": "42:2", "field": "SLOT_CONTENT"}}) {
		t.Fatalf("组件属性未保留原生含义: %+v", layer)
	}
	definitions := layer["componentPropertyDefinitions"].([]map[string]any)
	want := map[string]any{
		"displayEmptyByDefault": false, "allowPreferredValuesOnly": false,
		"stretchChildOnInsert": true, "maxChildren": uint32(3),
	}
	if len(definitions) != 2 || !reflect.DeepEqual(definitions[1]["slotSettings"], want) {
		t.Fatalf("组件插槽配置不符: %+v", definitions)
	}
}

func TestPreparedPageIncludesEveryVariantOfReferencedComponent(t *testing.T) {
	ctx := t.Context()
	doc, err := figcodec.NewDocument(ctx, "组件引用")
	if err != nil {
		t.Fatal(err)
	}
	add := func(parent figcodec.ID) figcodec.ID {
		t.Helper()
		id, err := doc.AddLayer(ctx, figcodec.LayerSpec{Parent: parent, Kind: "FRAME", Bounds: figcodec.Bounds{Width: 20, Height: 20}})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	page := doc.Pages()[0]
	visible, set, unrelated := add(page), add(page), add(page)
	active, inactive := add(set), add(set)
	instance, clone := add(visible), add(visible)
	setStyle := add(page)
	scene, err := project(ctx, doc)
	if err != nil {
		t.Fatal(err)
	}
	scene.nodes[page]["childIds"] = []string{visible.String()}
	scene.nodes[set]["type"] = "COMPONENT_SET"
	scene.nodes[active]["type"], scene.nodes[inactive]["type"] = "COMPONENT", "COMPONENT"
	scene.nodes[instance]["type"], scene.nodes[instance]["componentId"] = "INSTANCE", active.String()
	scene.nodes[clone]["componentId"] = unrelated.String()
	scene.styleDeps = map[figcodec.ID][]figcodec.ID{set: {setStyle}}
	seen := make(map[any]bool)
	for _, entry := range scene.publicationPages().pageNodes(page) {
		if seen[entry[0]] {
			t.Fatalf("页面包含重复的图层 %v", entry[0])
		}
		seen[entry[0]] = true
	}
	if !seen[set.String()] || !seen[active.String()] || !seen[inactive.String()] || seen[unrelated.String()] {
		t.Fatalf("页面组件依赖不完整或包含非实例来源: %v", seen)
	}
	scene.large = true
	clear(seen)
	for _, entry := range scene.publicationPages().pageNodes(page) {
		seen[entry[0]] = true
	}
	if !seen[set.String()] || !seen[active.String()] || seen[inactive.String()] || seen[unrelated.String()] {
		t.Fatalf("大稿审阅页引入了未使用的变体或遗漏活动变体: %v", seen)
	}
	if !seen[setStyle.String()] {
		t.Fatal("missing the referenced style of the active variant's ancestor")
	}
	if !slices.Equal(scene.nodes[set]["childIds"].([]string), []string{active.String(), inactive.String()}) {
		t.Fatal("大稿变体目录顺序发生改变")
	}
	scene.nodes[page]["childIds"] = []string{set.String(), visible.String()}
	clear(seen)
	for _, entry := range scene.publicationPages().pageNodes(page) {
		seen[entry[0]] = true
	}
	if !seen[inactive.String()] || !seen[active.String()] || !seen[instance.String()] {
		t.Fatal("打开定义所在页后未读回完整变体")
	}
}

func TestProjectionResolvesSharedTextAndPaintStyles(t *testing.T) {
	doc := openSceneFixture(t, "material3.fig")
	textStyleID := figcodec.ID{Session: 53699, Local: 36024}
	fillStyleID := figcodec.ID{Session: 283, Local: 8890}
	glyphMetrics := figcodec.TextLength{Unit: "PIXELS", Value: 24}
	scene := &sceneProjection{styles: figcodec.NewStyleResolver(doc)}
	ref := func(id figcodec.ID) map[string]any {
		return map[string]any{"guid": map[string]any{"sessionID": id.Session, "localID": id.Local}}
	}
	title := figcodec.Node{Kind: "TEXT", ID: figcodec.ID{Session: 42, Local: 3}, Text: "独立文字", FontSize: 12}
	raw := map[string]any{"styleIdForText": ref(textStyleID), "styleIdForFill": ref(fillStyleID)}
	ids, sources, err := scene.applyStyleReferences(t.Context(), &title, raw)
	if err != nil || ids["textStyleId"] != textStyleID || ids["fillStyleId"] != fillStyleID ||
		sources.fill != fillStyleID || sources.stroke != title.ID || title.FontFamily != "Roboto" || title.FontSize != 16 || title.LineHeight != glyphMetrics ||
		title.Text != "独立文字" || raw["fontSize"] != float32(16) || scene.nativeBlock != "" {
		t.Fatalf("共享样式没有保留引用或解析图层属性: %+v %+v %+v %v", title, ids, sources, err)
	}
}

func TestProjectionAppliesParameterBindingPrecedenceAndUnits(t *testing.T) {
	fontID := figcodec.ID{Session: 42, Local: 1}
	opacityID := figcodec.ID{Session: 42, Local: 2}
	index, err := figcodec.IndexVariables([]figcodec.VariableResource{
		{ID: fontID, Kind: "VARIABLE"}, {ID: opacityID, Kind: "VARIABLE"},
	})
	if err != nil {
		t.Fatal(err)
	}
	alias := func(id figcodec.ID) map[string]any {
		return map[string]any{"dataType": "ALIAS", "value": map[string]any{
			"alias": map[string]any{"guid": map[string]any{"sessionID": id.Session, "localID": id.Local}},
		}}
	}
	entry := func(field string, data any) map[string]any {
		return map[string]any{"variableField": field, "variableData": data}
	}
	expression := map[string]any{"dataType": "EXPRESSION", "value": map[string]any{
		"expressionValue": map[string]any{"expressionFunction": "MULTIPLY", "expressionArguments": []any{
			alias(opacityID), map[string]any{"value": map[string]any{"floatValue": float32(2)}},
		}},
	}}
	scene := &sceneProjection{values: &preparedVariables{index: index}}
	bindings, scales, err := scene.projectVariableBindings(map[string]any{
		"variableConsumptionMap": map[string]any{"entries": []any{
			entry("FONT_SIZE", alias(fontID)), entry("OPACITY", alias(fontID)),
		}},
		"parameterConsumptionMap": map[string]any{"entries": []any{
			entry("FONT_SIZE", map[string]any{"dataType": "FLOAT"}), entry("OPACITY", expression),
		}},
	})
	if err != nil || !reflect.DeepEqual(bindings, map[string]string{"opacity": opacityID.String()}) ||
		!reflect.DeepEqual(scales, map[string]float64{"opacity": 0.02}) {
		t.Fatalf("现代参数覆盖和百分比单位不符: %+v %+v %v", bindings, scales, err)
	}
}

func TestInstanceTextKeepsLiteralClaimAndEffectiveVariable(t *testing.T) {
	ctx := t.Context()
	doc := openSceneFixture(t, "variable-override-precedence.fig")
	values, err := projectVariables(ctx, doc)
	if err != nil {
		t.Fatal(err)
	}
	owner := figcodec.ID{Session: 9, Local: 1466}
	source := figcodec.ID{Session: 9, Local: 1462}
	geometry, err := doc.InstanceGeometry(ctx, owner)
	if err != nil {
		t.Fatal(err)
	}
	node, _ := doc.Node(source)
	scene := &sceneProjection{document: doc, values: values}
	layer := make(map[string]any)
	claims, err := scene.projectInstanceEdit(ctx, layer, node, owner, geometry.Overrides[source.String()], geometry.Derived[source.String()], false, 1)
	if err != nil || len(claims) != 5 || claims[0] != (preparedEntry{"text", "Learn more"}) ||
		claims[3] != (preparedEntry{"boundVariables/text", "9:1461"}) || layer["text"] != "Button-sm" ||
		!reflect.DeepEqual(layer["boundVariables"], map[string]string{"text": "9:1461"}) || scene.nativeBlock == "" {
		t.Fatalf("实例文字覆盖丢失字面值或变量优先级: %+v %+v %v", claims, layer["text"], err)
	}
	outer, err := doc.InstanceGeometry(ctx, figcodec.ID{Session: 9, Local: 1469})
	paths := outer.Derived[owner.String()].FillGeometry
	if err != nil || len(paths) != 1 || len(paths[0].Commands) == 0 {
		t.Fatalf("实例派生填充路径未从 FIG 读出: %v", err)
	}
}

func TestGoldPreviewUsesOverrideKeysForPaintAndSize(t *testing.T) {
	ctx := t.Context()
	doc := openSceneFixture(t, "gold-preview.fig")
	owner := figcodec.ID{Session: 1, Local: 78}
	geometry, err := doc.InstanceGeometry(ctx, owner)
	if err != nil {
		t.Fatal(err)
	}
	geometry, err = doc.ResolveInstanceEdits(ctx, geometry)
	if err != nil {
		t.Fatal(err)
	}
	values, err := projectVariables(ctx, doc)
	if err != nil {
		t.Fatal(err)
	}
	scene := &sceneProjection{document: doc, values: values, styles: figcodec.NewStyleResolver(doc)}
	var paints, size bool
	for key, change := range geometry.Overrides {
		id, err := figcodec.ParseID(key)
		if err != nil {
			t.Fatal(err)
		}
		node, found := doc.Node(id)
		if !found || node.OverrideKey == nil || len(change.Path) != 1 || *node.OverrideKey != change.Path[0] || node.ID == change.Path[0] {
			t.Fatalf("覆盖键没有指向源图层: %+v / %+v", node, change.Path)
		}
		layer := map[string]any{"id": id.String(), "fillStyleId": "previous-style", "boundVariables": map[string]string{"fills/0/color": "old-variable"}}
		// 子层进入属性投影前已应用作者的局部尺寸，与 expandInstances 的放置顺序一致。
		placed := change.Place(node, 1)
		claims, err := scene.projectInstanceEdit(ctx, layer, placed, owner, change, geometry.Derived[key], false, 1)
		if err != nil {
			t.Fatal(err)
		}
		claimed := make(map[any]any)
		for _, claim := range claims {
			claimed[claim[0]] = claim[1]
		}
		if change.FillStyle != nil {
			fills, _ := layer["fills"].([]map[string]any)
			strokes, _ := layer["strokes"].([]map[string]any)
			_, clearClaim := claimed["fillStyleId"]
			_, strokeBindingClaim := claimed["boundVariables/strokes/0/color"]
			if !clearClaim || !strokeBindingClaim || layer["fillStyleId"] != nil || len(fills) != 0 || len(strokes) != 1 || strokes[0]["type"] != "SOLID" || layer["boundVariables"].(map[string]string)["fills/0/color"] != "" {
				t.Fatalf("清除填充样式及描边覆盖的结果不符: %+v / %+v", layer, claims)
			}
			paints = true
		}
		if change.Size != nil {
			if claimed["width"] != float64(16) || claimed["height"] != float64(16) {
				t.Fatalf("尺寸覆盖不符: %+v", claims)
			}
			size = true
		}
	}
	if !paints || !size {
		t.Fatal("Gold Preview 实例缺少颜色及尺寸覆盖")
	}
}

func TestGoldPreviewScaledRootUsesSavedPlacementSize(t *testing.T) {
	ctx := t.Context()
	doc := openSceneFixture(t, "gold-preview.fig")
	id := figcodec.ID{Session: 1, Local: 3503}
	node, _ := doc.Node(id)
	geometry, err := doc.InstanceGeometry(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	geometry, err = doc.ResolveInstanceEditsForReview(ctx, geometry)
	if err != nil {
		t.Fatal(err)
	}
	edit := geometry.Overrides[geometry.Definition.String()]
	if edit.Size == nil || (*edit.Size)[0] == node.Width || geometry.Scale == 1 || !node.HasSize {
		t.Fatal("样稿失去了缩放前覆盖和实例放置尺寸的差异")
	}
	scene := &sceneProjection{document: doc}
	layer := make(map[string]any)
	if _, err := scene.projectInstanceRootEdit(ctx, layer, node, figcodec.InstanceEdit{Size: edit.Size}, geometry.Derived[geometry.Definition.String()]); err != nil {
		t.Fatal(err)
	}
	if layer["width"] != float64(node.Width) || layer["height"] != float64(node.Height) {
		t.Fatalf("根实例没有保留放置后的实际尺寸: %v x %v", layer["width"], layer["height"])
	}
}

func TestGoldPreviewBadgeKeepsInheritedStrokePath(t *testing.T) {
	ctx := t.Context()
	doc := openSceneFixture(t, "gold-preview.fig")
	placed, _ := doc.Node(figcodec.ID{Session: 1, Local: 1058})
	definition, _ := doc.Node(placed.MainSymbol)
	scene, err := newSceneProjection(ctx, doc)
	if err != nil {
		t.Fatal(err)
	}
	scene.nodes[definition.ID], err = scene.projectNode(ctx, definition, false)
	if err != nil {
		t.Fatal(err)
	}
	layer, err := scene.projectNode(ctx, placed, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := scene.inheritComponentEdits(ctx, layer, &placed, definition, false, 1); err != nil {
		t.Fatal(err)
	}
	paths, _ := layer["strokeGeometry"].([]map[string]any)
	if len(paths) != 1 || !reflect.DeepEqual(paths, scene.nodes[definition.ID]["strokeGeometry"]) {
		t.Fatal("徽章实例丢失了主组件的原始描边路径")
	}
}

func TestGoldPreviewNestedStrokeUsesVariableOpacityAndKeepsClaim(t *testing.T) {
	doc := openSceneFixture(t, "gold-preview.fig")
	scene, err := project(t.Context(), doc)
	if err != nil {
		t.Fatal(err)
	}
	checks := []struct {
		id    uint32
		field string
		want  float64
	}{
		{1086, "opacity", 0.5},
		{1521, "paddingLeft", 48},
		{1840, "topLeftRadius", 999},
	}
	for _, check := range checks {
		layer := scene.nodes[figcodec.ID{Session: 1, Local: check.id}]
		if got := layer[check.field]; got != check.want {
			t.Errorf("实例 1:%d 的有效 %s 为 %v，预期 %v", check.id, check.field, got, check.want)
		}
	}
	if exports := scene.nodes[figcodec.ID{Session: 1, Local: 3471}]["exportSettings"].([]map[string]any); len(exports) != 1 || exports[0]["format"] != "svg" {
		t.Fatalf("实例没有继承主组件的 SVG 导出设置: %v", exports)
	}
	scaled := scene.nodes[figcodec.ID{Session: 1, Local: 3503}]
	children, _ := preparedChildIDs(scaled)
	child := scene.nodes[children[0]]
	factor := float64(scaled["componentScale"].(float32))
	if scaled["paddingLeft"] != float64(float32(10*factor)) || child["itemSpacing"] != 10*factor || child["variableBindingScales"].(map[string]float64)["itemSpacing"] != factor {
		t.Fatalf("缩放实例使用了未缩放的间距: %v / %v", scaled["paddingLeft"], child["itemSpacing"])
	}
	layer := scene.nodes[figcodec.ID{Session: 1, Local: 3491}]
	for _, position := range []int{0, 1, 0, 0} {
		children := layer["childIds"].([]string)
		if position >= len(children) {
			t.Fatal("缺少 Gold Preview 的嵌套图标图层")
		}
		id, err := figcodec.ParseID(children[position])
		if err != nil {
			t.Fatal(err)
		}
		layer = scene.nodes[id]
	}
	if layer["name"] != "_icon-xs" {
		t.Fatalf("预期图标图层，实际为 %v", layer["name"])
	}
	binding := layer["boundVariables"].(map[string]string)["strokes/0/color"]
	strokes := layer["strokes"].([]map[string]any)
	if binding != "1:104" || len(strokes) != 1 || strokes[0]["opacity"] != float64(0) {
		t.Fatalf("描边应使用透明颜色变量 1:104: %s / %v", binding, strokes)
	}
	self := layer["instanceOverrides"].(map[string]any)["self"].(map[string]any)["entries"].([]preparedEntry)
	for _, claim := range self {
		if claim[0] != "strokes" {
			continue
		}
		original := claim[1].([]map[string]any)
		if len(original) != 1 || original[0]["opacity"] != float64(1) {
			t.Fatalf("描边覆盖应保留稿件保存的不透明值: %v", original)
		}
		return
	}
	t.Fatal("缺少图标实例自己的描边覆盖")
}

func TestGoldPreviewResolvesNestedOccurrencePath(t *testing.T) {
	ctx := t.Context()
	doc := openSceneFixture(t, "gold-preview.fig")
	geometry, err := doc.InstanceGeometry(ctx, figcodec.ID{Session: 1, Local: 193})
	if err != nil {
		t.Fatal(err)
	}
	geometry, err = doc.ResolveInstanceEdits(ctx, geometry)
	if err != nil {
		t.Fatal(err)
	}
	for key, edit := range geometry.Overrides {
		if figcodec.InstancePathKey(edit.Path) != "4319:56537/52594:27100" {
			continue
		}
		head, raw, split := strings.Cut(key, "/")
		id, err := figcodec.ParseID(head)
		sourceID, sourceErr := figcodec.ParseID(raw)
		node, _ := doc.Node(id)
		source, _ := doc.Node(sourceID)
		if !split || err != nil || sourceErr != nil || node.Kind != "INSTANCE" || source.OverrideKey == nil || *source.OverrideKey != edit.Path[1] {
			t.Fatalf("嵌套覆盖未保留放置实例与源图层: %q: %+v / %+v", key, node, source)
		}
		return
	}
	t.Fatal("未找到 Gold Preview 的真实嵌套覆盖")
}

func TestGoldPreviewRoutesSwappedInstanceChildren(t *testing.T) {
	ctx := t.Context()
	doc := openSceneFixture(t, "gold-preview.fig")
	id, _ := figcodec.ParseID("1:1687")
	geometry, err := doc.InstanceGeometry(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	resolved, err := doc.ResolveInstanceEdits(ctx, geometry)
	if err != nil {
		t.Fatal(err)
	}
	swap := resolved.Overrides["1:1608"].Replacement
	if swap == nil || swap.String() != "1:1609" || resolved.Definition != geometry.Definition {
		t.Fatalf("嵌套替换改变了外层实例或匹配到错误主组件: %v / %s", swap, resolved.Definition)
	}
	for _, key := range []string{"1:1608/1:1610", "1:1608/1:1611", "1:1608/1:1612"} {
		if resolved.Overrides[key].StrokePaints == nil || resolved.Derived[key].StrokeGeometry == nil {
			t.Fatalf("替换后子层的描边或派生路径未落到 %s", key)
		}
	}
	duplicate, _ := figcodec.ParseID("1:1688")
	geometry, err = doc.InstanceGeometry(ctx, duplicate)
	if err != nil {
		t.Fatal(err)
	}
	resolved, err = doc.ResolveInstanceEdits(ctx, geometry)
	if err != nil {
		t.Fatal(err)
	}
	edit := resolved.Overrides["1:1608"]
	if edit.Replacement == nil || edit.Replacement.String() != "1:1613" || edit.Size == nil || edit.OverrideLevel == nil {
		t.Fatalf("同一图层上分别保存的组件替换和尺寸没有合并: %+v", edit)
	}
	outer, _ := figcodec.ParseID("1:1724")
	geometry, err = doc.InstanceGeometry(ctx, outer)
	if err != nil {
		t.Fatal(err)
	}
	resolved, err = doc.ResolveInstanceEdits(ctx, geometry)
	if err != nil {
		t.Fatal(err)
	}
	if len(resolved.Derived["1:1687/1:1608/1:1610"].StrokeGeometry) == 0 {
		t.Fatal("外层实例的派生轮廓未匹配内层源实例已替换的组件")
	}
	badge, _ := figcodec.ParseID("1:1779")
	geometry, err = doc.InstanceGeometry(ctx, badge)
	if err != nil {
		t.Fatal(err)
	}
	resolved, err = doc.ResolveInstanceEdits(ctx, geometry)
	if err != nil {
		t.Fatal(err)
	}
	if resolved.PropertyReplacements["1:936/1:768"].String() != "1:1759" ||
		len(resolved.Derived["1:936/1:768/1:1760"].FillGeometry) == 0 {
		t.Fatal("组件属性的 Avatar 替换没有使用新组件的源轮廓")
	}
}

func TestMaterialInstanceKeepsVectorFontAndPrototypeFields(t *testing.T) {
	ctx := t.Context()
	doc := openSceneFixture(t, "material3.fig")
	diagnostics, _ := figcodec.ParseID("50723:10946")
	geometry, err := doc.InstanceGeometry(ctx, diagnostics)
	if err != nil {
		t.Fatal(err)
	}
	resolved, err := doc.ResolveInstanceEdits(ctx, geometry)
	if err != nil || !slices.Equal(resolved.UnmatchedAssignments, []string{"57994:2265"}) {
		t.Fatalf("没有记录真实组件的孤立赋值: %v / %v", resolved.UnmatchedAssignments, err)
	}
	icon, _ := figcodec.ParseID("58650:8823")
	geometry, err = doc.InstanceGeometry(ctx, icon)
	if err != nil {
		t.Fatal(err)
	}
	source, _ := figcodec.ParseID("54616:25410")
	node, _ := doc.Node(source)
	scene := &sceneProjection{document: doc}
	layer := make(map[string]any)
	_, err = scene.projectInstanceTypography(ctx, layer, node, icon, geometry.Overrides[source.String()], false)
	if err != nil || node.Kind != "VECTOR" || layer["fontSize"] == nil || scene.nativeBlock != "" {
		t.Fatalf("矢量图标的字体来源没有保持为路径附带的属性: %+v / %v", layer, err)
	}
	prototype, _ := figcodec.ParseID("50731:12273")
	geometry, err = doc.InstanceGeometry(ctx, prototype)
	if err != nil {
		t.Fatal(err)
	}
	edit := geometry.Overrides["50731:11373"]
	if edit.Prototype["transitionType"] == nil || edit.Prototype["prototypeInteractions"] == nil {
		t.Fatalf("实例原型的交互或过渡记录丢失: %+v", edit.Prototype)
	}
	legacy, _ := figcodec.ParseID("50731:12314")
	geometry, err = doc.InstanceGeometry(ctx, legacy)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := doc.ResolveInstanceEdits(ctx, geometry); err == nil {
		t.Fatal("严格读取接受了另一个旧图标的样式声明")
	} else if _, missing := errors.AsType[*figcodec.MissingComponentError](err); missing {
		t.Fatalf("旧图标的未匹配覆盖被误报为缺少主组件: %v", err)
	}
	resolved, err = doc.ResolveInstanceEditsForReview(ctx, geometry)
	if err != nil || !slices.Equal(resolved.UnmatchedOverrides, []string{"51655:4807/50731:11362"}) ||
		len(resolved.Derived["51655:4807/54616:25500"].FillGeometry) == 0 {
		t.Fatalf("旧图标样式的诊断或当前图标轮廓缺失: %v / %v", resolved.UnmatchedOverrides, err)
	}
	replaced, _ := figcodec.ParseID("53923:32162")
	geometry, err = doc.InstanceGeometry(ctx, replaced)
	if err != nil {
		t.Fatal(err)
	}
	stale := "52798:24680/51525:5213/50731:11351"
	if _, present := geometry.Overrides[stale]; !present {
		t.Fatal("归档缺少作为见证的旧组件覆盖")
	}
	resolved, err = doc.ResolveInstanceEditsForReview(ctx, geometry)
	if err != nil || slices.Contains(resolved.UnmatchedOverrides, stale) {
		t.Fatalf("已证明属于被替换组件的路径被报告为丢失: %v / %v", resolved.UnmatchedOverrides, err)
	}
	missing, _ := figcodec.ParseID("51744:5053")
	node, _ = doc.Node(missing)
	scene, err = newSceneProjection(ctx, doc)
	if err != nil {
		t.Fatal(err)
	}
	layer, err = scene.projectNode(ctx, node, false)
	if err != nil {
		t.Fatal(err)
	}
	savedSource, err := json.Marshal(layer["source"], preparedJSONOptions)
	if err != nil {
		t.Fatal(err)
	}
	scene.nodes = map[figcodec.ID]map[string]any{missing: layer}
	expansion := componentExpansion{scene: scene, expanded: make(map[figcodec.ID]bool), active: make(map[figcodec.ID]bool)}
	if err := expansion.expand(ctx, node, 0); err != nil {
		t.Fatal(err)
	}
	children, err := preparedChildIDs(layer)
	if err != nil || len(children) != 0 || layer["componentId"] != "53502:35238" || scene.diagnostics != 1 {
		t.Fatalf("审阅模式的缺失组件引用、诊断或子层不符: %+v / %v", layer, err)
	}
	missingSource := layer["source"].(sourceRecord)
	projectedSource, err := json.Marshal(missingSource, preparedJSONOptions)
	if err != nil || !bytes.Equal(projectedSource, savedSource) || len(missingSource.FIG.SymbolOverrides) == 0 || layer["text"] != nil {
		t.Fatalf("缺失组件应保留原始覆盖，且不改变公开图层外观: %+v", layer)
	}
	geometry, err = doc.InstanceGeometry(ctx, missing)
	if err != nil {
		t.Fatal(err)
	}
	_, err = doc.ResolveInstanceEdits(ctx, geometry)
	dependency, ok := errors.AsType[*figcodec.MissingComponentError](err)
	if !ok || dependency.Instance != missing || dependency.Target.String() != "53502:35238" {
		t.Fatalf("源组件解析缺少结构化诊断: %v", err)
	}
	header, _ := figcodec.ParseID("52040:21499")
	definition, _ := figcodec.ParseID("52040:21485")
	scene.nodes[header] = map[string]any{"componentPropertyAssignments": map[string]string{"52040:1": "Link"}}
	assignments, err := scene.instanceProperties(ctx, header, definition, nil)
	if err != nil {
		t.Fatal(err)
	}
	linkID, _ := figcodec.ParseID("52040:21483")
	propertyID, _ := figcodec.ParseID("52040:1")
	ref := figcodec.ComponentPropertyReference{ID: propertyID, Field: "TEXT_DATA"}
	if err := ref.CheckNativeValue(assignments[propertyID]); err == nil {
		t.Fatal("Material 带字符链接的组件属性应保留在保真排版路径")
	}
	node, _ = doc.Node(linkID)
	layer = map[string]any{"componentPropertyReferences": []map[string]string{{"field": "TEXT", "propertyId": "52040:1"}}}
	if _, err := scene.applyInstanceProperties(ctx, layer, &node, node.ID, assignments, false, componentTextBinding{}); err != nil {
		t.Fatal(err)
	}
	runs, _ := layer["styleRuns"].([]map[string]any)
	var links []string
	for _, run := range runs {
		style, _ := run["style"].(map[string]any)
		link, _ := style["hyperlink"].(map[string]string)
		if link["value"] != "" {
			links = append(links, link["value"])
		}
	}
	if !slices.Equal(links, []string{"https://m3.material.io/styles/color/overview", "https://m3.material.io/foundations/interaction-states"}) {
		t.Fatalf("Material 的组件文案丢失字符范围内的链接: %v", links)
	}
}

func TestProjectionKeepsNestedInstanceClaimsWithTheirOwners(t *testing.T) {
	ctx := t.Context()
	doc := openSceneFixture(t, "variable-override-precedence.fig")
	scene, err := project(ctx, doc)
	if err != nil {
		t.Fatal(err)
	}
	outer := figcodec.ID{Session: 9, Local: 1469}
	children, err := preparedChildIDs(scene.nodes[outer])
	if err != nil || len(children) != 1 {
		t.Fatalf("外层实例缺少子实例: %v, %v", children, err)
	}
	inner := scene.nodes[children[0]]
	texts, err := preparedChildIDs(inner)
	if err != nil || len(texts) != 1 {
		t.Fatalf("子实例缺少文字层: %v, %v", texts, err)
	}
	target := scene.nodes[texts[0]]
	if target["parentId"] != children[0].String() || target["text"] != "Button-sm" {
		t.Fatalf("子实例文字的父层或有效值有误: %v / %v", target["parentId"], target["text"])
	}
	claims := inner["instanceOverrides"].(map[string]any)["descendants"].(map[string]any)["entries"].([]preparedEntry)
	if len(claims) != 1 || claims[0][0] != texts[0].String() {
		t.Fatalf("子实例的覆盖仍指向了原放置的文字层: %+v", claims)
	}
	values := claims[0][1].(map[string]any)["entries"].([]preparedEntry)
	if !slices.ContainsFunc(values, func(entry preparedEntry) bool {
		return entry[0] == "text" && entry[1] == "Learn more"
	}) {
		t.Fatalf("子实例的字面覆盖未保留: %+v", values)
	}
	for _, authored := range []struct {
		id   uint32
		text string
	}{{1469, "Button-sm"}, {1472, "Button-sm"}, {1479, "Learn more"}, {1482, "Button-sm"}} {
		id := figcodec.ID{Session: 9, Local: authored.id}
		children, err := preparedChildIDs(scene.nodes[id])
		if err != nil || len(children) != 1 {
			t.Fatalf("样稿实例 %s 缺少子实例: %v, %v", id, children, err)
		}
		texts, err := preparedChildIDs(scene.nodes[children[0]])
		if err != nil || len(texts) != 1 || scene.nodes[texts[0]]["text"] != authored.text {
			t.Fatalf("样稿实例 %s 的有效文字与 Figma 不符，期望 %q", id, authored.text)
		}
	}
}

func TestNestedVisibilityClaimRetainsItsOwnersDeclaration(t *testing.T) {
	scene := &sceneProjection{}
	visible := map[string]any{"0:100": true}
	declared := preparedMap([]preparedEntry{{"visible", false}})
	kept := scene.rebaseClaimFields("0:100", declared, visible)
	if values := kept["entries"].([]preparedEntry); !slices.Equal(values, []preparedEntry{{"visible", false}}) {
		t.Fatalf("外层赋值覆盖了内层声明: %v", values)
	}
	missing := preparedMap([]preparedEntry{})
	added := scene.rebaseClaimFields("0:100", missing, visible)
	if values := added["entries"].([]preparedEntry); !slices.Equal(values, []preparedEntry{{"visible", true}}) {
		t.Fatalf("缺少当前实例的可见性声明: %v", values)
	}
	previousBinding := preparedMap([]preparedEntry{{"visible", assignedVisibility(false)}})
	updated := scene.rebaseClaimFields("0:100", previousBinding, map[string]any{"0:100": assignedVisibility(true)})
	if values := updated["entries"].([]preparedEntry); !slices.Equal(values, []preparedEntry{{"visible", assignedVisibility(true)}}) {
		t.Fatalf("组件属性赋值没有随当前放置更新: %v", values)
	}
}

func TestGoldPreviewKeepsInputOwnersVisibilityAssignment(t *testing.T) {
	doc := openSceneFixture(t, "gold-preview.fig")
	owner := figcodec.ID{Session: 1, Local: 3503}
	scene := projectFixtureOccurrences(t, doc, owner)
	children, err := preparedChildIDs(scene.nodes[owner])
	if err != nil {
		t.Fatal(err)
	}
	for _, child := range children {
		layer := scene.nodes[child]
		if layer["componentId"] != "1:1807" {
			continue
		}
		overrides := layer["instanceOverrides"].(map[string]any)
		for _, entry := range overrides["descendants"].(map[string]any)["entries"].([]preparedEntry) {
			fields := entry[1].(map[string]any)["entries"].([]preparedEntry)
			if !slices.Contains(fields, preparedEntry{"sourceComponentId", "1:1819"}) {
				continue
			}
			target, err := figcodec.ParseID(entry[0].(string))
			if err != nil || scene.nodes[target]["visible"] != true || !slices.Contains(fields, preparedEntry{"visible", false}) {
				t.Fatalf("外层输入放置覆盖了内部实例声明: %v / %v", fields, err)
			}
			return
		}
	}
	t.Fatal("未找到原稿输入实例的可见性覆盖")
}

func TestMaterialDialogsKeepsExplicitNestedDividerSwap(t *testing.T) {
	doc := openSceneFixture(t, "material3.fig")
	scene, err := project(t.Context(), doc)
	if err != nil {
		t.Fatal(err)
	}
	header := scene.nodes[figcodec.ID{Session: 52040, Local: 21559}]
	pending, _ := preparedChildIDs(header)
	var saved map[string]any
	for len(pending) != 0 {
		id := pending[0]
		pending = pending[1:]
		node := scene.nodes[id]
		if node["componentId"] == "52040:21482" {
			saved, _ = node["derivedLayout"].(map[string]any)
			break
		}
		children, _ := preparedChildIDs(node)
		pending = append(pending, children...)
	}
	if saved["width"] != float64(679) || saved["height"] != float64(94) {
		t.Fatal("Examples 的标题实例丢失了稿件保存的文字尺寸")
	}
	for _, id := range []uint32{27108, 28943} {
		list := scene.nodes[figcodec.ID{Session: 52112, Local: id}]
		items, err := preparedChildIDs(list)
		if err != nil || len(items) < 2 {
			t.Fatalf("Dialogs 列表 %d 缺少前两项: %v / %v", id, items, err)
		}
		for _, item := range items[:2] {
			children, err := preparedChildIDs(scene.nodes[item])
			if err != nil {
				t.Fatal(err)
			}
			var dividers int
			for _, child := range children {
				layer := scene.nodes[child]
				if layer["type"] != "INSTANCE" || layer["name"] != "Divider" {
					continue
				}
				dividers++
				if layer["componentId"] != "51816:5860" {
					t.Fatalf("列表项 %s 未保留显式的全宽分割线替换: %v", item, layer["componentId"])
				}
			}
			if dividers != 1 {
				t.Fatalf("列表项 %s 应有一条分割线，实际 %d 条", item, dividers)
			}
		}
	}
	page := scene.publicationPages().pageNodes(figcodec.ID{Session: 55141, Local: 14176})
	for _, entry := range page {
		if entry[0] == "51816:5870" || entry[0] == "51816:5871" {
			t.Fatalf("Dialogs 页引入了未采用的内缩分割线依赖 %v", entry[0])
		}
	}
}

func TestMaterialNestedPlacementKeepsNamedOverridesAndRawFields(t *testing.T) {
	doc := openSceneFixture(t, "material3.fig")
	menu := figcodec.ID{Session: 51977, Local: 35724}
	field := figcodec.ID{Session: 51977, Local: 35723}
	scene := projectFixtureOccurrences(t, doc, menu, field)
	var foundOutline, foundPrototype bool
	for id, layer := range scene.nodes {
		if id.Session != 0 {
			continue
		}
		switch layer["componentId"] {
		case "51964:71455":
			if layer["name"] == "List item 1" {
				paths, ok := layer["fillGeometry"].([]map[string]any)
				if !ok || paths == nil || len(paths) != 0 {
					t.Fatalf("外层组件替换恢复了内层明确清空的轮廓: %v", layer["fillGeometry"])
				}
				foundOutline = true
			}
		case "51525:5136":
			source := layer["source"].(sourceRecord)
			if interactions, _ := source.FIG.RawNodeFields["prototypeInteractions"].([]any); len(interactions) == 2 &&
				interactions[0].(map[string]any)["isDeleted"] == true && interactions[1].(map[string]any)["isDeleted"] == true {
				foundPrototype = true
			}
		}
	}
	if !foundOutline || !foundPrototype {
		t.Fatalf("嵌套放置丢失名称、轮廓或原型覆盖: %t / %t", foundOutline, foundPrototype)
	}
}

func TestMaterialSwapRetainsOverrideKeyTypography(t *testing.T) {
	doc := openSceneFixture(t, "material3.fig")
	owner := figcodec.ID{Session: 59106, Local: 13107}
	scene := projectFixtureOccurrences(t, doc, owner)
	pending := []figcodec.ID{owner}
	for len(pending) != 0 {
		id := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		layer := scene.nodes[id]
		if layer["componentId"] == "59106:9685" {
			if layer["fontSize"] != float32(20) || layer["textAlignHorizontal"] != "JUSTIFIED" {
				t.Fatalf("换件没有重用相同覆盖键的文字属性: %v / %v", layer["fontSize"], layer["textAlignHorizontal"])
			}
			return
		}
		children, err := preparedChildIDs(layer)
		if err != nil {
			t.Fatal(err)
		}
		pending = append(pending, children...)
	}
	t.Fatal("没找到替换后的矢量文字图标")
}

func TestMaterialSwapUsesSavedPlacementAndIndividualRadii(t *testing.T) {
	doc := openSceneFixture(t, "material3.fig")
	buttons := figcodec.ID{Session: 58001, Local: 61101}
	toolbar := figcodec.ID{Session: 58468, Local: 11627}
	scene := projectFixtureOccurrences(t, doc, buttons, toolbar)
	var placedIcon, slot bool
	for id, layer := range scene.nodes {
		if id.Session != 0 {
			continue
		}
		switch layer["componentId"] {
		case "54616:25409":
			if layer["horizontalConstraint"] == "CENTER" && layer["x"] == float64(24) {
				placedIcon = true
			}
		case "58027:76204":
			if layer["name"] == "Slot 03" && layer["topLeftRadius"] == float32(100) && layer["independentCorners"] == true {
				slot = true
			}
		}
	}
	if !placedIcon || !slot {
		t.Fatalf("组件替换丢失居中放置或独立圆角: %t / %t", placedIcon, slot)
	}
}

func TestMaterialSwapRetainsScopedPaintBinding(t *testing.T) {
	doc := openSceneFixture(t, "material3.fig")
	owner := figcodec.ID{Session: 58291, Local: 2415}
	scene := projectFixtureOccurrences(t, doc, owner)
	pending := []figcodec.ID{owner}
	for len(pending) != 0 {
		id := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		layer := scene.nodes[id]
		if layer["componentId"] == "54616:25400" {
			aliases, _ := layer["boundVariables"].(map[string]string)
			color := layer["fills"].([]map[string]any)[0]["color"].(map[string]float64)
			if aliases["fills/0/color"] != "54778:429" || math.Abs(color["b"]-0.30980393290519714) > 1e-8 {
				t.Fatalf("换件没有使用声明的图标颜色: %v / %v", aliases, color)
			}
			return
		}
		children, err := preparedChildIDs(layer)
		if err != nil {
			t.Fatal(err)
		}
		pending = append(pending, children...)
	}
	t.Fatal("找不到换件后的着色图标")
}

func TestMaterialReplacementKeepsBindingsForItsEffectivePaints(t *testing.T) {
	doc := openSceneFixture(t, "material3.fig")
	buttons := figcodec.ID{Session: 57998, Local: 47311}
	list := figcodec.ID{Session: 59106, Local: 13081}
	scene := projectFixtureOccurrences(t, doc, buttons, list)
	var segment, accordion bool
	for id, layer := range scene.nodes {
		if id.Session != 0 {
			continue
		}
		bindings, _ := layer["boundVariables"].(map[string]string)
		switch layer["componentId"] {
		case "57998:46936":
			if layer["name"] == "Segment 2" {
				if bindings["fills/0/color"] != "54778:412" {
					t.Fatalf("替换的分段按钮仍使用旧组件的颜色变量: %v", bindings)
				}
				segment = true
			}
		case "59106:13432":
			paints, _ := layer["fills"].([]map[string]any)
			if len(paints) == 0 && layer["name"] == "Accordion buttton" {
				if bindings["fills/0/color"] != "" {
					t.Fatalf("没有填充的换件仍绑定了旧颜料: %v", bindings)
				}
				accordion = true
			}
		}
	}
	if !segment || !accordion {
		t.Fatalf("找不到原稿中已替换的分段和折叠按钮: %t / %t", segment, accordion)
	}
}

func TestMaterialReplacementPropagatesAncestorResize(t *testing.T) {
	doc := openSceneFixture(t, "material3.fig")
	owner := figcodec.ID{Session: 54940, Local: 53886}
	scene := projectFixtureOccurrences(t, doc, owner)
	items, err := preparedChildIDs(scene.nodes[owner])
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range items {
		if scene.nodes[item]["name"] != "List item 8" {
			continue
		}
		children, err := preparedChildIDs(scene.nodes[item])
		if err != nil {
			t.Fatal(err)
		}
		for _, child := range children {
			if scene.nodes[child]["componentId"] != "51964:70955" {
				continue
			}
			rectangles, err := preparedChildIDs(scene.nodes[child])
			if err != nil || len(rectangles) != 1 || scene.nodes[rectangles[0]]["height"] != float64(56) {
				t.Fatalf("换件后的遮罩未随祖先实例变高: %v / %v", rectangles, err)
			}
			return
		}
	}
	t.Fatal("找不到稿件中第八项的换件遮罩")
}

func TestMaterialScaledSwapInheritsSavedRootOutline(t *testing.T) {
	doc := openSceneFixture(t, "material3.fig")
	owner := figcodec.ID{Session: 59106, Local: 13206}
	scene := projectFixtureOccurrences(t, doc, owner)
	children, err := preparedChildIDs(scene.nodes[owner])
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range children {
		layer := scene.nodes[id]
		if layer["componentId"] == "59106:9665" {
			if paths, _ := layer["fillGeometry"].([]map[string]any); len(paths) != 1 {
				t.Fatalf("缩放换件丢失了主组件根的缓存轮廓: %v", paths)
			}
			return
		}
	}
	t.Fatal("找不到缩放后的换件图标")
}

func TestMaterialSwapClaimsKeepTheirDeclaringOwner(t *testing.T) {
	doc := openSceneFixture(t, "material3.fig")
	owner := figcodec.ID{Session: 54940, Local: 53872}
	scene := projectFixtureOccurrences(t, doc, owner)
	root := scene.nodes[owner]
	items, err := preparedChildIDs(root)
	if err != nil || len(items) < 2 {
		t.Fatalf("稿件列表缺少前两个列表项: %v / %v", items, err)
	}
	claim := func(owner map[string]any, target figcodec.ID) any {
		overrides, _ := owner["instanceOverrides"].(map[string]any)
		descendants, _ := overrides["descendants"].(map[string]any)
		entries, _ := descendants["entries"].([]preparedEntry)
		for _, entry := range entries {
			if entry[0] == target.String() {
				fields, _ := entry[1].(map[string]any)["entries"].([]preparedEntry)
				for _, field := range fields {
					if field[0] == "componentId" {
						return field[1]
					}
				}
			}
		}
		return nil
	}
	var divider, overlay bool
	for index, item := range items[:2] {
		inner := scene.nodes[item]
		children, err := preparedChildIDs(inner)
		if err != nil {
			t.Fatal(err)
		}
		for _, child := range children {
			switch scene.nodes[child]["componentId"] {
			case "51816:5860":
				divider = divider || index == 0 && claim(root, child) == "51816:5860"
			case "51964:70955":
				overlay = overlay || index == 1 && claim(inner, child) == "51964:70955" && claim(root, child) == nil
			}
		}
	}
	if !divider || !overlay {
		t.Fatalf("外层分割线声明或内部遮罩换件归属不符: %t / %t", divider, overlay)
	}
}

func projectFixtureOccurrences(t *testing.T, doc *figcodec.Document, roots ...figcodec.ID) *sceneProjection {
	t.Helper()
	ctx := t.Context()
	scene, err := newSceneProjection(ctx, doc)
	if err != nil {
		t.Fatal(err)
	}
	for pending := slices.Clone(roots); len(pending) != 0; {
		id := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		if scene.nodes[id] != nil {
			continue
		}
		node, found := doc.Node(id)
		if !found {
			continue // 已删除的图层没有可加载的源记录。
		}
		scene.nodes[id], err = scene.projectNode(ctx, node, false)
		if err != nil {
			t.Fatal(err)
		}
		pending = append(pending, node.Children...)
		if node.Kind != "INSTANCE" {
			continue
		}
		geometry, err := doc.InstanceGeometry(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		pending = append(pending, geometry.Definition)
		if _, found := doc.Node(geometry.Definition); !found {
			continue
		}
		geometry, err = doc.ResolveInstanceEditsForReview(ctx, geometry)
		if err != nil {
			t.Fatal(err)
		}
		pending = append(pending, geometry.Definition)
		for _, edit := range geometry.Overrides {
			if edit.Replacement != nil {
				pending = append(pending, *edit.Replacement)
			}
		}
		for _, replacement := range geometry.PropertyReplacements {
			pending = append(pending, replacement)
		}
	}
	// Only these fixture roots and their source dependencies were projected above.
	expansion := componentExpansion{
		scene: scene, imported: newImportedNodeIDs(scene, doc.Nodes()),
		expanded: make(map[figcodec.ID]bool), active: make(map[figcodec.ID]bool),
		materialized: make(map[figcodec.ID]materializedPlacement),
	}
	for _, id := range roots {
		node, found := doc.Node(id)
		if !found {
			t.Fatalf("fixture root %s is missing", id)
		}
		if err := expansion.expand(ctx, node, 0); err != nil {
			t.Fatal(err)
		}
	}
	return scene
}

func TestMaterialRetainsAddressesFromSupersededAssignments(t *testing.T) {
	ctx := t.Context()
	doc := openSceneFixture(t, "material3.fig")
	id := figcodec.ID{Session: 52112, Local: 27108}
	geometry, err := doc.InstanceGeometry(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	const previous = "51964:62996/51964:63580/51816:5871"
	if _, archived := geometry.Derived[previous]; !archived {
		t.Fatal("稿件没有保存原分割线地址")
	}
	review, err := doc.ResolveInstanceEditsForReview(ctx, geometry)
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(review.UnmatchedOverrides, previous) || slices.Contains(review.UnmatchedDerived, previous) {
		t.Fatal("组件属性赋值曾定位此子层，后续显式替换已使其失效")
	}
}

func TestMaterialNestedVisibilityUsesThePlacedAssignment(t *testing.T) {
	doc := openSceneFixture(t, "material3.fig")
	owner := figcodec.ID{Session: 59106, Local: 13092}
	scene := projectFixtureOccurrences(t, doc, owner)
	pending := []figcodec.ID{owner}
	for len(pending) != 0 {
		id := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		layer := scene.nodes[id]
		children, err := preparedChildIDs(layer)
		if err != nil {
			t.Fatal(err)
		}
		if layer["componentId"] != "59106:13379" {
			pending = append(pending, children...)
			continue
		}
		overrides := layer["instanceOverrides"].(map[string]any)
		entries := overrides["descendants"].(map[string]any)["entries"].([]preparedEntry)
		var ownAssignment, placedAssignment bool
		for _, entry := range entries {
			fields := entry[1].(map[string]any)["entries"].([]preparedEntry)
			switch {
			case slices.Contains(fields, preparedEntry{"sourceComponentId", "59106:13380"}):
				ownAssignment = slices.Contains(fields, preparedEntry{"visible", true})
			case slices.Contains(fields, preparedEntry{"sourceComponentId", "59106:13382"}):
				placedAssignment = slices.Contains(fields, preparedEntry{"visible", assignedVisibility(true)})
			}
		}
		if !ownAssignment || !placedAssignment {
			t.Fatalf("内部文字赋值或外层放置赋值未保留: %t / %t", ownAssignment, placedAssignment)
		}
		return
	}
	t.Fatal("找不到支持文字的可见性赋值")
}

func TestGoldPreviewProjectsIndependentBorderWidths(t *testing.T) {
	ctx := t.Context()
	doc := openSceneFixture(t, "gold-preview.fig")
	geometry, err := doc.InstanceGeometry(ctx, figcodec.ID{Session: 1, Local: 305})
	if err != nil {
		t.Fatal(err)
	}
	for _, edit := range geometry.Overrides {
		if edit.BorderWidths[0] == nil {
			continue
		}
		layer := map[string]any{"borderLeftWeight": float64(99)}
		claims := (&sceneProjection{}).projectInstanceStroke(layer, figcodec.Node{}, edit, 1)
		width := float64(*edit.BorderWidths[0])
		if layer["borderTopWeight"] != width || !slices.Contains(claims, preparedEntry{"borderTopWeight", width}) {
			t.Fatalf("实例边框宽度或声明未保留: %+v / %+v", layer, claims)
		}
		if edit.BorderWidths[3] == nil && layer["borderLeftWeight"] != float64(99) {
			t.Fatalf("实例覆盖改写了继承的左边框: %+v", layer)
		}
		return
	}
	t.Fatal("未读出 Gold Preview 的上边框覆盖")
}

func TestInstanceCornerOverrideKeepsIndividuallyAuthoredRadii(t *testing.T) {
	id := figcodec.ID{Local: 7}
	scene := &sceneProjection{}
	scene.recordCornerRadii(id, [4]bool{false, true})
	layer := map[string]any{"topRightRadius": float64(9), "independentCorners": true}
	radius, topLeft, separate := float32(12), float32(0), false
	claims := scene.projectInstanceCorners(id, layer, figcodec.InstanceEdit{
		CornerRadius: &radius, CornerRadii: [4]*float32{&topLeft}, SeparateCorners: &separate,
	}, nil, 1)
	if !slices.Equal(claims, []preparedEntry{{"cornerRadius", float64(12)}, {"topLeftRadius", float64(0)}, {"independentCorners", false}}) {
		t.Fatalf("圆角声明未保留显式零值和关闭状态: %+v", claims)
	}
	outerRadius := float32(4)
	scene.projectInstanceCorners(id, layer, figcodec.InstanceEdit{CornerRadius: &outerRadius}, nil, 1)
	if layer["topLeftRadius"] != float64(0) || layer["topRightRadius"] != float64(9) ||
		layer["bottomRightRadius"] != float64(4) || layer["bottomLeftRadius"] != float64(4) {
		t.Fatalf("外层覆盖统一半径时改动了独立圆角: %+v", layer)
	}
}

func TestSavedDerivedEffectsDoNotBecomeInstanceClaims(t *testing.T) {
	for _, test := range []struct {
		name        string
		nativeOnly  bool
		wantEffects int
	}{
		{name: "编辑器保留已声明的模糊", wantEffects: 1},
		{name: "原生预览采用空的派生缓存", nativeOnly: true, wantEffects: 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			projection := &sceneProjection{nativeOnly: test.nativeOnly}
			layer := map[string]any{"effects": []map[string]any{{"type": "LAYER_BLUR"}}}
			claims, err := projection.projectInstanceEdit(t.Context(), layer, figcodec.Node{Kind: "FRAME"}, figcodec.ID{}, figcodec.InstanceEdit{},
				figcodec.InstanceEdit{Effects: []any{}}, false, 1)
			if err != nil || len(claims) != 0 {
				t.Fatalf("派生效果产生了编辑覆盖或错误：%v / %v", claims, err)
			}
			effects := layer["effects"].([]map[string]any)
			if len(effects) != test.wantEffects || len(effects) == 1 && effects[0]["type"] != "LAYER_BLUR" {
				t.Fatalf("派生缓存为空时的效果：%v，预期数量 %d", effects, test.wantEffects)
			}
		})
	}
}

func TestTextRunFillsKeepRecordedColorWithAVariableAlias(t *testing.T) {
	ctx := t.Context()
	doc, err := figcodec.NewDocument(ctx, "文字样式")
	if err != nil {
		t.Fatal(err)
	}
	scene := &sceneProjection{document: doc}
	paints, err := scene.textRunFills(ctx, []any{map[string]any{
		"type": "SOLID", "color": map[string]any{"r": float32(0.25), "g": float32(0.5), "b": float32(0.75), "a": float32(1)},
		"colorVar": map[string]any{"dataType": "ALIAS", "resolvedDataType": "COLOR", "value": map[string]any{
			"alias": map[string]any{"guid": map[string]any{"sessionID": uint32(13), "localID": uint32(7)}},
		}},
	}})
	if err != nil || len(paints) != 1 || !reflect.DeepEqual(paints[0]["color"], map[string]float64{"r": 0.25, "g": 0.5, "b": 0.75, "a": 1}) {
		t.Fatalf("分段文字颜色未采用源记录: %+v / %v", paints, err)
	}
}

func TestGoldPreviewProjectsCornerBindingsAndTokens(t *testing.T) {
	ctx := t.Context()
	doc := openSceneFixture(t, "gold-preview.fig")
	owner := figcodec.ID{Session: 1, Local: 417}
	geometry, err := doc.InstanceGeometry(ctx, owner)
	if err != nil {
		t.Fatal(err)
	}
	geometry, err = doc.ResolveInstanceEdits(ctx, geometry)
	if err != nil {
		t.Fatal(err)
	}
	values, err := projectVariables(ctx, doc)
	if err != nil {
		t.Fatal(err)
	}
	for key, edit := range geometry.Overrides {
		if !edit.HasCornerOverride() {
			continue
		}
		id, err := figcodec.ParseID(key)
		if err != nil {
			t.Fatal(err)
		}
		node, _ := doc.Node(id)
		scene := &sceneProjection{document: doc, values: values, styles: figcodec.NewStyleResolver(doc)}
		layer := map[string]any{"id": key}
		claims, err := scene.projectInstanceEdit(ctx, layer, node, owner, edit, geometry.Derived[key], false, 1)
		if err != nil {
			t.Fatal(err)
		}
		plugins, _ := layer["pluginData"].([]figcodec.PluginDataEntry)
		if !slices.ContainsFunc(plugins, func(entry figcodec.PluginDataEntry) bool {
			return entry.Key == "tokens-borderRadius" && entry.Value == "\"rounded-full\""
		}) || layer["independentCorners"] != true || layer["bottomLeftRadius"] != float64(999) ||
			!slices.ContainsFunc(claims, func(entry preparedEntry) bool { return entry[0] == "boundVariables/bottomLeftRadius" }) {
			t.Fatalf("实例源圆角、变量声明或插件令牌缺失: %+v / %+v", layer, claims)
		}
		return
	}
	t.Fatal("未读出 Gold Preview 的圆角覆盖")
}

func openSceneFixture(t *testing.T, name string) *figcodec.Document {
	t.Helper()
	file, err := os.Open(testfixture.Require(t, filepath.Join("..", "testdata", "fixtures", name)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { file.Close() })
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

func TestTextRunsKeepUTF16RangesAndSavedFontFace(t *testing.T) {
	data := map[string]any{
		"characterStyleIDs": []any{uint32(0), uint32(0), uint32(9), uint32(9), uint32(0)},
		"styleOverrideTable": []any{map[string]any{
			"styleID": uint32(9), "fontName": map[string]any{"family": "Inter", "style": "Semi Bold"},
			"textDecoration": "UNDERLINE", "textDecorationFillPaints": []any{}, "isOverrideOverTextStyle": true,
		}},
	}
	derived := map[string]any{"fontMetaData": []any{map[string]any{
		"key": map[string]any{"family": "Inter", "style": "Semi Bold"}, "fontWeight": int32(630),
	}}}
	fields := map[string]any{"hyperlink": map[string]any{"url": "https://example.test"}}
	scene := &sceneProjection{}
	runs, err := scene.projectTextRuns(t.Context(), figcodec.Node{Text: "标题😀尾"}, fields, data, derived, textStyleTable(data))
	if err != nil || len(runs) != 3 {
		t.Fatalf("文字范围没有按原文件读出: %+v %v", runs, err)
	}
	style, _ := runs[1]["style"].(map[string]any)
	if runs[0]["length"] != 2 || runs[1]["start"] != 2 || runs[1]["length"] != 2 ||
		runs[2]["start"] != 4 || runs[2]["length"] != 1 || style["fontWeight"] != 630 || style["textDecoration"] != "UNDERLINE" ||
		!reflect.DeepEqual(style["hyperlink"], map[string]string{"type": "URL", "value": "https://example.test"}) {
		t.Fatalf("文字范围丢失 UTF-16 索引、字形记录或超链接: %+v", runs)
	}
}

func TestNuxtUIProjectsCharacterVariableBindingsAndTextPath(t *testing.T) {
	ctx := t.Context()
	doc := openSceneFixture(t, "nuxtui.fig")
	values, err := projectVariables(ctx, doc)
	if err != nil {
		t.Fatal(err)
	}
	id, _ := figcodec.ParseID("3641:273633")
	node, _ := doc.Node(id)
	scene := &sceneProjection{document: doc, values: values, styles: figcodec.NewStyleResolver(doc)}
	props, err := scene.readProjectionFields(ctx, node)
	if err != nil {
		t.Fatal(err)
	}
	layer := make(map[string]any)
	if err := scene.projectTextMetadata(ctx, layer, node, props.metadata); err != nil {
		t.Fatal(err)
	}
	runs, _ := layer["styleRuns"].([]map[string]any)
	var hasBindings bool
	for _, run := range runs {
		style, _ := run["style"].(map[string]any)
		bindings, _ := style["boundVariables"].(map[string]string)
		if bindings["fontSize"] == "1845:363" && bindings["lineHeight"] == "1845:375" && style["fills"] != nil {
			hasBindings = true
			break
		}
	}
	if !hasBindings {
		t.Fatal("Nuxt UI 的原字符范围没有同时保留变量引用和文字填充")
	}
	path, _ := figcodec.ParseID("4339:2806")
	node, _ = doc.Node(path)
	scene.defaults = map[string]map[string]any{"TEXT": {}}
	layer, err = scene.projectNode(ctx, node, false)
	if err != nil {
		t.Fatal(err)
	}
	data, _ := layer["textPathData"].(map[string]any)
	network, _ := data["network"].(*figcodec.VectorNetwork)
	if layer["type"] != "TEXT" || layer["text"] != "Click me" || network == nil || len(network.Segments) == 0 ||
		network.SourceSize != (figcodec.VectorPoint{X: 267, Y: 267}) || data["tValue"] != float32(0.59066516) ||
		layer["textPathBox"] == nil {
		t.Fatalf("原始路径文字的内容、起点或坐标框未保留: %+v", data)
	}
	scene.defaults["INSTANCE"], scene.defaults["VECTOR"], scene.defaults["COMPONENT"] = map[string]any{}, map[string]any{}, map[string]any{}
	scene.nodes = make(map[figcodec.ID]map[string]any)
	scaled, _ := figcodec.ParseID("392:162217")
	for _, name := range []string{"236:13012", "236:12103", scaled.String()} {
		id, _ := figcodec.ParseID(name)
		source, _ := doc.Node(id)
		scene.nodes[id], err = scene.projectNode(ctx, source, false)
		if err != nil {
			t.Fatal(err)
		}
	}
	node, _ = doc.Node(scaled)
	expansion := componentExpansion{scene: scene, imported: newImportedNodeIDs(scene, doc.Nodes()), expanded: make(map[figcodec.ID]bool), active: make(map[figcodec.ID]bool),
		materialized: make(map[figcodec.ID]materializedPlacement)}
	if err := expansion.expand(ctx, node, 0); err != nil {
		t.Fatal(err)
	}
	children, err := preparedChildIDs(scene.nodes[scaled])
	if err != nil || len(children) != 1 {
		t.Fatalf("缩放图标缺少派生子层: %v / %v", children, err)
	}
	icon := scene.nodes[children[0]]
	if outlines, _ := icon["fillGeometry"].([]map[string]any); len(outlines) == 0 ||
		scene.nodes[scaled]["width"] != float64(12) || icon["type"] != "VECTOR" {
		t.Fatalf("Nuxt UI 缩放图标的尺寸、矢量类型或保存轮廓未保留")
	}
}

func TestNuxtUIRepeatedSlotSelectionKeepsNestedVariant(t *testing.T) {
	ctx := t.Context()
	doc := openSceneFixture(t, "nuxtui.fig")
	scene, err := newSceneProjection(ctx, doc)
	if err != nil {
		t.Fatal(err)
	}
	roots := []figcodec.ID{{Session: 3984, Local: 35792}, {Session: 3984, Local: 191481}}
	// 只加载这些实例依赖的源图层，原稿的其他页和实例留给整稿验收。
	for pending := slices.Clone(roots); len(pending) != 0; {
		id := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		if scene.nodes[id] != nil {
			continue
		}
		node, found := doc.Node(id)
		if !found {
			t.Fatalf("缺少实例依赖的源图层 %s", id)
		}
		scene.nodes[id], err = scene.projectNode(ctx, node, false)
		if err != nil {
			t.Fatal(err)
		}
		pending = append(pending, node.Children...)
		if node.Kind != "INSTANCE" {
			continue
		}
		geometry, err := doc.InstanceGeometry(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		geometry, err = doc.ResolveInstanceEditsForReview(ctx, geometry)
		if err != nil {
			t.Fatal(err)
		}
		pending = append(pending, geometry.Definition)
		for _, edit := range geometry.Overrides {
			if edit.Replacement != nil {
				pending = append(pending, *edit.Replacement)
			}
		}
		for _, replacement := range geometry.PropertyReplacements {
			pending = append(pending, replacement)
		}
	}
	expansion := componentExpansion{scene: scene, imported: newImportedNodeIDs(scene, doc.Nodes()), expanded: make(map[figcodec.ID]bool),
		active: make(map[figcodec.ID]bool), materialized: make(map[figcodec.ID]materializedPlacement)}
	for _, root := range roots {
		node, _ := doc.Node(root)
		if err := expansion.expand(ctx, node, 0); err != nil {
			t.Fatalf("实例 %s 无法使用继承的组件: %v", root, err)
		}
	}
	var variants int
	for _, layer := range scene.nodes {
		if layer["componentId"] != "3656:25969" {
			continue
		}
		children, err := preparedChildIDs(layer)
		if err != nil {
			t.Fatal(err)
		}
		for _, id := range children {
			if scene.nodes[id]["componentId"] == "1714:62775" {
				variants++
			}
		}
	}
	if variants < 2 {
		t.Fatalf("重复选择同一插槽组件后只保留 %d 处继承的导航项目变体", variants)
	}
}

func TestProjectionPreservesRawTransformForScaledAndReflectedLayers(t *testing.T) {
	layer := make(map[string]any)
	node := figcodec.Node{Kind: "RECTANGLE", Width: 20, Height: 10, Transform: [6]float32{2, 0.5, 8, 0, 1, 6}}
	if err := projectPlacement(layer, node); err != nil {
		t.Fatal(err)
	}
	if layer["x"] != float64(8) || layer["y"] != float64(6) || rigidTransform(node.Transform) {
		t.Fatalf("带缩放和斜切的场景位置不符: %+v", layer)
	}
	source := (&sceneProjection{}).projectSource(node, projectionFields{rawTransform: true}, false)
	matrix, _ := source.FIG.RawTransform.(map[string]float64)
	if matrix["m00"] != 2 || matrix["m01"] != 0.5 {
		t.Fatalf("原始仿射矩阵丢失: %+v", matrix)
	}
	node.Kind, node.Transform = "LINE", [6]float32{-1, 0, 28, 0, 1, 6}
	if err := projectPlacement(layer, node); err != nil || layer["x"] != float64(8) || layer["flipX"] != true {
		t.Fatalf("直线翻转应使用宽度中心: %+v %v", layer, err)
	}
}

func TestGoldAuthoredSourceKeepsAssetReferenceAndInstanceRecords(t *testing.T) {
	ctx := t.Context()
	doc := openSceneFixture(t, "gold-preview.fig")
	scene, err := newSceneProjection(ctx, doc)
	if err != nil {
		t.Fatal(err)
	}
	read := func(local uint32) sourceRecord {
		t.Helper()
		node, _ := doc.Node(figcodec.ID{Session: 1, Local: local})
		layer, err := scene.projectNode(ctx, node, false)
		if err != nil {
			t.Fatal(err)
		}
		return layer["source"].(sourceRecord)
	}
	paint := read(3461).FIG.RawNodeFields["fillPaints"].([]any)[0].(map[string]any)
	alias := paint["colorVar"].(map[string]any)["value"].(map[string]any)["alias"].(map[string]any)
	if len(alias) != 1 || alias["assetRef"].(map[string]any)["version"] != "292782:12424" {
		t.Fatalf("源颜色变量引用不符: %v", alias)
	}
	instance := read(3471)
	fig := instance.FIG
	if instance.ID != "1:3471" || fig.UniformScaleFactor == nil || *fig.UniformScaleFactor != 1 ||
		fig.DerivedSymbolDataLayoutVersion == nil || *fig.DerivedSymbolDataLayoutVersion != 1 || len(fig.SymbolOverrides) != 1 {
		t.Fatalf("实例原始声明不符: %+v", instance)
	}
}

func TestMaterialLayoutKeepsFiniteMaximumAndInactiveSpacing(t *testing.T) {
	ctx := t.Context()
	doc := openSceneFixture(t, "material3.fig")
	scene, err := newSceneProjection(ctx, doc)
	if err != nil {
		t.Fatal(err)
	}
	for _, sample := range []struct {
		id   uint32
		want map[string]any
	}{
		{34254, map[string]any{"maxWidth": float32(280), "maxHeight": nil}},
		{34268, map[string]any{"itemSpacing": float64(10), "paddingLeft": float64(4), "paddingBottom": float64(122)}},
	} {
		node, _ := doc.Node(figcodec.ID{Session: 58979, Local: sample.id})
		layer, err := scene.projectNode(ctx, node, false)
		if err != nil {
			t.Fatal(err)
		}
		for key, expected := range sample.want {
			if value := layer[key]; value != expected {
				t.Fatalf("图层 %s 的 %s: 得到 %v，期望 %v", node.ID, key, value, expected)
			}
		}
	}
}

func TestMaterialOutlinedIconKeepsItsTextSource(t *testing.T) {
	ctx := t.Context()
	doc := openSceneFixture(t, "material3.fig")
	scene, err := newSceneProjection(ctx, doc)
	if err != nil {
		t.Fatal(err)
	}
	node, _ := doc.Node(figcodec.ID{Session: 54638, Local: 25488})
	layer, err := scene.projectNode(ctx, node, false)
	if err != nil {
		t.Fatal(err)
	}
	if layer["type"] != "VECTOR" || layer["fontFamily"] != "Google Symbols" ||
		layer["text"] != "send" || layer["fontSize"] != float64(24) || layer["textAlignHorizontal"] != "CENTER" {
		t.Fatalf("矢量图标源文字信息不符: %v", layer)
	}
}

func TestMaterialKeepsLinkedComponentProperties(t *testing.T) {
	ctx := t.Context()
	doc := openSceneFixture(t, "material3.fig")
	scene, err := newSceneProjection(ctx, doc)
	if err != nil {
		t.Fatal(err)
	}
	node, _ := doc.Node(figcodec.ID{Session: 58979, Local: 34244})
	layer, err := scene.projectNode(ctx, node, false)
	if err != nil {
		t.Fatal(err)
	}
	definitions, _ := layer["componentPropertyDefinitions"].([]map[string]any)
	if len(definitions) != 2 || definitions[0]["name"] == "" || definitions[1]["name"] == "" {
		t.Fatalf("变体缺少祖先定义的属性: %v", definitions)
	}
	values, _ := layer["componentPropertyValues"].(map[string]string)
	if values["Type"] != "Icon" || values["3969357393:1450502972"] != "" {
		t.Fatalf("变体选择没有按所属组件集的属性名输出: %v", values)
	}
	source := layer["source"].(sourceRecord)
	declared, _ := source.FIG.RawNodeFields["componentPropDefs"].([]any)
	if len(declared) != 2 || declared[0].(map[string]any)["parentPropDefId"] == nil {
		t.Fatalf("未保留原始属性引用: %v", declared)
	}
}

func TestMaterialTextOverridesKeepGlyphsWhenLinkedStyleIsUnchanged(t *testing.T) {
	ctx := t.Context()
	doc := openSceneFixture(t, "material3.fig")
	scene, err := newSceneProjection(ctx, doc)
	if err != nil {
		t.Fatal(err)
	}
	id := figcodec.ID{Session: 51892, Local: 7757}
	owner := figcodec.ID{Session: 51892, Local: 7521}
	node, _ := doc.Node(id)
	layer, err := scene.projectNode(ctx, node, false)
	if err != nil {
		t.Fatal(err)
	}
	geometry, err := doc.InstanceGeometry(ctx, owner)
	if err != nil {
		t.Fatal(err)
	}
	if err := scene.invalidateInstanceTextShape(ctx, layer, node, geometry.Overrides[id.String()], geometry.Derived[id.String()]); err != nil {
		t.Fatal(err)
	}
	glyphs, _ := layer["derivedTextGlyphs"].([]map[string]any)
	if len(glyphs) != 7 || layer["derivedLayout"] == nil {
		t.Fatalf("链接相同排版样式的实例丢失了原字形: %d / %v", len(glyphs), layer["derivedLayout"])
	}
}

func TestMaterialVectorFontAxesInvalidateInheritedGlyphs(t *testing.T) {
	ctx := t.Context()
	doc := openSceneFixture(t, "material3.fig")
	scene, err := newSceneProjection(ctx, doc)
	if err != nil {
		t.Fatal(err)
	}
	id := figcodec.ID{Session: 54626, Local: 27716}
	owner := figcodec.ID{Session: 58291, Local: 2230}
	node, _ := doc.Node(id)
	layer, err := scene.projectNode(ctx, node, false)
	if err != nil || layer["derivedLayout"] == nil {
		t.Fatalf("样稿图标没有源文字缓存: %v / %v", layer["derivedLayout"], err)
	}
	geometry, err := doc.InstanceGeometry(ctx, owner)
	if err != nil {
		t.Fatal(err)
	}
	const path = "58114:20597/58665:37349/54626:27716"
	if err := scene.invalidateInstanceTextShape(ctx, layer, node, geometry.Overrides[path], geometry.Derived[path]); err != nil {
		t.Fatal(err)
	}
	if layer["derivedLayout"] != nil || layer["derivedTextHeight"] != nil {
		t.Fatalf("字体轴改变后仍保留旧矢量文字缓存: %v / %v", layer["derivedLayout"], layer["derivedTextHeight"])
	}
}

func TestMaterialClearedTextStyleKeepsDeclaredFallbacks(t *testing.T) {
	ctx := t.Context()
	doc := openSceneFixture(t, "material3.fig")
	scene, err := newSceneProjection(ctx, doc)
	if err != nil {
		t.Fatal(err)
	}
	target := figcodec.ID{Session: 50731, Local: 13716}
	owner := figcodec.ID{Session: 52999, Local: 31908}
	node, _ := doc.Node(target)
	layer, err := scene.projectNode(ctx, node, false)
	if err != nil {
		t.Fatal(err)
	}
	geometry, err := doc.InstanceGeometry(ctx, owner)
	if err != nil {
		t.Fatal(err)
	}
	claims, err := scene.projectInstanceTypography(ctx, layer, node, owner, geometry.Overrides[target.String()], false)
	if err != nil {
		t.Fatal(err)
	}
	for _, fallback := range []preparedEntry{{"textCase", "ORIGINAL"}, {"textDecoration", "NONE"}, {"paragraphSpacing", float32(0)}} {
		if !slices.ContainsFunc(claims, func(entry preparedEntry) bool {
			return entry[0] == fallback[0] && reflect.DeepEqual(entry[1], fallback[1])
		}) {
			t.Fatalf("清除文字样式后缺少原图层的声明 %v: %v", fallback, claims)
		}
	}
}

func TestMaterialClearedTextStyleKeepsSavedFontMetrics(t *testing.T) {
	ctx := t.Context()
	doc := openSceneFixture(t, "material3.fig")
	scene, err := newSceneProjection(ctx, doc)
	if err != nil {
		t.Fatal(err)
	}
	target := figcodec.ID{Session: 57998, Local: 47025}
	owner := figcodec.ID{Session: 57998, Local: 47310}
	node, _ := doc.Node(target)
	layer, err := scene.projectNode(ctx, node, false)
	if err != nil {
		t.Fatal(err)
	}
	geometry, err := doc.InstanceGeometry(ctx, owner)
	if err != nil {
		t.Fatal(err)
	}
	claims, err := scene.projectInstanceTypography(ctx, layer, node, owner, geometry.Overrides["57998:47164/57998:47025"], false)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"fontSize", "lineHeight", "letterSpacing", "fontFeatures"} {
		if !slices.ContainsFunc(claims, func(entry preparedEntry) bool { return entry[0] == key }) {
			t.Fatalf("清除文字样式后未恢复源排版 %s: %v", key, claims)
		}
	}
}

func TestMaterialClearedFillStyleKeepsSavedPaintAndAlias(t *testing.T) {
	ctx := t.Context()
	doc := openSceneFixture(t, "material3.fig")
	scene, err := newSceneProjection(ctx, doc)
	if err != nil {
		t.Fatal(err)
	}
	target := figcodec.ID{Session: 54940, Local: 54072}
	owner := figcodec.ID{Session: 54940, Local: 53946}
	node, _ := doc.Node(target)
	layer, err := scene.projectNode(ctx, node, false)
	if err != nil {
		t.Fatal(err)
	}
	geometry, err := doc.InstanceGeometry(ctx, owner)
	if err != nil {
		t.Fatal(err)
	}
	edit := geometry.Overrides[target.String()]
	if !clearedInstanceStyle(edit.FillStyle) || edit.FillPaints != nil {
		t.Fatal("测试图层必须只保存清除填充样式的声明")
	}
	paints, style, err := scene.projectInstancePaints(ctx, layer, node, owner, edit)
	if err != nil || !slices.Contains(style, preparedEntry{"fillStyleId", nil}) {
		t.Fatalf("未保留清除样式声明: %v / %v", style, err)
	}
	if !slices.ContainsFunc(paints, func(entry preparedEntry) bool { return entry[0] == "fills" }) ||
		!slices.ContainsFunc(paints, func(entry preparedEntry) bool {
			return entry[0] == "boundVariables/fills/0/color" && entry[1] == "54778:409"
		}) {
		t.Fatalf("清除样式未恢复源颜料和变量的声明: %v", paints)
	}
}

func TestMaterialPaintResolvesInThePlacedInstanceMode(t *testing.T) {
	ctx := t.Context()
	doc := openSceneFixture(t, "material3.fig")
	scene, err := newSceneProjection(ctx, doc)
	if err != nil {
		t.Fatal(err)
	}
	instance, _ := doc.Node(figcodec.ID{Session: 50785, Local: 11431})
	source, _ := doc.Node(figcodec.ID{Session: 50758, Local: 11370})
	parent, err := scene.projectNode(ctx, instance, false)
	if err != nil {
		t.Fatal(err)
	}
	scene.nodes[instance.ID] = parent
	text, err := scene.projectNode(ctx, source, false)
	if err != nil {
		t.Fatal(err)
	}
	text["parentId"] = instance.ID.String()
	if err := scene.resolveOccurrencePaintBindings(ctx, source.ID, text); err != nil {
		t.Fatal(err)
	}
	color := text["fills"].([]map[string]any)[0]["color"].(map[string]float64)
	if math.Abs(color["b"]-0.9137254953384399) > 1e-8 {
		t.Fatalf("实例模式的文字颜色不符: %v", color)
	}
}

func TestOccurrenceSourceEditsDoNotChangeSharedFields(t *testing.T) {
	node := figcodec.Node{Kind: "FRAME", Position: "!"}
	original := map[string]any{"source": occurrenceSource(node, nil)}
	applyOccurrenceSourceOverrides(node, original, map[string]any{"transitionType": "DISSOLVE"})
	first := map[string]any{"source": occurrenceSource(node, original)}
	second := map[string]any{"source": occurrenceSource(node, original)}
	applyOccurrenceSourceOverrides(node, first, map[string]any{"transitionType": "SLIDE_IN"})
	if fields := second["source"].(sourceRecord).FIG.RawNodeFields; fields["transitionType"] != "DISSOLVE" {
		t.Fatalf("一个放置的原型覆盖修改了另一放置: %v", fields)
	}
}

func TestInstanceStrokeOverrideKeepsSourcePaint(t *testing.T) {
	stroke := map[string]any{"align": "CENTER", "weight": float64(1)}
	layer := map[string]any{"strokes": []map[string]any{stroke}}
	align, weight, cap := "OUTSIDE", float32(2), "ROUND"
	pattern := []any{float32(5), float32(2)}
	scene := &sceneProjection{}
	claims, err := scene.projectInstanceEdit(t.Context(), layer, figcodec.Node{Kind: "RECTANGLE"}, figcodec.ID{},
		figcodec.InstanceEdit{StrokeAlign: &align, StrokeWeight: &weight, StrokeCap: &cap, DashPattern: pattern}, figcodec.InstanceEdit{}, false, 1)
	if err != nil {
		t.Fatal(err)
	}
	placed := layer["strokes"].([]map[string]any)[0]
	if placed["align"] != "OUTSIDE" || placed["weight"] != float64(2) || placed["cap"] != "ROUND" ||
		!reflect.DeepEqual(placed["dashPattern"], pattern) || stroke["align"] != "CENTER" || stroke["cap"] != nil ||
		stroke["weight"] != float64(1) || len(claims) != 4 || scene.nativeBlock != "" {
		t.Fatalf("实例描边覆盖未隔离源图层: %+v / %+v", placed, claims)
	}
	rejected := &sceneProjection{}
	_, err = rejected.projectInstanceEdit(t.Context(), map[string]any{}, figcodec.Node{Kind: "RECTANGLE"}, figcodec.ID{},
		figcodec.InstanceEdit{DashPattern: []any{float32(5), float32(-2)}}, figcodec.InstanceEdit{}, false, 1)
	if err != nil || rejected.nativeBlock == "" {
		t.Fatalf("negative dash interval must retain its native diagnostic: %q / %v", rejected.nativeBlock, err)
	}

}

func writePoster(t *testing.T, ctx context.Context) string {
	t.Helper()
	doc, err := figcodec.NewDocument(ctx, "海报")
	if err != nil {
		t.Fatal(err)
	}
	page := doc.Pages()[0]
	var bitmap bytes.Buffer
	if err := png.Encode(&bitmap, image.NewRGBA(image.Rect(0, 0, 3, 2))); err != nil {
		t.Fatal(err)
	}
	if _, err := doc.AddLayer(ctx, figcodec.LayerSpec{
		Parent: page, Kind: "RECTANGLE", Name: "原图",
		Bounds: figcodec.Bounds{Width: 600, Height: 360}, Image: bitmap.Bytes(),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := doc.AddLayer(ctx, figcodec.LayerSpec{
		Parent: page, Kind: "TEXT", Name: "标题", Text: "独立文字层",
		Bounds: figcodec.Bounds{X: 30, Y: 30, Width: 400, Height: 100},
		Solid:  &figcodec.Color{R: 1, G: 1, B: 1, A: 1}, FontFamily: "Noto Sans SC", FontStyle: "Bold", FontSize: 40,
	}); err != nil {
		t.Fatal(err)
	}
	source, err := os.Create(filepath.Join(t.TempDir(), "poster.fig"))
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(doc.Write(ctx, source), source.Close()); err != nil {
		t.Fatal(err)
	}
	return source.Name()
}

func readObject(t *testing.T, output any, target string, object bundle.Object) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(target, object.Path))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, output); err != nil {
		t.Fatal(err)
	}
}

func TestMaterialRichTextNativeSourceProjection(t *testing.T) {
	ctx := t.Context()
	doc := openSceneFixture(t, "material3.fig")
	scene, err := newSceneProjection(ctx, doc)
	if err != nil {
		t.Fatal(err)
	}
	var total, supported int
	for _, id := range doc.Nodes() {
		node, _ := doc.Node(id)
		if node.Kind != "TEXT" {
			continue
		}
		source, _, err := doc.TextData(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if !figcodec.HasTextRuns(source) {
			continue
		}
		total++
		scene.nativeBlock = ""
		layer, err := scene.projectNode(ctx, node, false)
		if err != nil || scene.nativeBlock != "" {
			t.Logf("源图层 %s 诊断 %s %v", id, scene.nativeBlock, err)
			if id == (figcodec.ID{Session: 54727, Local: 23655}) {
				t.Fatalf("Material 富文本主例未通过原生能力检查")
			}
			continue
		}
		supported++
		if id == (figcodec.ID{Session: 54727, Local: 23655}) {
			runs, _ := layer["styleRuns"].([]map[string]any)
			glyphs, _ := layer["derivedTextGlyphs"].([]map[string]any)
			if len(runs) != 2 || len(glyphs) != 383 {
				t.Fatalf("场景投影丢失真实样式区间或字形: %d / %d", len(runs), len(glyphs))
			}
		}
		t.Logf("源图层 %s 原生排版和绘制能力检查通过", id)
	}
	if total < 15 || supported == 0 {
		t.Fatalf("源富文本覆盖过低: %d 个候选，%d 个支持", total, supported)
	}
	t.Logf("Material 富文本原生能力检查 %d/%d 个源文字图层通过", supported, total)
}

func TestMaterialPlacedTextRetainsArchivedGlyphs(t *testing.T) {
	doc := openSceneFixture(t, "material3.fig")
	for _, sample := range []struct {
		name, text            string
		root, source          figcodec.ID
		width, height, glyphs int
	}{
		{"Badges", "Badges", figcodec.ID{Session: 52040, Local: 21669}, figcodec.ID{Session: 52040, Local: 21482}, 268, 94, 6},
		{"Snackbar", "Two-line snackbar with longer \naction and close affordance", figcodec.ID{Session: 53977, Local: 34280}, figcodec.ID{Session: 53977, Local: 33578}, 312, 40, 57},
	} {
		t.Run(sample.name, func(t *testing.T) {
			scene := projectFixtureOccurrences(t, doc, sample.root)
			for _, layer := range scene.nodes {
				if layer["componentId"] != sample.source.String() || layer["text"] != sample.text {
					continue
				}
				glyphs, _ := layer["derivedTextGlyphs"].([]map[string]any)
				encoded, err := json.Marshal(layer["derivedLayout"])
				if err != nil {
					t.Fatal(err)
				}
				var layout struct {
					Width  int `json:"width"`
					Height int `json:"height"`
				}
				if err := json.Unmarshal(encoded, &layout); err != nil {
					t.Fatal(err)
				}
				encodedHeight, err := json.Marshal(layer["derivedTextHeight"], preparedJSONOptions)
				var height float64
				if err != nil {
					t.Fatal(err)
				}
				if err := json.Unmarshal(encodedHeight, &height); err != nil {
					t.Fatal(err)
				}
				if len(glyphs) != sample.glyphs || layout.Width != sample.width || layout.Height != sample.height || height != float64(sample.height) {
					t.Fatalf("实例 %s 的存档字形或布局丢失: glyphs=%d layout=%v textHeight=%v", sample.root, len(glyphs), layout, layer["derivedTextHeight"])
				}
				return
			}
			t.Fatalf("未找到放置 %s 下的文字图层 %s", sample.root, sample.source)
		})
	}
}

func TestMaterialRootEffectsKeepAuthoredShadowsAndNativeCache(t *testing.T) {
	ctx := t.Context()
	doc := openSceneFixture(t, "material3.fig")
	overridden := figcodec.ID{Session: 52350, Local: 28371}
	inherited := figcodec.ID{Session: 52350, Local: 28309}
	scene := projectFixtureOccurrences(t, doc, overridden, inherited)
	styles := figcodec.NewStyleResolver(doc)
	for _, tc := range []struct {
		id          figcodec.ID
		firstRadius float32
	}{{overridden, 6}, {inherited, 2}} {
		t.Run(tc.id.String(), func(t *testing.T) {
			layer := scene.nodes[tc.id]
			effects, _ := layer["effects"].([]map[string]any)
			if layer["effectStyleId"] != "50732:11954" || len(effects) != 2 || effects[0]["radius"] != tc.firstRadius {
				t.Fatalf("审阅图层的阴影样式与原稿声明不一致: style=%v, effects=%v", layer["effectStyleId"], effects)
			}
			err := doc.WalkInstance(ctx, tc.id, func(occ figcodec.InstanceOccurrence, _ func() error) error {
				cached, err := styles.OccurrenceEffects(ctx, occ, nil)
				if err != nil {
					return err
				}
				if len(cached) != 2 || cached[0].Radius != 2 || cached[1].Radius != 3 {
					t.Errorf("原生绘制没有采用该放置路径保存的阴影: %+v", cached)
				}
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestGoldInstanceProjectsShadowWithoutDuplicatingSourceRecord(t *testing.T) {
	doc := openSceneFixture(t, "gold-preview.fig")
	owner := figcodec.ID{Session: 1, Local: 3502}
	source := figcodec.ID{Session: 1, Local: 1711}
	scene := projectFixtureOccurrences(t, doc, owner)
	authored := scene.nodes[source]["source"].(sourceRecord)
	raw, _ := authored.FIG.RawNodeFields["effects"].([]any)
	if authored.ID != source.String() || len(raw) != 1 || raw[0].(map[string]any)["colorVar"] == nil {
		t.Fatalf("原稿 %s 未保留真实效果变量: %v", source, raw)
	}
	var selected map[string]any
	pending := []figcodec.ID{owner}
	for len(pending) != 0 {
		current := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		layer := scene.nodes[current]
		if layer["componentId"] == source.String() {
			selected = layer
			break
		}
		children, err := preparedChildIDs(layer)
		if err != nil {
			t.Fatal(err)
		}
		pending = append(pending, children...)
	}
	if selected == nil {
		t.Fatal("审阅器未包含选中放置")
	}
	record := selected["source"].(sourceRecord)
	if _, wrong := record.FIG.RawNodeFields["effects"]; wrong {
		t.Fatal("合成副本的源字段重复保存了效果变量声明")
	}
	values := selected["effects"].([]map[string]any)
	if selected["effectStyleId"] != "1:1603" || len(values) != 1 || values[0]["spread"] != float32(2) {
		t.Fatal("审阅器缺少当前放置的阴影或样式链接")
	}
}

func TestGoldScaledChildDimensionsRetainSourcePrecision(t *testing.T) {
	doc := openSceneFixture(t, "gold-preview.fig")
	root := figcodec.ID{Session: 1, Local: 3503}
	scene := projectFixtureOccurrences(t, doc, root)
	pending := []figcodec.ID{root}
	for len(pending) != 0 {
		id := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		layer := scene.nodes[id]
		if layer["componentId"] == "1:1809" {
			const scale = 0.8908441662788391
			if layer["width"] != float64(2577*scale) || layer["height"] != float64(20*scale) {
				t.Fatalf("原稿按比例计算的尺寸失去精度: %v × %v", layer["width"], layer["height"])
			}
			return
		}
		children, err := preparedChildIDs(layer)
		if err != nil {
			t.Fatal(err)
		}
		pending = append(pending, children...)
	}
	t.Fatal("没有找到输入实例内的原始组件 1:1809")
}

func TestMaterialOutlinedIconRetainsAxesWithoutRequestingTextDrawing(t *testing.T) {
	ctx := t.Context()
	doc := openSceneFixture(t, "material3.fig")
	id := figcodec.ID{Session: 54639, Local: 25656}
	icon, found := doc.Node(id)
	if !found || icon.Kind != "VECTOR" {
		t.Fatal("Material 原稿中缺少已转曲标志")
	}
	scene, err := newSceneProjection(ctx, doc)
	if err != nil {
		t.Fatal(err)
	}
	layer, err := scene.projectNode(ctx, icon, false)
	if axes, _ := layer["fontVariations"].([]map[string]any); err != nil || scene.nativeBlock != "" || len(axes) != 3 || layer["vectorNetwork"] == nil {
		t.Fatalf("原图标丢失轮廓、字体轴或错误请求文字绘制：%v / %s / %v", err, scene.nativeBlock, axes)
	}
	props, err := scene.readProjectionFields(ctx, icon)
	if err != nil {
		t.Fatal(err)
	}
	// A nonempty text layer with the icon's three variation axes must still
	// request native validation. The vector itself has no characters.
	var text figcodec.Node
	for _, candidateID := range doc.Nodes() {
		candidate, _ := doc.Node(candidateID)
		if candidate.Kind == "TEXT" && candidate.Text != "" {
			text = candidate
			break
		}
	}
	if text.Kind != "TEXT" {
		t.Fatal("Material 原稿缺少非空文字对照")
	}
	if err := scene.projectTextMetadata(ctx, make(map[string]any), text, props.metadata); err != nil || scene.nativeBlock == "" {
		t.Fatalf("真实文字仍须验证原生绘制的字体轴：%v", err)
	}
}

func TestCompactReviewRetainsOrdinaryResourceBudget(t *testing.T) {
	target := t.TempDir()
	m, err := PrepareCompact(t.Context(), writePoster(t, t.Context()), target)
	if err != nil {
		t.Fatal(err)
	}
	if m.ParserVersion != bundle.CompactGoParserVersion || m.Schema != bundle.LargeSchema {
		t.Fatal("普通压缩包身份错误", m.ParserVersion, m.Schema)
	}
	m.TotalNodes = bundle.MaxNodes + 1
	if err := m.Validate(m.Source); err == nil {
		t.Fatal("普通压缩包不应使用专用大稿节点预算")
	}
	m.TotalNodes = 4
	m.Source.Size = bundle.MaxCompactSourceBytes + 1
	if err := m.Validate(m.Source); err == nil {
		t.Fatal("普通压缩包不应接收超过小原件预算的输入")
	}
}
