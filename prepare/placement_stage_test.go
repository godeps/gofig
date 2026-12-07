package prepare

import (
	"bytes"
	"encoding/json/v2"
	"errors"
	"math"
	"reflect"
	"strings"
	"testing"

	figcodec "github.com/godeps/gofig/codec"
)

func TestStagedOccurrencePlacementRetainsScaledNativeState(t *testing.T) {
	rows := []any{
		map[string]any{"guid": placementGUID(0), "type": "DOCUMENT", "phase": "CREATED"},
		placementRow(1, 0, "CANVAS", 0, 0),
		placementRow(2, 1, "FRAME", 20, 11),
		placementRow(3, 1, "FRAME", 35, 14),
	}
	sourceFields := rows[2].(map[string]any)
	sourceFields["minSize"] = map[string]any{"value": map[string]any{"x": float32(3), "y": float32(0)}}
	sourceFields["maxSize"] = map[string]any{"value": map[string]any{"x": float32(19), "y": float32(0)}}
	sourceFields["rectangleTopLeftCornerRadius"] = float32(1.25)
	sourceFields["stackPadding"] = float32(2)
	definitionFields := rows[3].(map[string]any)
	definitionFields["stackMode"], definitionFields["stackWrap"] = "HORIZONTAL", "WRAP"
	definitionFields["stackPaddingRight"], definitionFields["stackVerticalPadding"] = float32(7), float32(0)
	definitionFields["stackSpacing"], definitionFields["stackCounterSpacing"] = float32(9), float32(3)
	definitionFields["stackCounterAlignContent"] = "SPACE_BETWEEN"
	definitionFields["stackReverseZIndex"] = true
	definitionFields["pluginData"] = []any{map[string]any{"pluginID": "open-pencil", "key": "layoutDirection", "value": "RTL"}}
	doc := documentWithIdentityRecords(t, rows)
	source, _ := doc.Node(figcodec.ID{Local: 2})
	definition, _ := doc.Node(figcodec.ID{Local: 3})
	effective := source
	effective.Stack = figcodec.InheritInstanceStack(source.Stack, definition.Stack, map[string]bool{"stackPadding": true})
	effective = figcodec.ScaleInstancePlacement(effective, 1.5)
	edit := figcodec.InstanceEdit{
		Size: &[2]float32{21, 13}, Transform: &[6]float32{1, 0, 5, 0, 1, 3},
		StackPrimarySizing: "FIXED", StackCounterSizing: "RESIZE_TO_FIT", StackPrimaryAlign: "MAX", StackCounterAlign: "CENTER",
		StackChildAlign: "STRETCH", StackPositioning: "ABSOLUTE", StackDistances: map[string]float32{"stackSpacing": 4, "stackChildPrimaryGrow": 2},
		CornerRadius: new(float32(2)), CornerRadii: [4]*float32{nil, new(float32(6)), nil, new(float32(0))},
		SeparateCorners: new(true), CornerSmoothing: new(float32(0.25)), StrokeWeight: new(float32(3)),
		SeparateBorder: new(true), StrokeAlign: new("OUTSIDE"), StrokeJoin: new("BEVEL"),
	}
	effective = edit.ApplyAppearance(edit.ApplyLayout(edit.Place(effective, 1.5), 1.5), 1.5)
	effective.ResizeToFit, effective.Visible, effective.MainSymbol, effective.Text = true, false, definition.ID, "已放置"
	effective.HorizontalConstraint, effective.VerticalConstraint = "STRETCH", "SCALE"
	stack := effective.Stack.State()
	if effective.Width != 31.5 || effective.Height != 19.5 || effective.CornerRadii != [4]float32{1.875, 9, 0, 0} ||
		effective.CornerRadiiSet != [4]bool{true, true, false, true} || stack.Padding != [4]float32{0, 10.5, 3, 3} ||
		stack.PaddingSet != [4]bool{true, true, false, false} || stack.UnsupportedReflow != "" || stack.AlignContent != "SPACE_BETWEEN" ||
		stack.Flow != "RTL" || !stack.Wrap || !stack.ReverseZIndex || *effective.SizeLimits.MinWidth != 4.5 ||
		*effective.SizeLimits.MaxWidth != 28.5 || effective.SizeLimits.MinHeight != nil || *effective.SizeLimits.MaxHeight != 0 {
		t.Fatal("未构造出缩放后的尺寸、独立圆角、原生布局和尺寸限制")
	}
	stage := testProjectionStage(t)
	roundTrip := func(node figcodec.Node) figcodec.Node {
		t.Helper()
		link := map[string]any{"url": "https://example.test/placed-text"}
		placement := stagePlacement(materializedPlacement{node: node, outlineSize: [2]float64{31.5, 19.5}, outlineScale: 1.5, textHyperlink: link, placedTextSize: &[2]float64{43.75, 20}})
		layer := map[string]any{"id": node.ID.String()}
		stored, err := stage.write(layer, occurrenceTemplate{Layer: layer, Placement: &placement})
		if err != nil {
			t.Fatal(err)
		}
		template, err := stage.readTemplate(stored.stageRecord)
		if err != nil {
			t.Fatal(err)
		}
		restored, err := template.Placement.restore(doc)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(restored.textHyperlink, link) {
			t.Fatalf("staged placement lost its node-wide hyperlink: %v", restored.textHyperlink)
		}
		if restored.placedTextSize == nil || *restored.placedTextSize != [2]float64{43.75, 20} {
			t.Fatal("the saved text box changed while staging its reusable occurrence")
		}
		return restored.node
	}
	got := roundTrip(effective)
	if !reflect.DeepEqual(got, effective) {
		t.Fatalf("有效图层恢复错误: %+v / %+v", got, effective)
	}
	*got.SizeLimits.MinWidth = 100
	unchanged, _ := doc.Node(source.ID)
	if *unchanged.SizeLimits.MinWidth != 3 || *effective.SizeLimits.MinWidth != 4.5 {
		t.Fatal("恢复后的尺寸限制仍与源图层或展开期图层共享")
	}

	// 逐位比较 NaN、负零和无穷大，避免浮点比较隐藏编码变化。
	stack.Gap, stack.CrossGap = math.Float32frombits(0x7fa01234), math.Float32frombits(0x80000000)
	effective.Stack = stack.Layout()
	effective.CornerRadii[2], effective.CornerSmoothing = math.Float32frombits(0xffa05678), float32(math.Inf(1))
	effective.SizeLimits.MaxHeight = new(math.Float32frombits(0x7fa09876))
	got = roundTrip(effective)
	if math.Float32bits(got.Stack.Gap) != 0x7fa01234 || math.Float32bits(got.Stack.CrossGap) != 0x80000000 ||
		math.Float32bits(got.CornerRadii[2]) != 0xffa05678 || math.Float32bits(got.CornerSmoothing) != 0x7f800000 ||
		math.Float32bits(*got.SizeLimits.MaxHeight) != 0x7fa09876 {
		t.Fatal("暂存改变了放置数据的浮点位模式")
	}
}

