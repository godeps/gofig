package codec

import (
	"strings"
	"testing"
)

func TestSavedTextVariableUsesEffectiveMode(t *testing.T) {
	set, normal, alternate := ID{Local: 10}, ID{Local: 11}, ID{Local: 12}
	weight := ID{Local: 16}
	family, style, height := ID{Local: 13}, ID{Local: 14}, ID{Local: 15}
	resources := []VariableResource{{ID: set, Kind: "VARIABLE_SET", Modes: []VariableMode{{ID: normal}, {ID: alternate}}}}
	variable := func(id ID, kind string, saved, changed any) VariableResource {
		return VariableResource{ID: id, Parent: set, Kind: "VARIABLE", ValueType: kind, Values: map[ID]VariableValue{
			normal: {Type: kind, Value: saved}, alternate: {Type: kind, Value: changed},
		}}
	}
	resources = append(resources, variable(family, "STRING", "Example", "Alternate"),
		variable(weight, "FLOAT", float32(400), float32(600)), variable(style, "STRING", "Regular", "Bold"), variable(height, "FLOAT", float32(20), float32(22)))
	index, err := IndexVariables(resources)
	if err != nil {
		t.Fatal(err)
	}
	doc, err := NewDocument(t.Context(), "文字变量")
	if err != nil {
		t.Fatal(err)
	}
	scope, err := NewVariableResolver(doc, index).Scope(t.Context(), doc.Pages()[0])
	if err != nil {
		t.Fatal(err)
	}
	alias := func(id ID, kind string) map[string]any {
		return map[string]any{"dataType": "ALIAS", "resolvedDataType": kind,
			"value": map[string]any{"alias": map[string]any{"guid": encodeID(id)}}}
	}
	node := Node{Kind: "TEXT", FontFamily: "Example", FontStyle: "Regular", FontSize: 16,
		LineHeight: TextLength{Unit: "PERCENT", Value: 125}}
	for _, binding := range []struct {
		field string
		data  map[string]any
	}{
		{"FONT_FAMILY", alias(family, "STRING")},
		{"FONT_STYLE", map[string]any{"dataType": "FONT_STYLE",
			"value": map[string]any{"fontStyleValue": map[string]any{"asString": alias(style, "STRING")}}}},
		{"FONT_STYLE", map[string]any{"dataType": "FONT_STYLE",
			"value": map[string]any{"fontStyleValue": map[string]any{"asFloat": alias(weight, "FLOAT")}}}},
		{"LINE_HEIGHT", alias(height, "FLOAT")},
	} {
		t.Run(binding.field, func(t *testing.T) {
			other := scope.WithModes([]VariableModeSelection{{Set: ResourceRef{GUID: &set}, Mode: alternate}})
			if active, err := other.CheckSavedTextVariable(node, binding.field, binding.data); active ||
				err == nil || !strings.Contains(err.Error(), binding.field) || !strings.Contains(err.Error(), "当前模式") {
				t.Fatalf("变化的模式错误地使用了旧字形: %t / %v", active, err)
			}
			local := other.WithModes([]VariableModeSelection{{Set: ResourceRef{GUID: &set}, Mode: normal}})
			if active, err := local.CheckSavedTextVariable(node, binding.field, binding.data); !active || err != nil {
				t.Fatalf("本地模式与保存排版一致时被阻止: %t / %v", active, err)
			}
		})
	}
}

func TestNumericFontWeightPreservesOpticalFaceAndSlant(t *testing.T) {
	n := Node{Kind: "TEXT", FontStyle: "9pt Regular Italic"}
	if !applyFontWeight(&n, 400) || n.FontStyle != "9pt Regular Italic" || !applyFontWeight(&n, 600) || n.FontStyle != "9pt SemiBold Italic" {
		t.Fatal(n.FontStyle)
	}
	if weight, italic := RecordedFontFace("DM Sans", n.FontStyle, nil); weight != 600 || !italic {
		t.Fatalf("wrong effective face: %d %t", weight, italic)
	}
	if applyFontWeight(&n, 499.5) {
		t.Fatal("nonstandard weight lost")
	}
	n.FontStyle = "Unknown Named Face"
	if applyFontWeight(&n, 400) {
		t.Fatal("unproven source face reused")
	}
}

