package canvas

import (
	"bytes"
	"fmt"
	"reflect"
	"testing"

	figcodec "github.com/godeps/gofig/codec"
	"github.com/godeps/gofig/codec/kiwi"
	figprepare "github.com/godeps/gofig/prepare"
)

func TestNativeQueryPropertiesSaveReopen(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	doc, err := figcodec.NewDocument(ctx, "读取属性")
	if err != nil {
		t.Fatal(err)
	}
	page := doc.Pages()[0]
	add := func(parent figcodec.ID, kind, name string) figcodec.ID {
		t.Helper()
		id, err := doc.AddLayer(ctx, figcodec.LayerSpec{
			Parent: parent, Kind: kind, Name: name, Bounds: figcodec.Bounds{Width: 180, Height: 40},
			Text: "Mixed Case 😀", FontFamily: "Inter", FontStyle: "Regular", FontSize: 18,
		})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	component := add(page, "FRAME", "组件")
	label := add(component, "TEXT", "标签")
	instance := add(page, "FRAME", "实例")
	style := add(page, "TEXT", "共享排版")
	pixel := add(page, "TEXT", "像素行高")
	auto := add(page, "TEXT", "自动行高")
	guid := func(id figcodec.ID) map[string]any {
		return map[string]any{"sessionID": id.Session, "localID": id.Local}
	}
	resource := func(id figcodec.ID) map[string]any { return map[string]any{"guid": guid(id)} }
	entries := func(rows ...any) map[string]any { return map[string]any{"entries": rows} }
	prop := figcodec.ID{Local: 80}
	set, light, dark := figcodec.ID{Local: 90}, figcodec.ID{Local: 91}, figcodec.ID{Local: 92}
	token, base, missing := figcodec.ID{Local: 93}, figcodec.ID{Local: 94}, figcodec.ID{Local: 95}
	variableData := func(kind string, value map[string]any) map[string]any {
		return map[string]any{"dataType": kind, "value": value}
	}
	modeValue := func(mode figcodec.ID, data map[string]any) map[string]any {
		return map[string]any{"modeID": guid(mode), "variableData": data}
	}
	color := func(r, g, b, a float32) map[string]any {
		return map[string]any{"r": r, "g": g, "b": b, "a": a}
	}
	colorValue := func(r, g, b float32) map[string]any {
		return variableData("COLOR", map[string]any{"colorValue": color(r, g, b, 1)})
	}
	alias := variableData("ALIAS", map[string]any{"alias": resource(token)})
	mode := entries(map[string]any{"variableSetID": resource(set), "variableModeID": guid(dark)})
	setRef := func(id figcodec.ID, name, kind string, parent figcodec.ID) map[string]any {
		return map[string]any{"guid": guid(id), "type": kind, "phase": "CREATED", "name": name,
			"internalOnly": true, "parentIndex": map[string]any{"guid": guid(parent), "position": "z"}}
	}
	collection := setRef(set, "主题", "VARIABLE_SET", page)
	collection["variableSetModes"] = []any{
		map[string]any{"id": guid(light), "name": "Light"},
		map[string]any{"id": guid(dark), "name": "Dark"},
	}
	baseRecord := setRef(base, "Base", "VARIABLE", set)
	baseRecord["variableResolvedType"], baseRecord["variableSetID"] = "COLOR", resource(set)
	baseRecord["variableDataValues"] = entries(modeValue(light, colorValue(1, 0, 0)), modeValue(dark, colorValue(0, 0, 1)))
	tokenRecord := setRef(token, "Ink", "VARIABLE", set)
	tokenRecord["variableResolvedType"], tokenRecord["variableSetID"] = "COLOR", resource(set)
	link := variableData("ALIAS", map[string]any{"alias": resource(base)})
	tokenRecord["variableDataValues"] = entries(modeValue(light, link), modeValue(dark, link))

	s := &nativeSession{ctx: ctx, doc: doc, page: page}
	source := writeMutationFIG(t, s)
	s.doc = openMutationFIG(t, queryMetadataFixture(t, source, map[figcodec.ID]map[string]any{
		component: {
			"type": "SYMBOL", "variableModeBySetMap": mode,
			"componentPropDefs": []any{map[string]any{
				"id": guid(prop), "name": "Title", "type": "TEXT", "description": "Display name",
				"initialValue": map[string]any{"textValue": map[string]any{"characters": "Default"}},
			}},
		},
		label: {
			"styleIdForText": resource(style),
			"parameterConsumptionMap": entries(map[string]any{
				"variableField": "TEXT_DATA", "variableData": variableData("PROP_REF", map[string]any{"propRefValue": map[string]any{"defId": guid(prop)}}),
			}),
			"pluginData": []any{map[string]any{"pluginID": "open-pencil", "key": "boundVariables",
				"value": fmt.Sprintf(`{"unavailable":%q,"text":%q,"fills/1/color":%q}`, missing, missing, missing)}},
			"fillPaints": []any{map[string]any{"type": "SOLID", "color": color(1, 0, 0, 1), "colorVar": alias}},
			"effects": []any{
				map[string]any{"type": "DROP_SHADOW", "radius": float32(4), "offset": map[string]any{"x": float32(1), "y": float32(2)}, "color": color(1, 0, 0, 1), "colorVar": alias},
				map[string]any{"type": "INNER_SHADOW", "radius": float32(8), "color": color(0, 1, 0, 1), "visible": false, "colorVar": alias},
			},
		},
		instance: {
			"type": "INSTANCE", "symbolData": map[string]any{"symbolID": guid(component)},
			"componentPropAssignments": []any{map[string]any{
				"defID": guid(prop), "value": map[string]any{"textValue": map[string]any{"characters": "Assigned"}},
			}},
		},
		pixel: {
			"lineHeight": map[string]any{"units": "PIXELS", "value": float32(25)},
			"derivedTextData": map[string]any{"baselines": []any{map[string]any{
				"lineHeight": float32(21), "firstCharacter": uint32(0), "endCharacter": uint32(13),
				"position": map[string]any{"x": float32(0), "y": float32(15)},
			}}},
		},
		auto: {"lineHeight": map[string]any{"units": "PERCENT", "value": float32(100)}},
		style: {
			"styleType": "TEXT", "textCase": "UPPER",
			"letterSpacing": map[string]any{"units": "PERCENT", "value": float32(-2.5)},
			"lineHeight":    map[string]any{"units": "RAW", "value": float32(1.25)},
		},
	}, collection, baseRecord, tokenRecord))
	s.selection = []figcodec.ID{component, instance}
	check := func() {
		t.Helper()
		if err := figprepare.CheckCompatibilityFor(ctx, s.doc, instance); err != nil {
			t.Fatalf("无法打开实例及其含插件绑定的组件: %v", err)
		}
		node := runMutation(t, s, "get_node", fmt.Sprintf(`{"id":%q,"depth":0}`, label))
		for key, want := range map[string]any{
			"characters": "Mixed Case 😀", "textCase": "UPPER",
			"letterSpacing":               map[string]any{"value": -2.5, "unit": "PERCENT"},
			"lineHeight":                  map[string]any{"value": float64(125), "unit": "PERCENT"},
			"componentPropertyReferences": []any{map[string]any{"propertyId": prop.String(), "field": "TEXT"}},
			"boundVariables": map[string]any{
				"fills/0/color": map[string]any{"variableId": token.String(), "variableName": "Ink", "modeId": dark.String(), "modeName": "Dark",
					"resolvedValue": map[string]any{"r": float64(0), "g": float64(0), "b": float64(1), "a": float64(1)}},
				"unavailable": map[string]any{"variableId": missing.String(), "variableName": missing.String()},
			},
		} {
			if !reflect.DeepEqual(node[key], want) {
				t.Errorf("%s = %#v，期望 %#v", key, node[key], want)
			}
		}
		pixelText := runMutation(t, s, "get_node", fmt.Sprintf(`{"id":%q,"depth":0}`, pixel))
		if v := pixelText["lineHeight"]; !reflect.DeepEqual(v, map[string]any{"value": float64(21), "unit": "PIXELS"}) {
			t.Errorf("像素行高错误: %v", v)
		}
		autoText := runMutation(t, s, "get_node", fmt.Sprintf(`{"id":%q,"depth":0}`, auto))
		for _, field := range []string{"lineHeight", "letterSpacing", "textCase"} {
			if _, ok := autoText[field]; ok {
				t.Errorf("默认值应省略: %s = %v", field, autoText[field])
			}
		}
		effects, _ := node["effects"].([]any)
		if len(effects) != 2 {
			t.Fatalf("效果数量错误: %v", effects)
		}
		drop, hidden := effects[0].(map[string]any), effects[1].(map[string]any)
		if drop["type"] != "DROP_SHADOW" || drop["visible"] != true || drop["radius"] != float64(4) ||
			drop["color"].(map[string]any)["b"] != float64(1) || drop["offset"].(map[string]any)["y"] != float64(2) ||
			hidden["type"] != "INNER_SHADOW" || hidden["visible"] != false || hidden["color"].(map[string]any)["g"] != float64(1) {
			t.Fatalf("效果或颜色解析错误: %v", effects)
		}
		reply := runMutation(t, s, "get_selection", `{"depth":0}`)
		selection := reply["selection"].([]any)
		defs := []any{map[string]any{"id": prop.String(), "name": "Title", "type": "TEXT", "defaultValue": "Default", "description": "Display name"}}
		if v := selection[0].(map[string]any)["componentPropertyDefinitions"]; !reflect.DeepEqual(v, defs) {
			t.Errorf("组件属性定义错误: %v", v)
		}
		want := map[string]any{prop.String(): "Assigned"}
		if v := selection[1].(map[string]any)["componentPropertyAssignments"]; !reflect.DeepEqual(v, want) {
			t.Errorf("所选实例的属性赋值错误: %v", v)
		}
		for _, depth := range []int{0, 1} {
			info := runMutation(t, s, "get_node", fmt.Sprintf(`{"id":%q,"depth":%d}`, instance, depth))
			if info["type"] != "INSTANCE" || !reflect.DeepEqual(info["componentPropertyAssignments"], want) {
				t.Errorf("深度 %d 的实例类型或属性赋值有误: %#v", depth, info)
			}
			if depth == 1 {
				child := info["children"].([]any)[0].(map[string]any)
				refs := []any{map[string]any{"propertyId": prop.String(), "field": "TEXT"}}
				if child["characters"] != "Assigned" || !reflect.DeepEqual(child["componentPropertyReferences"], refs) {
					t.Errorf("放置文字或绑定引用有误: %#v", child)
				}
			}
		}
	}
	before := writeMutationFIG(t, s)
	check()
	after := writeMutationFIG(t, s)
	if !bytes.Equal(before, after) || s.revision != 0 {
		t.Fatal("只读查询改变了文件或修订号")
	}
	s.doc, s.layout = openMutationFIG(t, after), nil
	check()
}

func queryMetadataFixture(t *testing.T, source []byte, overrides map[figcodec.ID]map[string]any, additional ...map[string]any) []byte {
	t.Helper()
	ctx := t.Context()
	archive, err := figcodec.OpenArchive(bytes.NewReader(source), int64(len(source)))
	if err != nil {
		t.Fatal(err)
	}
	raw, err := archive.ReadCanvas(ctx)
	if err != nil {
		t.Fatal(err)
	}
	schema, err := kiwi.DecodeSchema(ctx, raw.Schema)
	if err != nil {
		t.Fatal(err)
	}
	msg, err := schema.Message("Message")
	if err != nil {
		t.Fatal(err)
	}
	layerList := msg.Field("nodeChanges")
	var records [][]byte
	err = msg.Visit(ctx, raw.Data, func(field *kiwi.Field, value []byte) error {
		if field != layerList {
			return nil
		}
		return field.VisitRecords(ctx, value, func(def *kiwi.Definition, row []byte) error {
			var id figcodec.ID
			if err := def.Visit(ctx, row, func(f *kiwi.Field, data []byte) error {
				if f.Name == "guid" {
					value, err := f.DecodeValue(ctx, data, 1024)
					id, _ = figcodec.ComponentPropertyID(value)
					return err
				}
				return nil
			}); err != nil {
				return err
			}
			fields := overrides[id]
			patch := make(map[string][]byte, len(fields))
			for name, value := range fields {
				encoded, err := def.Field(name).EncodeValue(ctx, value)
				if err != nil {
					return err
				}
				patch[name] = encoded
			}
			patched, err := def.Rewrite(ctx, row, patch)
			records = append(records, patched)
			return err
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, fields := range additional {
		row, err := layerList.RecordArrayElement().Build(ctx, fields)
		if err != nil {
			t.Fatal(err)
		}
		records = append(records, row)
	}
	layers, err := layerList.EncodeRecords(records)
	if err != nil {
		t.Fatal(err)
	}
	raw.Data, err = msg.Rewrite(ctx, raw.Data, map[string][]byte{"nodeChanges": layers})
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := archive.WriteCanvas(ctx, &buf, raw); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}
