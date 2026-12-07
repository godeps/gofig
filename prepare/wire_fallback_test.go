package prepare

import (
	"bytes"
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	figcodec "github.com/godeps/gofig/codec"
	"github.com/godeps/gofig/codec/kiwi"
)

func TestEncodedWireFallbackProjectionAndRoundTrip(t *testing.T) {
	doc := wireFallbackDocument(t)
	ctx := t.Context()
	scene, err := project(ctx, doc)
	if err != nil {
		t.Fatal(err)
	}
	for id, want := range map[uint32]string{
		2: "RECTANGLE", 3: "RECTANGLE", 4: "RECTANGLE", 5: "RECTANGLE", 6: "VECTOR", 7: "VECTOR",
	} {
		if got := scene.nodes[figcodec.ID{Local: id}]["type"]; got != want {
			t.Errorf("图层 0:%d 投影为 %v，期望 %s", id, got, want)
		}
	}
	code := scene.nodes[figcodec.ID{Local: 3}]
	if code["text"] != "fmt.Println(\"wire\")" || code["fontSize"] != float64(13) || code["textAlignHorizontal"] != "CENTER" {
		t.Fatalf("代码块公共文字字段未投影: %+v", code)
	}
	codeRaw := code["source"].(sourceRecord).FIG.RawNodeFields
	if codeRaw["textData"] == nil || codeRaw["codeBlockLanguage"] != nil || codeRaw["codeBlockTheme"] != nil {
		t.Fatalf("代码块 source 元数据没有遵循 TS 原始字段清单: %+v", codeRaw)
	}
	sliceRaw := scene.nodes[figcodec.ID{Local: 4}]["source"].(sourceRecord).FIG.RawNodeFields
	if exports, ok := sliceRaw["exportSettings"].([]any); !ok || len(exports) != 1 {
		t.Fatalf("SLICE 的导出声明未保留: %+v", sliceRaw)
	}
	plainBrushRaw := scene.nodes[figcodec.ID{Local: 5}]["source"].(sourceRecord).FIG.RawNodeFields
	if plainBrushRaw["brushType"] != "STRETCH" || plainBrushRaw["vectorData"] != nil {
		t.Fatalf("无 vectorData 的 BRUSH source 不符: %+v", plainBrushRaw)
	}
	vector, brush := scene.nodes[figcodec.ID{Local: 6}], scene.nodes[figcodec.ID{Local: 7}]
	for _, field := range []string{"type", "width", "height", "fills", "fillGeometry", "vectorNetwork"} {
		if !reflect.DeepEqual(brush[field], vector[field]) {
			t.Errorf("公开 BRUSH 的 %s 与普通 VECTOR 不同: %v / %v", field, brush[field], vector[field])
		}
	}
	brushRaw := brush["source"].(sourceRecord).FIG.RawNodeFields
	for _, field := range []string{"brushType", "vectorData", "fillGeometry", "fillPaints"} {
		if brushRaw[field] == nil {
			t.Errorf("公开 BRUSH source 缺少 %s: %+v", field, brushRaw)
		}
	}
	if err := CheckCompatibility(ctx, doc); err != nil {
		t.Fatalf("已验证的 wire fallback 无法通过原生门禁: %v", err)
	}

	var first, second bytes.Buffer
	if err := doc.Write(ctx, &first); err != nil {
		t.Fatal(err)
	}
	if err := doc.Write(ctx, &second); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(first.Bytes(), second.Bytes()) {
		t.Fatal("未编辑 FIG 的两次写回字节不同")
	}
	reopened := openWireFallbackBytes(t, first.Bytes())
	for id, want := range map[uint32]string{3: "CODE_BLOCK", 4: "SLICE", 5: "BRUSH", 7: "BRUSH"} {
		node, found := reopened.Node(figcodec.ID{Local: id})
		if !found || node.Kind != want {
			t.Errorf("写回后图层 0:%d 的原始 kind 为 %q，期望 %q", id, node.Kind, want)
		}
	}
	assertWireField(t, reopened, figcodec.ID{Local: 3}, "codeBlockLanguage", "GO")
	assertWireField(t, reopened, figcodec.ID{Local: 3}, "codeBlockTheme", "DRACULA")
	assertWireField(t, reopened, figcodec.ID{Local: 5}, "brushType", "STRETCH")
	if err := os.WriteFile(filepath.Join(t.ArtifactDir(), "native-wire-fallback.fig"), first.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestWidgetStaticProjectionPreservesInteractiveFields(t *testing.T) {
	ctx := t.Context()
	widget := map[string]any{
		"widgetTooltip": "查看详情", "widgetSyncCursor": uint32(42),
		"widgetSyncedState":          map[string]any{"entries": []any{map[string]any{"key": "count", "value": "5"}}},
		"widgetDerivedSubtreeCursor": map[string]any{"sessionID": uint32(18), "counter": uint32(24)},
		"widgetInputBehavior":        "WRAP", "isWidgetStickable": true, "shouldHideCursorsOnWidgetHover": true,
		"widgetMetadata":   map[string]any{"pluginID": "demo", "widgetName": "Picker", "isResizable": true},
		"widgetHoverStyle": map[string]any{"opacity": float32(0.1), "isOpacitySet": true},
		"widgetEvents":     []any{"CLICK", "MOUSE_DOWN"},
		"widgetPropertyMenuItems": []any{map[string]any{"propertyName": "select", "itemType": "DROPDOWN",
			"options": []any{map[string]any{"option": "one", "tooltip": "First"}}, "selectedOption": "one"}},
	}
	child := map[string]any{
		"widgetCachedAncestor": map[string]any{"nodeId": wireFallbackGUID(2)}, "widgetInputTextNodeType": "RICH_TEXT",
		"widgetTooltip": "子层提示", "textData": map[string]any{"characters": "Widget label"},
	}
	records := []any{
		map[string]any{"guid": wireFallbackGUID(0), "phase": "CREATED", "type": "DOCUMENT"},
		wireFallbackLayer(1, 0, "CANVAS", 0, nil),
		wireFallbackLayer(2, 1, "WIDGET", 15, widget), wireFallbackLayer(3, 2, "TEXT", 2, child),
	}
	doc := documentWithIdentityRecords(t, records)
	if err := CheckCompatibility(ctx, doc); err != nil {
		t.Fatal(err)
	}
	scene, err := project(ctx, doc)
	if err != nil {
		t.Fatal(err)
	}
	parent, label := scene.nodes[figcodec.ID{Local: 2}], scene.nodes[figcodec.ID{Local: 3}]
	if parent["type"] != "RECTANGLE" || label["text"] != "Widget label" || label["parentId"] != "0:2" {
		t.Fatalf("小组件的公共图层与文字不完整: %v, %v", parent, label)
	}
	var encoded bytes.Buffer
	if err := doc.Write(ctx, &encoded); err != nil {
		t.Fatal(err)
	}
	roundtrip := openWireFallbackBytes(t, encoded.Bytes())
	for id, fields := range map[uint32]map[string]any{2: widget, 3: child} {
		raw := scene.nodes[figcodec.ID{Local: id}]["source"].(sourceRecord).FIG.RawNodeFields
		for key, value := range fields {
			if key == "textData" {
				continue
			}
			if _, present := raw[key]; present {
				t.Errorf("小组件交互字段进入了静态场景: %s", key)
			}
			assertWireField(t, roundtrip, figcodec.ID{Local: id}, key, value)
		}
	}
	if err := os.WriteFile(filepath.Join(t.ArtifactDir(), "widget-interaction.fig"), encoded.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestNativeUnknownKindsUseRectangleAndPreserveFeatureChecks(t *testing.T) {
	ctx := t.Context()
	for _, kind := range []string{"WIDGET", "STAMP", "TABLE", "TABLE_CELL"} {
		t.Run(kind, func(t *testing.T) {
			records := []any{
				map[string]any{"guid": wireFallbackGUID(0), "phase": "CREATED", "type": "DOCUMENT"},
				wireFallbackLayer(1, 0, "CANVAS", 0, nil),
				wireFallbackLayer(2, 1, kind, 0, map[string]any{"fillPaints": wireFallbackPaint(1, 0, 0)}),
			}
			doc := documentWithIdentityRecords(t, records)
			scene, err := project(ctx, doc)
			if err != nil {
				t.Fatal(err)
			}
			if got := scene.nodes[figcodec.ID{Local: 2}]["type"]; got != "RECTANGLE" {
				t.Fatalf("wire %s projected as %v", kind, got)
			}
			if err := CheckCompatibility(ctx, doc); err != nil {
				t.Fatal(err)
			}
			records[2] = wireFallbackLayer(2, 1, kind, 0, map[string]any{"codeBlockLanguage": "GO"})
			if err := CheckCompatibility(ctx, documentWithIdentityRecords(t, records)); err == nil {
				t.Fatal("invalid field for wire kind bypassed feature checks")
			}
		})
	}
}

func TestExtractedMaterialBrushIsAdmittedOnPublicPage(t *testing.T) {
	source := openSceneFixture(t, "material3.fig")
	sourceID, err := figcodec.ParseID("58741:9796")
	if err != nil {
		t.Fatal(err)
	}
	record := map[string]any{}
	if err := source.VisitFields(t.Context(), sourceID, func(field *kiwi.Field, raw []byte) error {
		value, err := field.DecodeValue(t.Context(), raw, 16<<20)
		if err == nil {
			record[field.Name] = value
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	record["guid"] = wireFallbackGUID(2)
	record["parentIndex"] = map[string]any{"guid": wireFallbackGUID(1), "position": "A"}
	record["internalOnly"] = false
	blobs := []any{}
	copyBlob := func(index uint32) uint32 {
		t.Helper()
		data, found := source.Blob(index)
		if !found {
			t.Fatalf("真实 BRUSH 引用了不存在的 Blob %d", index)
		}
		blobs = append(blobs, map[string]any{"bytes": bytes.Clone(data)})
		return uint32(len(blobs) - 1)
	}
	vectorData := record["vectorData"].(map[string]any)
	vectorData["vectorNetworkBlob"] = copyBlob(vectorData["vectorNetworkBlob"].(uint32))
	for _, field := range []string{"fillGeometry", "strokeGeometry"} {
		paths, _ := record[field].([]any)
		for _, item := range paths {
			path := item.(map[string]any)
			path["commandsBlob"] = copyBlob(path["commandsBlob"].(uint32))
		}
	}
	doc := documentWithIdentityRecords(t, []any{
		map[string]any{"guid": wireFallbackGUID(0), "phase": "CREATED", "type": "DOCUMENT"},
		wireFallbackLayer(1, 0, "CANVAS", 0, nil),
		record,
	}, blobs...)
	node, found := doc.Node(figcodec.ID{Local: 2})
	if !found || node.Kind != "BRUSH" || node.Internal || node.Parent != (figcodec.ID{Local: 1}) || !node.HasVectorData {
		t.Fatalf("真实 BRUSH 没有成为公开页原始图层: %+v", node)
	}
	scene, err := project(t.Context(), doc)
	if err != nil {
		t.Fatal(err)
	}
	layer := scene.nodes[node.ID]
	if layer["type"] != "VECTOR" || layer["vectorNetwork"] == nil || len(layer["fillGeometry"].([]map[string]any)) != 1 {
		t.Fatalf("真实公开 BRUSH 没有完整投影为 VECTOR: %+v", layer)
	}
	if err := CheckCompatibility(t.Context(), doc); err != nil {
		t.Fatalf("真实公开 BRUSH 无法通过原生门禁: %v", err)
	}
}

func wireFallbackDocument(t *testing.T) *figcodec.Document {
	t.Helper()
	vectorData := map[string]any{
		"vectorNetworkBlob": uint32(0),
		"normalizedSize":    map[string]any{"x": float32(20), "y": float32(10)},
	}
	fillGeometry := []any{map[string]any{
		"commandsBlob": uint32(1), "styleID": uint32(0), "windingRule": "NONZERO",
	}}
	blue := wireFallbackPaint(0, 0, 1)
	records := []any{
		map[string]any{"guid": wireFallbackGUID(0), "phase": "CREATED", "type": "DOCUMENT"},
		wireFallbackLayer(1, 0, "CANVAS", 0, nil),
		wireFallbackLayer(2, 1, "RECTANGLE", 0, map[string]any{"fillPaints": wireFallbackPaint(1, 0, 0)}),
		wireFallbackLayer(3, 1, "CODE_BLOCK", 30, map[string]any{
			"codeBlockLanguage": "GO", "codeBlockTheme": "DRACULA", "fontSize": float32(13),
			"textAlignHorizontal": "CENTER", "textData": map[string]any{"characters": "fmt.Println(\"wire\")"},
			"fillPaints": wireFallbackPaint(1, 0, 0),
		}),
		wireFallbackLayer(4, 1, "SLICE", 60, map[string]any{
			"exportSettings": []any{map[string]any{
				"suffix": "@2x", "imageType": "PNG",
				"constraint": map[string]any{"type": "CONTENT_SCALE", "value": float32(2)},
			}},
			"fillPaints": wireFallbackPaint(0, 1, 0),
		}),
		wireFallbackLayer(5, 1, "BRUSH", 90, map[string]any{
			"brushType": "STRETCH", "fillPaints": wireFallbackPaint(1, 0, 1),
		}),
		wireFallbackLayer(6, 1, "VECTOR", 120, map[string]any{
			"vectorData": vectorData, "fillGeometry": fillGeometry, "fillPaints": blue,
		}),
		wireFallbackLayer(7, 1, "BRUSH", 150, map[string]any{
			"brushType": "STRETCH", "vectorData": vectorData, "fillGeometry": fillGeometry, "fillPaints": blue,
		}),
	}
	blobs := []any{
		map[string]any{"bytes": make([]byte, 12)},
		map[string]any{"bytes": wireFallbackRectanglePath(20, 10)},
	}
	return documentWithIdentityRecords(t, records, blobs...)
}

func wireFallbackLayer(id, parent uint32, kind string, x float32, patch map[string]any) map[string]any {
	record := map[string]any{
		"guid": wireFallbackGUID(id), "phase": "CREATED", "type": kind,
		"parentIndex": map[string]any{"guid": wireFallbackGUID(parent), "position": string(rune('A' + id))},
		"size":        map[string]any{"x": float32(20), "y": float32(10)},
		"transform": map[string]any{
			"m00": float32(1), "m01": float32(0), "m02": x,
			"m10": float32(0), "m11": float32(1), "m12": float32(0),
		},
	}
	for key, value := range patch {
		record[key] = value
	}
	return record
}

func wireFallbackGUID(local uint32) map[string]any {
	return map[string]any{"sessionID": uint32(0), "localID": local}
}

func wireFallbackPaint(r, g, b float32) []any {
	return []any{map[string]any{
		"type": "SOLID", "color": map[string]any{"r": r, "g": g, "b": b, "a": float32(1)},
		"visible": true, "opacity": float32(1), "blendMode": "NORMAL",
	}}
}

func wireFallbackRectanglePath(width, height float32) []byte {
	var path []byte
	for index, point := range [][2]float32{{0, 0}, {width, 0}, {width, height}, {0, height}} {
		op := byte(2)
		if index == 0 {
			op = 1
		}
		path = append(path, op)
		path = binary.LittleEndian.AppendUint32(path, math.Float32bits(point[0]))
		path = binary.LittleEndian.AppendUint32(path, math.Float32bits(point[1]))
	}
	return append(path, 0)
}

func openWireFallbackBytes(t *testing.T, data []byte) *figcodec.Document {
	t.Helper()
	input := bytes.NewReader(data)
	archive, err := figcodec.OpenArchive(input, input.Size())
	if err != nil {
		t.Fatal(err)
	}
	doc, err := figcodec.OpenDocument(t.Context(), archive)
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

func assertWireField(t *testing.T, doc *figcodec.Document, id figcodec.ID, name string, want any) {
	t.Helper()
	var got any
	if err := doc.VisitFields(t.Context(), id, func(field *kiwi.Field, raw []byte) error {
		if field.Name != name {
			return nil
		}
		value, err := field.DecodeValue(t.Context(), raw, 65_536)
		got = value
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("图层 %s 字段 %s = %#v，期望 %#v", id, name, got, want)
	}
}
