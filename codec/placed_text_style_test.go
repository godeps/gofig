package codec

import (
	"strings"
	"testing"
)

func TestPlacedTextStyleChecksEffectiveModeAndLiveFields(t *testing.T) {
	collection, base, other := ID{Local: 11}, ID{Local: 12}, ID{Local: 13}
	definition, size, height := ID{Local: 14}, ID{Local: 15}, ID{Local: 16}
	index, err := IndexVariables([]VariableResource{
		{ID: collection, Kind: "VARIABLE_SET", Modes: []VariableMode{{ID: base}, {ID: other}}},
		{ID: size, Kind: "VARIABLE", Parent: collection, ValueType: "FLOAT", Values: map[ID]VariableValue{
			base: {Type: "FLOAT", Value: float32(14)}, other: {Type: "FLOAT", Value: float32(16)},
		}},
		{ID: height, Kind: "VARIABLE", Parent: collection, ValueType: "FLOAT", Values: map[ID]VariableValue{
			base: {Type: "FLOAT", Value: float32(21)},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	variables := NewVariableResolver(nil, index)
	alias := func(id ID) map[string]any {
		return map[string]any{"dataType": "ALIAS", "value": map[string]any{"alias": map[string]any{"guid": encodeID(id)}}}
	}
	entries := map[string]map[string]any{"FONT_SIZE": alias(size), "TEXT_TRACKING": {"dataType": "FLOAT"}}
	variables.entries = map[ID]map[string]map[string]any{definition: entries}
	r := &StyleResolver{variables: variables}
	style := SharedStyle{Kind: "TEXT", Node: Node{ID: definition, Kind: "TEXT", FontSize: 14, hasVariableBindings: true},
		Fields: map[string]any{"styleType": "TEXT", "fontSize": float32(14)}}
	node := Node{Kind: "TEXT", FontFamily: "Roboto", FontStyle: "Medium", FontSize: 14}
	ctx := t.Context()
	if err := r.CheckPlacedTextStyle(ctx, node, style, nil, &variables.defaults); err != nil {
		t.Fatalf("绑定与保存字号完全相同: %v", err)
	}
	alternate := variables.defaults.withModes(map[ID]ID{collection: other})
	if err := r.CheckPlacedTextStyle(ctx, node, style, nil, alternate); err == nil || !strings.Contains(err.Error(), "更改了已保存字形") {
		t.Fatalf("活动模式改变了字号却沿用旧字形: %v", err)
	}
	if err := r.CheckPlacedTextStyle(ctx, node, style, map[string]any{"fontSize": float32(14)}, alternate); err != nil {
		t.Fatalf("显式字号应覆盖共享样式的字号绑定: %v", err)
	}
	entries["TEXT_TRACKING"] = alias(size)
	if err := r.CheckPlacedTextStyle(ctx, node, style, nil, &variables.defaults); err == nil || !strings.Contains(err.Error(), "TEXT_TRACKING") {
		t.Fatalf("未支持的活动字体字段丢失诊断: %v", err)
	}
	delete(entries, "TEXT_TRACKING")
	entries["LINE_HEIGHT"] = alias(height)
	style.Node.LineHeight = TextLength{Unit: "PERCENT", Value: 150}
	style.Fields["lineHeight"] = map[string]any{"units": "PERCENT", "value": float32(150)}
	explicitSize := map[string]any{"fontSize": float32(20)}
	if err := r.CheckPlacedTextStyle(ctx, node, style, explicitSize, &variables.defaults); err == nil ||
		!strings.Contains(err.Error(), "更改了已保存字形") {
		t.Fatalf("显式字号改变百分比行高后错误接受旧字形: %v", err)
	}
}
