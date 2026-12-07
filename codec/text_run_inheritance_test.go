package codec

import (
	"maps"
	"strings"
	"testing"
)

func TestArchivedCharactersKeepOnlyFullyShadowedLayerTypography(t *testing.T) {
	ctx := t.Context()
	d, err := NewDocument(ctx, "Range inheritance")
	if err != nil {
		t.Fatal(err)
	}
	id, err := d.AddLayer(ctx, LayerSpec{Parent: d.Pages()[0], Kind: "TEXT", Name: "Run", Bounds: Bounds{Width: 100, Height: 20}, Text: "ab", FontFamily: "Example", FontStyle: "Regular", FontSize: 16})
	if err != nil {
		t.Fatal(err)
	}
	node, _ := d.Node(id)
	after := node
	after.FontStyle = "Bold"
	data := map[string]any{"characters": "ab", "characterStyleIDs": []any{uint32(1), uint32(1)}, "styleOverrideTable": []any{map[string]any{"styleID": uint32(1), "fontName": map[string]any{"family": "Other", "style": "Regular", "postscript": "Other-Regular"}}}}
	metrics := map[string]any{"glyphs": []any{map[string]any{"firstCharacter": uint32(0)}, map[string]any{"firstCharacter": uint32(1)}}}
	if err := d.patchFields(ctx, d.nodes[id], map[string]any{"textData": data, "derivedTextData": metrics}); err != nil {
		t.Fatal(err)
	}
	styles := NewStyleResolver(d)
	ok, err := styles.TextRunsKeepTypography(ctx, node, after, nil)
	if err != nil || !ok {
		t.Fatalf("base style leaked into fully specified range: %t %v", ok, err)
	}
	data["characterStyleIDs"] = []any{uint32(1), uint32(0)}
	if err := d.patchFields(ctx, d.nodes[id], map[string]any{"textData": data}); err != nil {
		t.Fatal(err)
	}
	if ok, err = styles.TextRunsKeepTypography(ctx, node, after, nil); err != nil || ok {
		t.Fatalf("changed base face ignored on unstyled character: %t %v", ok, err)
	}
	italic := Node{Kind: "TEXT", FontStyle: "Regular Italic"}
	if !applyPropertyValue(&italic, "FONT_STYLE", "italic") || italic.FontStyle != "Regular Italic" {
		t.Fatal("lost authored spelling of regular italic")
	}
	italic.FontStyle = "Bold Italic"
	if !applyPropertyValue(&italic, "FONT_STYLE", "italic") || italic.FontStyle == "Bold Italic" {
		t.Fatal("italic string incorrectly retained a different weight")
	}
}

func TestSourceRichTextKeepsOnlyProvenFixedFontStyle(t *testing.T) {
	ctx := t.Context()
	d, err := NewDocument(ctx, "分段字体变量")
	if err != nil {
		t.Fatal(err)
	}
	id, err := d.AddLayer(ctx, LayerSpec{Parent: d.Pages()[0], Kind: "TEXT", Name: "段落",
		Bounds: Bounds{Width: 100, Height: 20}, Text: "a b", FontFamily: "Example Sans", FontStyle: "9pt Regular", FontSize: 16})
	if err != nil {
		t.Fatal(err)
	}
	font := map[string]any{"family": "Example Sans", "style": "9pt Regular", "postscript": "ExampleSans-9ptRegular"}
	data := map[string]any{"characters": "a b", "characterStyleIDs": []any{uint32(1), uint32(0), uint32(1)},
		"styleOverrideTable": []any{map[string]any{"styleID": uint32(1), "fontName": font}}}
	baseline := map[string]any{"firstCharacter": uint32(0), "endCharacter": uint32(3), "lineHeight": float32(20),
		"position": map[string]any{"x": float32(0), "y": float32(16)}}
	glyph := map[string]any{"firstCharacter": uint32(1), "fontSize": float32(16)}
	digest := [20]byte{0x7e, 0x47}
	metrics := map[string]any{"layoutSize": map[string]any{"x": float32(100), "y": float32(20)}, "glyphs": []any{glyph},
		"baselines": []any{baseline}, "fontMetaData": []any{map[string]any{
			"key": font, "fontWeight": int32(400), "fontStyle": "NORMAL", "fontDigest": digest[:]}}}
	if err := d.patchFields(ctx, d.nodes[id], map[string]any{"fontName": font, "textData": data, "derivedTextData": metrics}); err != nil {
		t.Fatal(err)
	}
	d = reopenOccurrenceTest(t, d)
	before, _ := d.Node(id)
	set, light, dark, token := ID{Local: 10}, ID{Local: 11}, ID{Local: 12}, ID{Local: 13}
	values := map[ID]VariableValue{light: {Type: "FLOAT", Value: float32(600)}, dark: {Type: "FLOAT", Value: float32(600)}}
	index, err := IndexVariables([]VariableResource{
		{Kind: "VARIABLE_SET", ID: set, Modes: []VariableMode{{ID: light}, {ID: dark}}},
		{Kind: "VARIABLE", ID: token, Parent: set, ValueType: "FLOAT", Scopes: []string{"FONT_STYLE"}, Values: values},
	})
	if err != nil {
		t.Fatal(err)
	}
	alias := map[string]any{"dataType": "ALIAS", "resolvedDataType": "FLOAT", "value": map[string]any{"alias": map[string]any{"guid": encodeID(token)}}}
	declaration := map[string]any{"dataType": "FONT_STYLE", "value": map[string]any{"fontStyleValue": map[string]any{"asFloat": alias}}}
	resolver := NewVariableResolver(d, index)
	scope := resolver.defaults.withModes(map[ID]ID{set: dark})
	after, err := scope.ApplyPropertyVariables(before, map[string]map[string]any{"FONT_STYLE": declaration}, nil)
	if err != nil || after.FontStyle != "9pt SemiBold" {
		t.Fatalf("应先解析出复合字重: %s %v", after.FontStyle, err)
	}
	styles := NewStyleResolver(d)
	check := func(want string, input Node, scope *VariableScope, wantError string) {
		t.Helper()
		got, err := styles.KeepSourceTextRunFace(ctx, before, input, declaration, scope)
		if got.FontStyle != want || wantError == "" && err != nil || wantError != "" && (err == nil || !strings.Contains(err.Error(), wantError)) {
			t.Fatalf("期望 %s / %q，得到 %s / %v", want, wantError, got.FontStyle, err)
		}
		if want == before.FontStyle && got.FontPostScript != before.FontPostScript {
			t.Fatal("未保留源字体的 PostScript 标识")
		}
	}
	check(before.FontStyle, after, scope, "")
	resized := after
	resized.LineHeight = TextLength{Unit: "PIXELS", Value: 22}
	check(after.FontStyle, resized, scope, "")
	values[dark] = VariableValue{Type: "FLOAT", Value: float32(700)}
	check(after.FontStyle, after, &resolver.defaults, "")
	values[dark] = values[light]
	stale := maps.Clone(metrics)
	stale["glyphs"] = []any{map[string]any{"firstCharacter": uint32(0), "fontSize": float32(16)}}
	if err := d.patchFields(ctx, d.nodes[id], map[string]any{"derivedTextData": stale}); err != nil {
		t.Fatal(err)
	}
	check(after.FontStyle, after, scope, "未覆盖继承图层字体的字符")
}