func TestArchivedRunFaceNeedsOneUnchangingWeightAcrossAllModes(t *testing.T) {
	set, light, dark, token := ID{Local: 10}, ID{Local: 11}, ID{Local: 12}, ID{Local: 13}
	variable := VariableResource{Kind: "VARIABLE", ID: token, Parent: set, ValueType: "FLOAT", Scopes: []string{"FONT_STYLE"}, Values: map[ID]VariableValue{light: {Type: "FLOAT", Value: float32(600)}, dark: {Type: "FLOAT", Value: float32(600)}}}
	index, err := IndexVariables([]VariableResource{{Kind: "VARIABLE_SET", ID: set, Modes: []VariableMode{{ID: light}, {ID: dark}}}, variable})
	if err != nil {
		t.Fatal(err)
	}
	scope := NewVariableResolver(nil, index).defaults
	font := map[string]any{"family": "Example", "style": "9pt Regular", "postscript": "Example-9ptRegular"}
	digest := [20]byte{0x7e, 0x47}
	metadata := map[string]any{"fontMetaData": []any{map[string]any{"key": font, "fontWeight": int32(400), "fontStyle": "NORMAL", "fontDigest": digest[:]}}}
	arg := map[string]any{"dataType": "ALIAS", "resolvedDataType": "FLOAT", "value": map[string]any{"alias": map[string]any{"guid": encodeID(token)}}}
	data := map[string]any{"dataType": "FONT_STYLE", "value": map[string]any{"fontStyleValue": map[string]any{"asFloat": arg}}}
	if !scope.keepsArchivedRunStyle(font, metadata, data) {
		t.Fatal("exact archived physical face with fixed token not recognized")
	}
	clear(digest[:])
	if scope.keepsArchivedRunStyle(font, metadata, data) {
		t.Fatal("an empty face fingerprint cannot establish source identity")
	}
	digest[0] = 0x7e
	variable.Values[dark] = VariableValue{Type: "FLOAT", Value: float32(700)}
	if scope.keepsArchivedRunStyle(font, metadata, data) {
		t.Fatal("a changeable mode reused the stale face")
	}
	variable.Values[dark] = variable.Values[light]
	if scope.keepsArchivedRunStyle(map[string]any{"family": "Another", "style": "9pt Regular", "postscript": "Another-Regular"}, metadata, data) {
		t.Fatal("a different family reused the archived face")
	}
}

func TestPhysicalRunPreservesOnlyAnInvariantSlantDeclaration(t *testing.T) {
	set, token, a, b := ID{Local: 1}, ID{Local: 2}, ID{Local: 3}, ID{Local: 4}
	values := map[ID]VariableValue{a: {Type: "STRING", Value: "italic"}, b: {Type: "STRING", Value: "italic"}}
	idx, err := IndexVariables([]VariableResource{{Kind: "VARIABLE_SET", ID: set, Modes: []VariableMode{{ID: a}, {ID: b}}}, {Kind: "VARIABLE", ID: token, Parent: set, ValueType: "STRING", Values: values}})
	if err != nil {
		t.Fatal(err)
	}
	scope := NewVariableResolver(nil, idx).defaults
	font := map[string]any{"family": "SF Mono", "style": "Regular", "postscript": "SFMono-Regular"}
	digest := [20]byte{0xc4, 0x59}
	metadata := map[string]any{"fontMetaData": []any{map[string]any{"key": font, "fontWeight": int32(400), "fontStyle": "NORMAL", "fontDigest": digest[:]}}}
	arg := map[string]any{"dataType": "ALIAS", "resolvedDataType": "STRING", "value": map[string]any{"alias": map[string]any{"guid": encodeID(token)}}}
	data := map[string]any{"dataType": "FONT_STYLE", "value": map[string]any{"fontStyleValue": map[string]any{"asString": arg}}}
	if !scope.keepsArchivedRunStyle(font, metadata, data) {
		t.Fatal("upright archived face with invariant compound slant was rejected")
	}
	values[b] = VariableValue{Type: "STRING", Value: "Regular"}
	if scope.keepsArchivedRunStyle(font, metadata, data) {
		t.Fatal("changing the selected mode must invalidate the archived face")
	}
}