func TestNativeStagedClosureResolvesMaterializedChildLayout(t *testing.T) {
	rows := []any{
		map[string]any{"guid": placementGUID(0), "type": "DOCUMENT", "phase": "CREATED"},
		placementRow(1, 0, "CANVAS", 0, 0),
		placementRow(2, 0, "CANVAS", 0, 0),
		placementRow(3, 2, "SYMBOL", 40, 20),
		placementRow(5, 2, "SYMBOL", 40, 20),
		placementRow(7, 5, "FRAME", 40, 20),
		placementRow(8, 7, "RECTANGLE", 10, 10),
		placementRow(9, 7, "RECTANGLE", 10, 10),
	}
	rows[2].(map[string]any)["internalOnly"] = true
	rows[5].(map[string]any)["stackMode"] = "HORIZONTAL"
	makeInstance := func(id, parent, definition uint32) map[string]any {
		row := placementRow(id, parent, "INSTANCE", 40, 20)
		row["symbolData"] = map[string]any{"symbolID": placementGUID(definition)}
		return row
	}
	outer := func(id uint32, version int32) map[string]any {
		row := makeInstance(id, 1, 3)
		path := map[string]any{"guids": []any{placementGUID(4), placementGUID(7), placementGUID(8)}}
		row["symbolData"].(map[string]any)["symbolOverrides"] = []any{map[string]any{
			"guidPath": path, "size": map[string]any{"x": float32(15), "y": float32(10)},
		}}
		row["derivedSymbolDataLayoutVersion"] = version
		row["derivedSymbolData"] = []any{map[string]any{
			"guidPath": path, "size": map[string]any{"x": float32(18), "y": float32(10)},
		}}
		return row
	}
	doc := documentWithIdentityRecords(t, append(rows, makeInstance(4, 3, 5), outer(10, 1), outer(11, 2), makeInstance(12, 2, 99)))
	ctx := t.Context()
	valid, invalid := figcodec.ID{Local: 10}, figcodec.ID{Local: 11}
	nested := figcodec.ID{Local: 4}
	selected, err := projectScene(ctx, doc, testProjectionStage(t), true, false, nested)
	if err != nil {
		t.Fatal(err)
	}
	if stored := selected.staged[nested]; !stored.template || len(stored.placement.children) != 1 {
		t.Fatal("主组件祖先壳下显式选中的实例没有展开")
	}
	if err := CheckCompatibilityFor(ctx, doc, valid); err != nil {
		t.Fatalf("选区被闭包之外的子层阻止: %v", err)
	}
	admission := testProjectionStage(t)
	admission.admissionOnly = true
	for _, stage := range []*projectionStage{nil, testProjectionStage(t), admission} {
		if _, err := projectScene(ctx, doc, stage, true, false, invalid); !errors.Is(err, ErrUnsupported) || !strings.Contains(err.Error(), "重新计算自动布局") {
			t.Fatalf("没有识别出物化容器中引发重排的源子层覆盖: %v", err)
		}
	}
	hot, err := projectScene(ctx, doc, nil, true, false, valid)
	if err != nil {
		t.Fatal(err)
	}
	stage := testProjectionStage(t)
	cold, err := projectScene(ctx, doc, stage, true, false, valid)
	if err != nil {
		t.Fatal(err)
	}
	assertAdmissionMatchesReadableScene(t, doc, valid, cold)
	if len(hot.nodes) != len(cold.nodes)+len(cold.staged) {
		t.Fatal("暂存改变了严格闭包的图层数量")
	}
	for id, layer := range hot.nodes {
		stored, _ := cold.pageLayer(id)
		full := make(map[string]any)
		completeNode(full, layer, hot.defaults)
		want, err := json.Marshal(full, preparedJSONOptions)
		if err != nil {
			t.Fatal(err)
		}
		if unstaged, ok := stored.(map[string]any); ok {
			clear(full)
			completeNode(full, unstaged, cold.defaults)
			stored = full
		}
		got, err := json.Marshal(stored, preparedJSONOptions)
		if err != nil || !bytes.Equal(want, got) {
			t.Fatalf("暂存改变了严格闭包中的完整图层 %s: %v", id, err)
		}
	}
	var hasTemplate bool
	for id, stored := range cold.staged {
		if stored.template && stored.source == (figcodec.ID{Local: 8}) && hot.nodes[id]["parentId"] != nil {
			hasTemplate = true
			break
		}
	}
	if !hasTemplate {
		t.Fatal("严格暂存路径未写出可复用的普通子图层模板")
	}
	layer := hot.nodes[valid]
	for range 3 {
		children, err := preparedChildIDs(layer)
		if err != nil || len(children) == 0 {
			t.Fatalf("缺少嵌套子图层: %v", err)
		}
		layer = hot.nodes[children[0]]
	}
	if layer["componentId"] != "0:8" || layer["width"] != float64(18) {
		t.Fatalf("未保留源子层 ID 和派生宽度: %v / %v", layer["componentId"], layer["width"])
	}
	claims := hot.nodes[valid]["instanceOverrides"].(map[string]any)["descendants"].(map[string]any)["entries"].([]preparedEntry)
	var widthClaim any
	for _, entry := range claims {
		if entry[0] != layer["id"] {
			continue
		}
		for _, field := range entry[1].(map[string]any)["entries"].([]preparedEntry) {
			if field[0] == "width" {
				widthClaim = field[1]
			}
		}
	}
	if widthClaim != float64(18) {
		t.Fatalf("浏览器覆盖声明没有引用派生宽度: %v", widthClaim)
	}
	geometry, err := doc.InstanceGeometry(ctx, valid)
	if err != nil || geometry.Overrides["0:4/0:7/0:8"].Size == nil || *geometry.Overrides["0:4/0:7/0:8"].Size != [2]float32{15, 10} {
		t.Fatalf("源尺寸声明丢失: %v", err)
	}
}

func placementGUID(id uint32) map[string]any {
	return map[string]any{"sessionID": uint32(0), "localID": id}
}

func placementRow(id, parent uint32, kind string, width, height float32) map[string]any {
	return map[string]any{
		"guid": placementGUID(id), "type": kind, "phase": "CREATED",
		"parentIndex": map[string]any{"guid": placementGUID(parent), "position": figcodec.ID{Local: id}.String()},
		"size":        map[string]any{"x": width, "y": height},
	}
}
