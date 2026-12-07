package codec

import (
	"maps"
	"math"
	"strings"
	"testing"
)

func TestEffectiveEffectStyleTakesPrecedence(t *testing.T) {
	ctx := t.Context()
	doc, err := NewDocument(ctx, "共享效果")
	if err != nil {
		t.Fatal(err)
	}
	add := func() ID {
		id, err := doc.AddLayer(ctx, LayerSpec{Parent: doc.Pages()[0], Kind: "RECTANGLE", Bounds: Bounds{Width: 40, Height: 30}})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	layer, style := add(), add()
	if err := doc.patchFields(ctx, doc.nodes[style], map[string]any{"styleType": "EFFECT", "effects": []any{
		map[string]any{"type": "DROP_SHADOW", "radius": float32(3), "showShadowBehindNode": false},
		map[string]any{"type": "BACKGROUND_BLUR", "visible": false},
	}}); err != nil {
		t.Fatal(err)
	}
	if err := doc.patchFields(ctx, doc.nodes[layer], map[string]any{"styleIdForEffect": map[string]any{"guid": encodeID(style)},
		"effects": []any{map[string]any{"type": "BACKGROUND_BLUR"}}}); err != nil {
		t.Fatal(err)
	}
	effects, err := NewStyleResolver(doc).Effects(ctx, layer)
	if err != nil || len(effects) != 1 || effects[0].Kind != "DROP_SHADOW" || effects[0].Radius != 3 || effects[0].ShowBehind {
		t.Fatalf("没有使用有效的共享样式: %+v, %v", effects, err)
	}
	if err := doc.patchFields(ctx, doc.nodes[layer], map[string]any{"styleIdForEffect": nil}); err != nil {
		t.Fatal(err)
	}
	if _, err := NewStyleResolver(doc).Effects(ctx, layer); err == nil || !strings.Contains(err.Error(), "BACKGROUND_BLUR") {
		t.Fatalf("没有拒绝缺少半径的背景模糊: %v", err)
	}
	if effects, err := NativeEffects([]any{map[string]any{"type": "FOREGROUND_BLUR", "blurOpType": "PROGRESSIVE", "radius": float32(6), "startRadius": float32(1)}}); err != nil || len(effects) != 1 || effects[0].Radius != 6 {
		t.Fatalf("发布版渐进模糊按 radius 着色: %v, %v", effects, err)
	}
}

func TestNativeBackdropBlurParameters(t *testing.T) {
	raw := map[string]any{
		"type": "BACKGROUND_BLUR", "visible": true, "blendMode": "NORMAL", "radius": float32(4), "spread": float32(0),
		"offset": map[string]any{"x": float32(0), "y": float32(4)}, "showShadowBehindNode": false,
		"color": map[string]any{"r": float32(0), "g": float32(0), "b": float32(0), "a": float32(.25)},
	}
	effects, err := NativeEffects([]any{raw})
	if err != nil || len(effects) != 1 || effects[0].Kind != "BACKGROUND_BLUR" || effects[0].Radius != 4 {
		t.Fatalf("普通背景模糊: %v, %v", effects, err)
	}
	for _, test := range []struct {
		key   string
		value any
	}{
		{"radius", nil}, {"radius", "4"}, {"radius", float32(math.NaN())}, {"radius", float32(-1)}, {"radius", float32(4097)},
		{"radiusVar", map[string]any{}}, {"colorVar", map[string]any{}}, {"startRadius", float32(2)},
		{"blurOpType", "UNKNOWN"}, {"blendMode", "MULTIPLY"}, {"spread", float32(2)}, {"clipToShape", false},
		{"visible", "true"}, {"showShadowBehindNode", 0}, {"offset", map[string]any{"x": float32(0), "y": "4"}},
		{"color", map[string]any{"r": float32(0), "g": float32(0), "b": float32(0)}},
	} {
		row := maps.Clone(raw)
		row[test.key] = test.value
		if _, err := NativeEffects([]any{row}); err == nil || !strings.Contains(err.Error(), "BACKGROUND_BLUR") {
			t.Errorf("未拒绝背景模糊字段 %s=%v: %v", test.key, test.value, err)
		}
	}
	raw["visible"], raw["blurOpType"] = false, "PROGRESSIVE"
	if hidden, err := NativeEffects([]any{raw}); err != nil || len(hidden) != 0 {
		t.Fatalf("隐藏的效果改变了准入: %v, %v", hidden, err)
	}
}

func TestEffectColorVariableScopeAndFallback(t *testing.T) {
	ctx := t.Context()
	doc, err := NewDocument(ctx, "效果变量")
	if err != nil {
		t.Fatal(err)
	}
	set, alias, leaf := ID{Session: 3, Local: 1}, ID{Session: 3, Local: 2}, ID{Session: 3, Local: 3}
	light, dark := ID{Session: 3, Local: 4}, ID{Session: 3, Local: 5}
	index, err := IndexVariables([]VariableResource{
		{ID: set, Kind: "VARIABLE_SET", Modes: []VariableMode{{ID: light}, {ID: dark}}},
		{ID: alias, Kind: "VARIABLE", Key: "example", Version: "v1", Parent: set, ValueType: "COLOR",
			Values: map[ID]VariableValue{light: {Type: "ALIAS", Alias: &ResourceRef{GUID: &leaf}}}},
		{ID: leaf, Kind: "VARIABLE", Parent: set, ValueType: "COLOR",
			Values: map[ID]VariableValue{light: {Type: "COLOR", Value: Color{R: 1, A: .5}}, dark: {Type: "COLOR", Value: Color{G: 1, A: .25}}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	style := occurrenceTestLayer(t, doc, doc.Pages()[0], "RECTANGLE", 10, 10, 0, 0, nil)
	layer := occurrenceTestLayer(t, doc, doc.Pages()[0], "RECTANGLE", 10, 10, 20, 0, nil)
	declaration := map[string]any{"dataType": "ALIAS", "resolvedDataType": "COLOR", "value": map[string]any{
		"alias": map[string]any{"assetRef": map[string]any{"key": "example", "version": "v1"}},
	}}
	cache := map[string]any{"r": float32(0), "g": float32(0), "b": float32(1), "a": float32(.125)}
	raw := map[string]any{"type": "DROP_SHADOW", "color": cache, "colorVar": declaration}
	if err := doc.patchFields(ctx, doc.nodes[style], map[string]any{"styleType": "EFFECT", "effects": []any{raw}}); err != nil {
		t.Fatal(err)
	}
	styleRef := map[string]any{"guid": encodeID(style)}
	if err := doc.patchFields(ctx, doc.nodes[layer], map[string]any{"styleIdForEffect": styleRef}); err != nil {
		t.Fatal(err)
	}
	resolver := NewStyleResolver(doc)
	vars, err := resolver.Variables(ctx, index)
	if err != nil {
		t.Fatal(err)
	}
	scope, err := vars.Scope(ctx, layer)
	if err != nil {
		t.Fatal(err)
	}
	assertColor := func(effects []Effect, err error, color Color) {
		t.Helper()
		if err != nil || len(effects) != 1 || effects[0].Color != color {
			t.Fatalf("效果解析错误: %+v / %v，预期 %+v", effects, err, color)
		}
	}
	effects, err := resolver.Effects(ctx, layer)
	assertColor(effects, err, Color{R: 1, A: .5})
	scope = scope.WithModes([]VariableModeSelection{{Set: ResourceRef{GUID: &set}, Mode: dark}})
	occurrence := InstanceOccurrence{Layer: Node{ID: layer}, effectSource: layer, effectFactor: 1}
	effects, err = resolver.OccurrenceEffects(ctx, occurrence, scope)
	assertColor(effects, err, Color{G: 1, A: .25})
	occurrence.applyEffectEdit(InstanceEdit{Effects: []any{
		map[string]any{"type": "INNER_SHADOW", "color": cache},
	}}, 1)
	effects, err = resolver.OccurrenceEffects(ctx, occurrence, scope)
	assertColor(effects, err, Color{B: 1, A: .125})
	occurrence.applyEffectEdit(InstanceEdit{EffectStyle: styleRef}, 1)
	effects, err = resolver.OccurrenceEffects(ctx, occurrence, scope)
	assertColor(effects, err, Color{G: 1, A: .25})

	// 缺少图库资源时可以使用完整缓存色。局部解析失败不可静默回退。
	declaration["value"] = map[string]any{"alias": map[string]any{"assetRef": map[string]any{"key": "unavailable"}}}
	effects, err = resolver.ResolveEffects(ctx, layer, []any{raw}, scope)
	assertColor(effects, err, Color{B: 1, A: .125})
	delete(cache, "a")
	if _, err := resolver.ResolveEffects(ctx, layer, []any{raw}, scope); err == nil {
		t.Fatal("缺少缓存透明度的外部变量被误接受")
	}
}

func TestArchivedEffectsKeepUnknownTypesAndInvalidNoiseOutsideNativeAdmission(t *testing.T) {
	for _, row := range []map[string]any{
		{"type": "UNRECOGNIZED"},
		{"type": "NOISE", "density": float32(math.NaN())},
		{"type": "FOREGROUND_BLUR", "blurOpType": "PROGRESSIVE", "startOffset": map[string]any{"x": float32(1), "y": float32(math.Inf(1))}},
	} {
		if _, err := NativeEffects([]any{row}); err == nil {
			t.Errorf("accepted invalid effect: %v", row)
		}
	}
}
