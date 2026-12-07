//go:build gofig_native && cgo

package codec

import (
	"reflect"
	"testing"
)

func TestVariableReflowUsesSourceSizingAndKeepsOtherBindings(t *testing.T) {
	ctx := t.Context()
	doc, err := OpenDocument(ctx, openFixture(t, "gold-preview"))
	if err != nil {
		t.Fatal(err)
	}
	add := func(parent ID, kind string, w, h float32) ID {
		t.Helper()
		id, err := doc.AddLayer(ctx, LayerSpec{Parent: parent, Kind: kind, Bounds: Bounds{Width: w, Height: h}})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	root := add(doc.Pages()[0], "FRAME", 90, 30)
	target := add(root, "RECTANGLE", 11, 5)
	sibling := add(root, "RECTANGLE", 48, 20)
	if err := doc.SetStackLayout(ctx, root, StackLayout{Direction: "HORIZONTAL", PrimarySize: "FIXED", CounterSize: "FIXED"}); err != nil {
		t.Fatal(err)
	}
	entries := func(bindings ...map[string]any) map[string]any {
		raw := make([]any, len(bindings))
		for i, binding := range bindings {
			raw[i] = binding
		}
		return map[string]any{"entries": raw}
	}
	alias := func(field string, id ID) map[string]any {
		return map[string]any{"variableField": field, "variableData": map[string]any{
			"dataType": "ALIAS", "resolvedDataType": "FLOAT", "value": map[string]any{"alias": map[string]any{"guid": encodeID(id)}},
		}}
	}
	gap := alias("STACK_SPACING", ID{Session: 1, Local: 2106})
	width := alias("WIDTH", ID{Session: 1, Local: 781})
	height := alias("HEIGHT", ID{Session: 1, Local: 2106})
	visible := map[string]any{"variableField": "VISIBLE", "variableData": map[string]any{
		"dataType": "EXPRESSION", "resolvedDataType": "BOOLEAN", "value": map[string]any{
			"expressionValue": map[string]any{"expressionFunction": "IS_TRUTHY", "expressionArguments": []any{
				alias("VISIBLE", ID{Session: 1, Local: 1538})["variableData"],
			}},
		},
	}}
	if err := doc.patchFields(ctx, doc.nodes[root], map[string]any{"variableConsumptionMap": entries(gap)}); err != nil {
		t.Fatal(err)
	}
	if err := doc.patchFields(ctx, doc.nodes[target], map[string]any{
		"variableConsumptionMap": entries(width, height, visible), "parameterConsumptionMap": entries(width, height),
	}); err != nil {
		t.Fatal(err)
	}
	if err := doc.SetSizeLimits(ctx, target, SizeLimits{MaxWidth: new(float32(10))}); err != nil {
		t.Fatal(err)
	}
	if err := doc.Reflow(ctx, root); err != nil {
		t.Fatal(err)
	}
	layer, _ := doc.Node(target)
	peer, _ := doc.Node(sibling)
	if layer.Width != 10 || layer.Height != 6 || peer.Transform[2] != 16 {
		t.Fatalf("源 Yoga 未应用变量、间距和最大尺寸: %g × %g / %g", layer.Width, layer.Height, peer.Transform[2])
	}
	before, err := doc.PropertyBindings(ctx, layer)
	if err != nil || len(before) != 3 {
		t.Fatalf("派生写回丢失绑定: %v / %v", before, err)
	}
	resources, err := doc.VariableResources(ctx)
	if err != nil {
		t.Fatal(err)
	}
	index, err := IndexVariables(resources)
	if err != nil {
		t.Fatal(err)
	}
	set := ID{Session: 1, Local: 8}
	if err := doc.SetVariableMode(ctx, root, set, ID{Session: 291946}, index); err != nil {
		t.Fatal(err)
	}
	if err := doc.Reflow(ctx, root); err != nil {
		t.Fatal(err)
	}
	peer, _ = doc.Node(sibling)
	if peer.Transform[2] != 0 {
		t.Fatalf("Retro 模式的假值未将图层从 Yoga 流中移除: %g", peer.Transform[2])
	}
	if err := doc.SetVariableMode(ctx, root, set, ID{Session: 38463, Local: 3}, index); err != nil {
		t.Fatal(err)
	}
	if err := doc.Resize(ctx, target, GeometryChange{Width: new(float32(8))}, true, nil); err != nil {
		t.Fatal(err)
	}
	doc = reopenOccurrenceTest(t, doc)
	layer, _ = doc.Node(target)
	peer, _ = doc.Node(sibling)
	remaining, err := doc.PropertyBindings(ctx, layer)
	delete(before, "WIDTH")
	if err != nil || layer.Width != 8 || layer.Height != 6 || peer.Transform[2] != 14 || !reflect.DeepEqual(before, remaining) {
		t.Fatalf("显式单轴修改未保持另一轴绑定和 Yoga 位置: %g × %g / %g / %v / %v",
			layer.Width, layer.Height, peer.Transform[2], remaining, err)
	}
}
