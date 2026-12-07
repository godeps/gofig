package prepare

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json/v2"
	"errors"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/godeps/gofig/bundle"
	figcodec "github.com/godeps/gofig/codec"
	"github.com/godeps/gofig/codec/kiwi"
)

func TestProjectionStageReadsCompressedAndUncompressedRecordsInAnyOrder(t *testing.T) {
	stage, err := startProjectionStage(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := stage.close(); err != nil {
			t.Error(err)
		}
	})
	large := map[string]string{"description": strings.Repeat("scene layer description ", 170)}
	small := []string{"1:2", "1:3"}
	first, err := stage.write(large, occurrenceTemplate{})
	if err != nil {
		t.Fatal(err)
	}
	second, err := stage.write(small, occurrenceTemplate{})
	if err != nil {
		t.Fatal(err)
	}
	if first.storedSize >= first.size || second.storedSize != second.size || second.offset != int64(first.storedSize) {
		t.Fatalf("压缩记录的长度或偏移不符: %d/%d, %d/%d, %d", first.storedSize, first.size, second.storedSize, second.size, second.offset)
	}
	got, err := json.Marshal([]stagedJSON{second, first, second}, json.Deterministic(true))
	if err != nil {
		t.Fatal(err)
	}
	want, err := json.Marshal([]any{small, large, small}, json.Deterministic(true))
	if err != nil || !bytes.Equal(got, want) {
		t.Fatal("暂存改变了随机顺序读取的 JSON", err)
	}
	if err := stage.file.Truncate(second.offset); err != nil {
		t.Fatal(err)
	}
	if _, err := json.Marshal(second); err == nil {
		t.Fatal("应拒绝被截断的暂存记录")
	}
}

func TestStagedProjectionPreservesComponentClaimsAndPreparedObjects(t *testing.T) {
	ctx := t.Context()
	doc := openSceneFixture(t, "variable-override-precedence.fig")
	inMemory, err := project(ctx, doc)
	if err != nil {
		t.Fatal(err)
	}
	stageDir := t.TempDir()
	stage, err := startProjectionStage(stageDir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := stage.close(); err != nil {
			t.Error(err)
		}
	})
	staged, err := projectScene(ctx, doc, stage, false, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(staged.staged) == 0 || len(staged.nodes) >= len(inMemory.nodes) || len(staged.staged)+len(staged.nodes) != len(inMemory.nodes) {
		t.Fatalf("暂存没有释放已完成的场景: %d -> %d + %d", len(inMemory.nodes), len(staged.nodes), len(staged.staged))
	}
	source := bundle.Source{SHA256: bundle.Digest([]byte("variable-override-precedence")), Size: 1}
	expected, err := writePrepared(ctx, t.TempDir(), source, inMemory)
	if err != nil {
		t.Fatal(err)
	}
	actual, err := writePrepared(ctx, t.TempDir(), source, staged)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(expected, actual) {
		t.Fatal("暂存产生了不同的清单或对象摘要")
	}
	if _, err := os.Stat(stage.file.Name()); err != nil {
		t.Fatal(err)
	}
}

func TestLargeProjectionSpoolsTemplatesWithoutChangingPreparedContent(t *testing.T) {
	for _, fixture := range []string{"variable-override-precedence.fig", "gold-preview.fig"} {
		t.Run(fixture, func(t *testing.T) {
			checkLargeProjectionParity(t, openSceneFixture(t, fixture))
		})
	}
}

