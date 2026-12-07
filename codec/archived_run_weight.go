package codec

import "slices"

// A physical run may store a compound font-style declaration together with
// a different, explicitly named and archived face. The scene importer preserves
// that face. Reusing it is safe across mode switches only when every mode of the
// referenced style token explicitly contains the same literal.
func (scope *VariableScope) keepsArchivedRunStyle(font, derived, declaration map[string]any) bool {
	if font == nil || declaration["dataType"] != "FONT_STYLE" || scope == nil || scope.resolver == nil {
		return false
	}
	binding, err := ParsePropertyBinding("FONT_STYLE", declaration)
	if err != nil || binding.Scale != 1 || binding.operation != "" {
		return false
	}
	index := scope.resolver.index
	variable, ok := index.Resolve(binding.Reference)
	if !ok || variable.ValueType != binding.result {
		return false
	}
	collection, ok := index.Collection(variable)
	if !ok || collection.ExtendedModes || len(collection.Modes) == 0 || len(collection.Modes) != len(variable.Values) {
		return false
	}
	name, _ := font["style"].(string)
	_, named, italic := namedFontWeight(name)
	if named == 0 {
		return false
	}
	switch {
	case binding.fontWeight && binding.result == "FLOAT" && slices.Equal(variable.Scopes, []string{"FONT_STYLE"}):
		var weight float32
		for i, mode := range collection.Modes {
			entry := variable.Values[mode.ID]
			v, ok := entry.Value.(float32)
			if !ok || entry.Type != "FLOAT" || !finite(v) || v < 100 || v > 900 || v != float32(int(v/100)*100) || i != 0 && v != weight {
				return false
			}
			weight = v
		}
		if float32(named) == weight {
			return false
		}
	case !binding.fontWeight && binding.result == "STRING" && len(variable.Scopes) == 0 && name == "Regular":
		// The importer preserves the upright archived face for a compound "italic"
		// declaration on a physical character run. An alias or mode change requires layout.
		for _, mode := range collection.Modes {
			entry := variable.Values[mode.ID]
			if entry.Type != "STRING" || entry.Value != "italic" {
				return false
			}
		}
	default:
		return false
	}
	ps, _ := font["postscript"].(string)
	if ps == "" || CheckPlacedFontFace(font, derived) != nil {
		return false
	}
	matches := 0
	rows, _ := derived["fontMetaData"].([]any)
	for _, item := range rows {
		face, _ := item.(map[string]any)
		key, _ := face["key"].(map[string]any)
		if key["family"] != font["family"] || key["style"] != font["style"] {
			continue
		}
		digest, _ := face["fontDigest"].([]byte)
		if len(digest) != 20 || !slices.ContainsFunc(digest, func(b byte) bool { return b != 0 }) || face["fontWeight"] != int32(named) || (face["fontStyle"] != "NORMAL") != italic {
			return false
		}
		matches++
	}
	return matches == 1
}
