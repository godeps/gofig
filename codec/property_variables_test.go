package codec

import (
	"bytes"
	"math"
	"reflect"
	"strings"
	"testing"
)

func TestPropertyVariableTypesAndModeFallback(t *testing.T) {
	tokens, primitives := ID{Local: 1}, ID{Local: 2}
	light, dark, defaultValue, alternate := ID{Local: 3}, ID{Local: 4}, ID{Local: 5}, ID{Local: 6}
	opacity, number, flag, label := ID{Local: 7}, ID{Local: 8}, ID{Local: 9}, ID{Local: 10}
	index, err := IndexVariables([]VariableResource{
		{ID: tokens, Kind: "VARIABLE_SET", Modes: []VariableMode{{ID: light}, {ID: dark}}},
		{ID: primitives, Kind: "VARIABLE_SET", Modes: []VariableMode{{ID: defaultValue}, {ID: alternate}}},
		{ID: opacity, Kind: "VARIABLE", Parent: tokens, ValueType: "FLOAT", Values: map[ID]VariableValue{light: {Type: "ALIAS", Alias: &ResourceRef{GUID: &number}}}},
		{ID: number, Kind: "VARIABLE", Parent: primitives, ValueType: "FLOAT", valueOrder: []ID{alternate},
			Values: map[ID]VariableValue{alternate: {Type: "FLOAT", Value: float32(12.5)}}},
		{ID: flag, Kind: "VARIABLE", Parent: tokens, ValueType: "BOOLEAN", Values: map[ID]VariableValue{light: {Type: "BOOLEAN", Value: true}}},
		{ID: label, Kind: "VARIABLE", Parent: tokens, ValueType: "STRING", Values: map[ID]VariableValue{light: {Type: "STRING", Value: " Off "}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	alias := func(id ID) map[string]any {
		return map[string]any{"dataType": "ALIAS", "value": map[string]any{"alias": map[string]any{"guid": encodeID(id)}}}
	}
	expression := func(result, function string, args ...any) map[string]any {
		return map[string]any{"dataType": "EXPRESSION", "resolvedDataType": result,
			"value": map[string]any{"expressionValue": map[string]any{"expressionFunction": function, "expressionArguments": args}}}
	}
	sc := NewVariableResolver(nil, index).defaults.withModes(map[ID]ID{tokens: dark})
	var data = map[string]map[string]any{
		"OPACITY": expression("FLOAT", "MULTIPLY", alias(opacity), map[string]any{
			"dataType": "FLOAT", "value": map[string]any{"floatValue": float32(2)},
		}),
		"TEXT_DATA":   expression("STRING", "STRINGIFY", alias(flag)),
		"VISIBLE":     expression("BOOLEAN", "IS_TRUTHY", alias(label)),
		"FONT_SIZE":   alias(number),
		"LINE_HEIGHT": alias(number),
	}
	node, err := sc.ApplyPropertyVariables(Node{Kind: "TEXT", Visible: true}, data, nil)
	if err != nil || node.Opacity != .25 || node.Visible || node.Text != "true" || node.FontSize != 12.5 ||
		node.LineHeight != (TextLength{Unit: "PIXELS", Value: 12.5}) {
		t.Fatalf("模式回退或属性单位错误: %+v / %v", node, err)
	}
	data["TEXT_DATA"] = expression("STRING", "STRINGIFY", alias(number))
	node, err = sc.ApplyPropertyVariables(node, data, nil)
	if err != nil || node.Text != "12.50" || variableNumberText(.125) != "0.12" {
		t.Fatalf("数值转文字不符: %q / %v", node.Text, err)
	}
	delete(data, "TEXT_DATA")
	data["WIDTH"] = alias(flag)
	if _, err := sc.ApplyPropertyVariables(node, data, nil); err == nil || !strings.Contains(err.Error(), "WIDTH") {
		t.Fatalf("宽度误收布尔变量: %v", err)
	}
	delete(data, "WIDTH")
	data["PATH_TRIM_START"] = alias(number)
	if _, err := sc.ApplyPropertyVariables(node, data, nil); err == nil || !strings.Contains(err.Error(), "PATH_TRIM_START") {
		t.Fatalf("未实现的路径绑定失去门禁: %v", err)
	}
	index.resources[number] = VariableResource{ID: number, Kind: "VARIABLE", Parent: primitives, ValueType: "FLOAT",
		Values: map[ID]VariableValue{defaultValue: {Type: "ALIAS", Alias: &ResourceRef{GUID: &opacity}}}}
	invalid := NewVariableResolver(nil, index).defaults
	resource, _ := index.Resource(opacity)
	if _, err := invalid.Value(resource); err == nil || !strings.Contains(err.Error(), "循环") {
		t.Fatalf("循环别名未拒绝: %v", err)
	}
	resource, _ = index.Resource(number)
	resource.Values = nil
	if _, err := invalid.Value(resource); err == nil || !strings.Contains(err.Error(), "没有可用") {
		t.Fatalf("缺少必需值未拒绝: %v", err)
	}
}

func TestGoldSourcePropertyLiteralEditKeepsOtherRawBindings(t *testing.T) {
	ctx := t.Context()
	doc, err := OpenDocument(ctx, openFixture(t, "gold-preview"))
	if err != nil {
		t.Fatal(err)
	}
	target := ID{Session: 1, Local: 77}
	node, _ := doc.Node(target)
	entries, err := doc.PropertyBindings(ctx, node)
	if err != nil || len(entries) != 5 {
		t.Fatalf("真实图层 1:77 属性不符: %v / %v", entries, err)
	}
	resources, err := doc.VariableResources(ctx)
	if err != nil {
		t.Fatal(err)
	}
	index, err := IndexVariables(resources)
	if err != nil {
		t.Fatal(err)
	}
	scope, err := NewVariableResolver(doc, index).Scope(ctx, target)
	if err != nil {
		t.Fatal(err)
	}
	binding, err := ParsePropertyBinding("WIDTH", entries["WIDTH"])
	if err != nil {
		t.Fatal(err)
	}
	width, resource, err := scope.PropertyValue("WIDTH", binding)
	if err != nil || width != float32(24) || resource != (ID{Session: 1, Local: 73}) || binding.Reference.GUID != nil {
		t.Fatalf("原生图库别名不符: %v / %s / %v", width, resource, err)
	}
	var patchedWidth float32 = 29
	if err := doc.SetGeometry(ctx, target, GeometryChange{Width: &patchedWidth}); err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	if err := doc.Write(ctx, &output); err != nil {
		t.Fatal(err)
	}
	archive, err := OpenArchive(bytes.NewReader(output.Bytes()), int64(output.Len()))
	if err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenDocument(ctx, archive)
	if err != nil {
		t.Fatal(err)
	}
	node, _ = reopened.Node(target)
	after, err := reopened.PropertyBindings(ctx, node)
	delete(entries, "WIDTH")
	if err != nil || node.Width != patchedWidth || !reflect.DeepEqual(entries, after) {
		t.Fatalf("重开的字面量宽度或其余绑定不符: %v / %v / %v", node.Width, after, err)
	}
	afterResources, err := reopened.VariableResources(ctx)
	if err != nil || !reflect.DeepEqual(resources, afterResources) {
		t.Fatalf("修改绑定图层写入了共享变量: %v", err)
	}
}

func TestRecordedFamilyRetainsAuthoredTokenSpellingOnly(t *testing.T) {
	set, first, second, family := ID{Local: 1}, ID{Local: 2}, ID{Local: 3}, ID{Local: 4}
	index, err := IndexVariables([]VariableResource{
		{ID: set, Kind: "VARIABLE_SET", Modes: []VariableMode{{ID: first}, {ID: second}}},
		{ID: family, Kind: "VARIABLE", Parent: set, ValueType: "STRING", Values: map[ID]VariableValue{
			first: {Type: "STRING", Value: "DM_Sans"}, second: {Type: "STRING", Value: "Another_Face"},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	defaults := &NewVariableResolver(nil, index).defaults
	other := defaults.withModes(map[ID]ID{set: second})
	binding := map[string]map[string]any{"FONT_FAMILY": {"dataType": "ALIAS", "value": map[string]any{"alias": map[string]any{"guid": encodeID(family)}}}}
	for _, tc := range []struct {
		scope          *VariableScope
		recorded, want string
	}{
		{defaults, "DM Sans", "DM Sans"}, {other, "DM Sans", "Another_Face"},
		{other, "Another Face", "Another_Face"}, {defaults, "Unrelated Face", "DM_Sans"},
	} {
		got, err := tc.scope.ApplyPropertyVariables(Node{Kind: "TEXT", FontFamily: tc.recorded}, binding, nil)
		if err != nil || got.FontFamily != tc.want {
			t.Fatalf("%q -> %q, want %q: %v", tc.recorded, got.FontFamily, tc.want, err)
		}
	}
}

func TestMinWidthBindingUsesPlacedUnitsAndKeepsAuthoredLimitOnClear(t *testing.T) {
	set, normal, zero, variable := ID{Local: 1}, ID{Local: 2}, ID{Local: 3}, ID{Local: 4}
	index, err := IndexVariables([]VariableResource{
		{ID: set, Kind: "VARIABLE_SET", Modes: []VariableMode{{ID: normal}, {ID: zero}}},
		{ID: variable, Kind: "VARIABLE", Parent: set, ValueType: "FLOAT", Values: map[ID]VariableValue{
			normal: {Type: "FLOAT", Value: float32(48)}, zero: {Type: "FLOAT", Value: float32(0)},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	source := Node{Width: 200, SizeLimits: SizeLimits{MinWidth: new(float32(60)), MinHeight: new(float32(24))}}
	resolver := NewVariableResolver(nil, index)
	alias := func(id ID, result string) map[string]any {
		return map[string]any{"dataType": "ALIAS", "resolvedDataType": result, "value": map[string]any{"alias": map[string]any{"guid": encodeID(id)}}}
	}
	for _, tc := range []struct {
		name    string
		scope   *VariableScope
		binding map[string]any
		want    *float32
		err     string
	}{
		{"放置单位", &resolver.defaults, alias(variable, "FLOAT"), new(float32(96)), ""},
		{"零值无下限", resolver.defaults.withModes(map[ID]ID{set: zero}), alias(variable, "FLOAT"), nil, ""},
		{"清除绑定保留字面限制", &resolver.defaults, nil, new(float32(60)), ""},
		{"不匹配的声明类型", &resolver.defaults, alias(variable, "BOOLEAN"), nil, "结果类型"},
		{"缺失引用", &resolver.defaults, alias(ID{Local: 99}, "FLOAT"), nil, "缺少变量引用"},
		{"未知参数引用", &resolver.defaults, map[string]any{"dataType": "PROP_REF"}, nil, "声明类型"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := tc.scope.ApplyScaledPropertyVariables(source, map[string]map[string]any{"MIN_WIDTH": tc.binding}, nil, 2)
			if tc.err != "" {
				if err == nil || !strings.Contains(err.Error(), tc.err) {
					t.Fatalf("错误详情不符: %v", err)
				}
				return
			}
			if err != nil || !sameDimension(got.SizeLimits.MinWidth, tc.want) || got.Width != 200 ||
				*got.SizeLimits.MinHeight != 24 || *source.SizeLimits.MinWidth != 60 {
				t.Fatalf("最小宽度求值或原始尺寸错误: %+v / %v", got.SizeLimits, err)
			}
		})
	}
}

func TestSizeLimitBindingsUseIndependentAxes(t *testing.T) {
	set, mode, zeroMode, variable := ID{Local: 1}, ID{Local: 2}, ID{Local: 3}, ID{Local: 4}
	index, err := IndexVariables([]VariableResource{
		{ID: set, Kind: "VARIABLE_SET", Modes: []VariableMode{{ID: mode}, {ID: zeroMode}}},
		{ID: variable, Kind: "VARIABLE", Parent: set, ValueType: "FLOAT", Values: map[ID]VariableValue{
			mode: {Type: "FLOAT", Value: float32(32)}, zeroMode: {Type: "FLOAT", Value: float32(0)},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	scope := &NewVariableResolver(nil, index).defaults
	alias := map[string]any{"dataType": "ALIAS", "value": map[string]any{"alias": map[string]any{"guid": encodeID(variable)}}}
	source := Node{Width: 180, Height: 100, SizeLimits: SizeLimits{
		MinWidth: new(float32(24)), MinHeight: new(float32(16)),
		MaxWidth: new(float32(240)), MaxHeight: new(float32(200)),
	}}
	for axis, field := range sizeLimitProperties {
		t.Run(field, func(t *testing.T) {
			bindings := map[string]map[string]any{field: alias}
			got, err := scope.ApplyScaledPropertyVariables(source, bindings, nil, 2)
			want := source.SizeLimits
			*want.axes()[axis] = new(float32(64))
			if err != nil || !want.Equal(got.SizeLimits) || got.Width != 180 || got.Height != 100 ||
				got.boundSizeLimits != 1<<axis || !(InstanceOccurrence{Layer: got}).UsesPlacementProperty(field) {
				t.Fatalf("有效尺寸限制或来源错误: %+v / %v", got.SizeLimits, err)
			}
			for _, invalid := range []float32{-1, 0, float32(math.Inf(1))} {
				if _, err := scope.ApplyScaledPropertyVariables(source, bindings, nil, invalid); err == nil {
					t.Fatalf("接受了无效缩放或结果: %v", invalid)
				}
			}
			got, err = scope.withModes(map[ID]ID{set: zeroMode}).ApplyScaledPropertyVariables(source, bindings, nil, 2)
			var zero *float32
			if axis >= 2 {
				zero = new(float32(0))
			}
			if err != nil || !sameDimension(*got.SizeLimits.axes()[axis], zero) {
				t.Fatalf("零值上下限语义错误: %+v / %v", got.SizeLimits, err)
			}
		})
	}
}

func TestDerivedSizeLimitsRequireBothAxes(t *testing.T) {
	limits := SizeLimits{MinHeight: new(float32(48)), MaxWidth: new(float32(240))}
	for _, tc := range []struct {
		field string
		value map[string]any
		valid bool
	}{
		{"minSize", encodeOptionalSize(0, 24), true},
		{"maxSize", encodeOptionalSize(120, -1), true},
		{"minSize", encodeOptionalSize(0, 25), false},
		{"minSize", encodeOptionalSize(24, 0), false},
		{"maxSize", encodeOptionalSize(120, 0), false},
		{"maxSize", map[string]any{"value": map[string]any{"x": float32(120)}}, false},
	} {
		edit := InstanceEdit{Presentation: map[string]any{tc.field: tc.value}}
		err := edit.CheckDerivedPresentation(Node{SizeLimits: limits}, InstanceEdit{}, 2, false, nil)
		if (err == nil) != tc.valid {
			t.Fatalf("%s %v: %v", tc.field, tc.value, err)
		}
	}
}