func checkLargeProjectionParity(t *testing.T, doc *figcodec.Document) (*sceneProjection, *sceneProjection) {
	t.Helper()
	ctx := t.Context()
	baseline, err := projectScene(ctx, doc, nil, false, true)
	if err != nil {
		t.Fatal(err)
	}
	stage := testProjectionStage(t)
	actual, err := projectScene(ctx, doc, stage, false, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(actual.nodes) != len(doc.Pages())+1 || len(actual.staged)+len(actual.nodes) != len(baseline.nodes) ||
		len(actual.componentCache.entries) != 0 || stage.templates.data != nil {
		t.Fatalf("未按组件作用域释放投影: %d / %d", len(actual.nodes), len(actual.staged))
	}
	var roots, descendants int
	for id, stored := range actual.staged {
		if !stored.template {
			continue
		}
		template, err := stage.readTemplate(stored.stageRecord)
		if err != nil || !reflect.DeepEqual(template.Layer, baseline.nodes[id]) {
			t.Fatalf("读回组件模板 %s 的具体值不符: %v", id, err)
		}
		if template.Placement == nil {
			roots++
		} else {
			descendants++
		}
	}
	if roots == 0 || descendants == 0 {
		t.Fatalf("样稿未覆盖原始实例根和派生模板: %d / %d", roots, descendants)
	}

	pages := doc.Pages()
	forward := make(map[figcodec.ID][]string, len(pages))
	pageIDs := func(scene *sceneProjection, page figcodec.ID) []string {
		entries := scene.publicationPages().pageNodes(page)
		ids := make([]string, 0, len(entries))
		for _, entry := range entries {
			ids = append(ids, entry[0].(string))
		}
		return ids
	}
	for _, page := range pages {
		forward[page] = pageIDs(baseline, page)
	}
	for _, page := range slices.Backward(pages) {
		if !slices.Equal(forward[page], pageIDs(actual, page)) {
			t.Fatalf("逆序访问页面 %s 时，公开图层 ID 或保存顺序不符", page)
		}
	}
	for _, page := range pages {
		if !slices.Equal(forward[page], pageIDs(actual, page)) {
			t.Fatalf("再次访问页面 %s 时，公开图层 ID 或保存顺序不符", page)
		}
	}

	origin := bundle.Source{SHA256: bundle.Digest([]byte(t.Name())), Size: 1}
	wantDir, gotDir := t.TempDir(), t.TempDir()
	want, err := writePrepared(ctx, wantDir, origin, baseline)
	if err != nil {
		t.Fatal(err)
	}
	got, err := writePrepared(ctx, gotDir, origin, actual)
	if err != nil {
		t.Fatal(err)
	}
	if got.Schema != bundle.LargeSchema || got.ParserVersion != bundle.LargeGoParserVersion || !reflect.DeepEqual(got, want) {
		t.Fatal("磁盘暂存改变了大稿清单或压缩与解压后的内容摘要")
	}
	sameBytes := func(path string) {
		t.Helper()
		expected, err := os.ReadFile(filepath.Join(wantDir, path))
		if err != nil {
			t.Fatal(err)
		}
		observed, err := os.ReadFile(filepath.Join(gotDir, path))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(expected, observed) {
			t.Fatalf("文件 %s 的字节发生变化", path)
		}
	}
	sameBytes("manifest.json")
	for _, object := range want.Objects {
		sameBytes(object.Path)
	}
	return baseline, actual
}

func testProjectionStage(t *testing.T) *projectionStage {
	t.Helper()
	stage, err := startProjectionStage(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := stage.close(); err != nil {
			t.Error(err)
		}
		if _, err := os.Stat(stage.file.Name()); !os.IsNotExist(err) {
			t.Errorf("暂存文件未清理: %v", err)
		}
	})
	return stage
}

func TestComponentTemplateReadFailsAfterCorruptionOrCancellation(t *testing.T) {
	ctx := t.Context()
	stage := testProjectionStage(t)
	template := occurrenceTemplate{Layer: map[string]any{"width": float32(12)}}
	payload, err := stage.write(template.Layer, template)
	if err != nil {
		t.Fatal(err)
	}
	id := figcodec.ID{Local: 1}
	scene := &sceneProjection{projectionLayers: projectionLayers{stage: stage, staged: map[figcodec.ID]stagedLayer{id: {stageRecord: payload.stageRecord}}}}
	if _, err := scene.componentLayer(ctx, id); err != nil {
		t.Fatal(err)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := scene.componentLayer(canceled, id); !errors.Is(err, context.Canceled) {
		t.Fatalf("未传递缓存模板的取消信号: %v", err)
	}
	scene.componentCache = componentLayerCache{}
	// 将二进制数据改成另一条结构合法的记录，仍须检查校验和。
	replacement := occurrenceTemplate{Layer: map[string]any{"width": float32(42)}}
	data, err := stage.templates.encode(replacement)
	if err != nil || len(data) != int(payload.storedSize) {
		t.Fatalf("测试记录长度不符: %v", err)
	}
	if _, err := stage.file.WriteAt(data, payload.offset); err != nil {
		t.Fatal(err)
	}
	if _, err := scene.componentLayer(ctx, id); err == nil {
		t.Fatal("应该拒绝校验和不符的组件模板")
	}
	if err := stage.file.Truncate(payload.offset); err != nil {
		t.Fatal(err)
	}
	if _, err := json.Marshal(payload, preparedJSONOptions); err == nil {
		t.Fatal("应该拒绝被截断的组件模板")
	}
}

func TestTemplateStageKeepsLogicalAndPhysicalBudgets(t *testing.T) {
	stage := testProjectionStage(t)
	template := occurrenceTemplate{Layer: map[string]any{"width": float32(12)}}
	stage.logicalBytes = maxStageBytes - 2
	if _, err := stage.write(template.Layer, template); !errors.Is(err, kiwi.ErrLimit) {
		t.Fatalf("暂存模板未执行准备包的逻辑预算: %v", err)
	}
	stage.logicalBytes = 0
	stage.offset = maxStageBytes - 2
	if _, err := stage.write(template.Layer, template); !errors.Is(err, kiwi.ErrLimit) {
		t.Fatalf("暂存模板未执行临时文件的物理预算: %v", err)
	}
}

func TestStagedNestedPlacementPreservesAuthoredAndDerivedState(t *testing.T) {
	id := func(local uint32) figcodec.ID { return figcodec.ID{Session: 1, Local: local} }
	guid := func(id figcodec.ID) map[string]any {
		return map[string]any{"sessionID": id.Session, "localID": id.Local}
	}
	node := func(id, parent figcodec.ID, position, kind string, w, h float32) map[string]any {
		row := map[string]any{
			"guid": guid(id), "type": kind, "phase": "CREATED",
			"size": map[string]any{"x": w, "y": h},
		}
		if kind != "DOCUMENT" {
			row["parentIndex"] = map[string]any{"guid": guid(parent), "position": position}
		}
		return row
	}
	path := func(ids ...figcodec.ID) map[string]any {
		guids := make([]any, 0, len(ids))
		for _, id := range ids {
			guids = append(guids, guid(id))
		}
		return map[string]any{"guids": guids}
	}
	root, page, library := id(1), id(2), id(3)
	outer, middle, inner := id(4), id(6), id(8)
	outerDef, middleDef, innerDef := id(5), id(7), id(9)
	vector, swapped, swapDef, swapLeaf, visibility := id(10), id(11), id(12), id(13), id(14)
	variantSet, variantProperty := id(15), id(16)
	commands := binary.LittleEndian.AppendUint32([]byte{1}, math.Float32bits(3.2))
	commands = binary.LittleEndian.AppendUint32(commands, math.Float32bits(-2.3))
	commands = append(commands, 0)
	shape := node(vector, innerDef, "a", "VECTOR", 3.125, 5)
	shape["horizontalConstraint"], shape["verticalConstraint"] = "SCALE", "SCALE"
	shape["fillGeometry"] = []any{map[string]any{"commandsBlob": uint32(0)}}
	innerInstance := node(inner, middleDef, "a", "INSTANCE", 16, 17)
	innerInstance["horizontalConstraint"] = "CENTER"
	innerInstance["pluginData"] = []any{map[string]any{"pluginID": "tester", "key": "origin", "value": "placement"}}

	innerInstance["symbolData"] = map[string]any{
		"symbolID": guid(innerDef),
		"symbolOverrides": []any{map[string]any{
			"guidPath": path(innerDef), "exportBackgroundDisabled": true,
		}},
	}
	innerInstance["componentPropAssignments"] = []any{
		map[string]any{"defID": guid(visibility), "value": map[string]any{"boolValue": false}},
	}
	middleInstance := node(middle, outerDef, "a", "INSTANCE", 16, 17)
	middleInstance["symbolData"] = map[string]any{
		"symbolID":        guid(middleDef),
		"symbolOverrides": []any{map[string]any{"guidPath": path(inner), "name": "saved", "pluginRelaunchData": []any{}}},
	}
	middleInstance["derivedSymbolData"] = []any{map[string]any{
		"guidPath": path(inner), "strokeGeometry": []any{},
		"size": map[string]any{"x": float32(16), "y": float32(17)},
	}}
	outerInstance := node(outer, page, "a", "INSTANCE", 16*0.8, 17*0.8)
	outerInstance["symbolData"] = map[string]any{"symbolID": guid(outerDef), "uniformScaleFactor": float32(0.8)}
	swappedInstance := node(swapped, page, "b", "INSTANCE", 16, 17)
	swappedInstance["symbolData"] = map[string]any{
		"symbolID":        guid(outerDef),
		"symbolOverrides": []any{map[string]any{"guidPath": path(middle, inner), "overriddenSymbolID": guid(swapDef)}},
	}
	replacement := node(swapLeaf, swapDef, "a", "RECTANGLE", 16, 17)
	replacement["visible"] = true
	replacement["parameterConsumptionMap"] = map[string]any{"entries": []any{map[string]any{
		"variableField": "VISIBLE",
		"variableData": map[string]any{"dataType": "PROP_REF", "value": map[string]any{
			"propRefValue": map[string]any{"defId": guid(visibility)},
		}},
	}}}
	variantContainer := node(variantSet, library, "d", "FRAME", 16, 17)
	variantContainer["pluginData"] = []any{map[string]any{"pluginID": "open-pencil", "key": "nodeType", "value": "COMPONENT_SET"}}
	variant := node(swapDef, variantSet, "a", "SYMBOL", 16, 17)
	variant["horizontalConstraint"], variant["verticalConstraint"] = "SCALE", "MAX"
	variant["pluginData"] = []any{map[string]any{"pluginID": "tester", "key": "origin", "value": "replacement"}}
	variant["pluginRelaunchData"] = []any{map[string]any{"pluginID": "tester", "command": "should-be-cleared"}}

	variant["variantPropSpecs"] = []any{map[string]any{"propDefId": guid(variantProperty), "value": "selected"}}
	doc := documentWithIdentityRecords(t, []any{
		variantContainer, swappedInstance, replacement, variant,
		middleInstance, shape, outerInstance, node(library, root, "b", "CANVAS", 100, 100),
		node(root, root, "", "DOCUMENT", 100, 100), node(page, root, "a", "CANVAS", 100, 100),
		node(outerDef, library, "a", "SYMBOL", 16, 17), node(middleDef, library, "b", "SYMBOL", 16, 17),
		node(innerDef, library, "c", "SYMBOL", 24, 24), innerInstance,
	}, map[string]any{"bytes": commands})
	baseline, actual := checkLargeProjectionParity(t, doc)
	if values := baseline.nodes[swapDef]["componentPropertyValues"]; !reflect.DeepEqual(values, map[string]string{variantProperty.String(): "selected"}) {
		t.Fatal("没有保留组件集定义范围内的变体值")
	}
	var sawSaved, sawInherited bool
	for key, stored := range actual.staged {
		if !stored.template {
			continue
		}
		template, err := actual.stage.readTemplate(stored.stageRecord)
		if err != nil {
			t.Fatal(err)
		}
		if template.Placement == nil {
			continue
		}
		placement := template.Placement
		if placement.Source == inner && placement.SavedName && placement.SavedStroke {
			sawSaved = placement.SourceOverrides["exportBackgroundDisabled"] == true &&
				placement.OutlineSize == [2]float64{16, 17} && template.Layer["name"] == "saved" &&
				reflect.DeepEqual(template.Layer["strokeGeometry"], []map[string]any{})
		}
		if placement.Source == vector && placement.Outlines != nil {
			outline := placement.Outlines[0]
			blob := outline.Paths[0]["commandsBlob"].(storedBinary).Bytes
			sourceSize := [2]float64{3.125, 5}
			placedSize := [2]float64{16, 17}
			scaleX, scaleY := placedSize[0]/24, placedSize[1]/24
			want := [2]float64{sourceSize[0] * scaleX / sourceSize[0], sourceSize[1] * scaleY / sourceSize[1]}
			sawInherited = bytes.Equal(blob, commands) && outline.Scale == want
			if !sawInherited {
				t.Fatalf("没有保留原始路径及双精度约束比例: %s %v", key, outline.Scale)
			}
		}
	}
	if !sawSaved || !sawInherited {
		t.Fatalf("未覆盖暂存的已保存字段或继承路径: %t / %t", sawSaved, sawInherited)
	}
	leaf := func(id figcodec.ID) map[string]any {
		t.Helper()
		layer := baseline.nodes[id]
		for range 3 {
			children, err := preparedChildIDs(layer)
			if err != nil || len(children) != 1 {
				t.Fatalf("测试实例缺少嵌套放置: %v", err)
			}
			layer = baseline.nodes[children[0]]
		}
		return layer
	}
	replacementParent, err := figcodec.ParseID(leaf(swapped)["parentId"].(string))
	if err != nil {
		t.Fatal(err)
	}
	placed := baseline.nodes[replacementParent]
	if placed["horizontalConstraint"] != "CENTER" || placed["verticalConstraint"] != "MAX" {
		t.Fatalf("placed and inherited constraints: %v / %v", placed["horizontalConstraint"], placed["verticalConstraint"])
	}
	if plugins, ok := placed["pluginData"].([]figcodec.PluginDataEntry); !ok || len(plugins) != 1 || plugins[0].Value != "placement" {
		t.Fatalf("placement plugin data lost: %v", placed["pluginData"])
	}
	if relaunch, ok := placed["pluginRelaunchData"].([]map[string]any); !ok || relaunch == nil || len(relaunch) != 0 {
		t.Fatalf("ancestor's explicitly empty plugin commands lost: %v", placed["pluginRelaunchData"])
	}
	if layer := leaf(swapped); layer["componentId"] != swapLeaf.String() || layer["visible"] != false {
		t.Fatal("替换后的子层没有应用源实例的可见性赋值")
	}
	blob := leaf(outer)["fillGeometry"].([]map[string]any)[0]["commandsBlob"].(storedBinary).Bytes
	if x, y := binary.LittleEndian.Uint32(blob[1:]), binary.LittleEndian.Uint32(blob[5:]); x != 0x3fda740e || y != 0xbfa6d3a0 {
		t.Fatalf("外层实例含二次舍入的路径坐标: %x / %x", x, y)
	}
}

func TestTemplateStageRetainsConcreteFieldRepresentations(t *testing.T) {
	version := int32(7)
	negativeZero := math.Copysign(0, -1)
	payload32, payload64 := uint32(0x7fa00007), uint64(0x7ff0000000000017)
	source := sourceRecord{FIG: sourceFIG{
		DerivedSymbolDataLayoutVersion: &version,
		Layout: map[string]any{
			"stackMode":    storedUndefined,
			"stackSpacing": float32(0),
		},
		RawNodeFields: map[string]any{"commandsBlob": storedFIGBlob{Data: storedBytes([]byte{0, 2, 1})}},
	}}
	template := occurrenceTemplate{Layer: map[string]any{
		"source":     source,
		"claims":     []preparedEntry{{"radius", float32(0.2)}, {"name", ""}},
		"emptyPaths": []map[string]any{},
		"nilPaths":   []map[string]any(nil),
		"nilBlob":    (*storedBinary)(nil),
		"negative32": float32(negativeZero),
		"negative64": negativeZero,
		"payload32":  math.Float32frombits(payload32),
		"payload64":  math.Float64frombits(payload64),
	}}
	var codec templateStageCodec
	data, err := codec.encode(template)
	if err != nil {
		t.Fatal(err)
	}
	restored, err := codec.decode(data)
	if err != nil {
		t.Fatal(err)
	}
	if math.Float32bits(restored.Layer["payload32"].(float32)) != payload32 ||
		math.Float64bits(restored.Layer["payload64"].(float64)) != payload64 ||
		!math.Signbit(float64(restored.Layer["negative32"].(float32))) ||
		!math.Signbit(restored.Layer["negative64"].(float64)) {
		t.Fatal("组件暂存改变了浮点位模式")
	}
	for _, field := range []string{"source", "claims", "emptyPaths", "nilPaths", "nilBlob"} {
		if !reflect.DeepEqual(restored.Layer[field], template.Layer[field]) {
			t.Fatalf("组件暂存改变了 %s 的 Go 值", field)
		}
	}
}
