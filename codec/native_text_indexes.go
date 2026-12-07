package codec

import (
	"maps"
	"slices"
	"unicode/utf16"
	"unicode/utf8"
)

// NativeTextIndexes converts a proven scalar-indexed Figma text cache to the
// UTF-16 indexing used for rendering style ranges. The stored archive and its
// separate prepared-scene projection keep their original numbers.
func NativeTextIndexes(text string, source, derived map[string]any) (map[string]any, map[string]any) {
	count := utf8.RuneCountInString(text)
	if count == len(text) || count == TextUTF16Length(text) {
		return source, derived
	}
	pens, _ := derived["logicalIndexToCharacterOffsetMap"].([]any)
	if len(pens) != count {
		return source, derived
	}
	if start, ok := derived["truncationStartIndex"].(int32); ok && start >= 0 {
		return source, derived
	}
	lines, _ := derived["baselines"].([]any)
	if len(lines) == 0 {
		return source, derived
	}
	last, _ := lines[len(lines)-1].(map[string]any)
	if last["endCharacter"] != uint32(count) || checkPlacedBaselineLength(uint32(count), derived) != nil {
		return source, derived
	}
	glyphs, _ := derived["glyphs"].([]any)
	if len(glyphs) == 0 {
		return source, derived
	}
	runes := []rune(text)
	offsets := make([]uint32, count+1)
	for i, r := range runes {
		offsets[i+1] = offsets[i] + uint32(utf16.RuneLen(r))
	}
	converted := slices.Clone(glyphs)
	for i, item := range glyphs {
		glyph, _ := item.(map[string]any)
		char, found := glyph["firstCharacter"].(uint32)
		if !found {
			if hasSourceTextList(source) {
				continue
			}
			return source, derived
		}
		if char >= uint32(count) {
			return source, derived
		}
		if points, ok := glyph["emojiCodePoints"].([]any); ok && !matchesEmojiScalars(runes[char:], points) {
			return source, derived
		}
		next := maps.Clone(glyph)
		next["firstCharacter"] = offsets[char]
		converted[i] = next
	}
	ids, _ := source["characterStyleIDs"].([]any)
	switch len(ids) {
	case 0, int(offsets[count]):
	case count:
		expanded := make([]any, 0, offsets[count])
		for i, id := range ids {
			for j := offsets[i]; j < offsets[i+1]; j++ {
				expanded = append(expanded, id)
			}
		}
		source = maps.Clone(source)
		source["characterStyleIDs"] = expanded
	default:
		return source, derived
	}
	baselines := make([]any, len(lines))
	for i, item := range lines {
		line := maps.Clone(item.(map[string]any))
		line["firstCharacter"] = offsets[line["firstCharacter"].(uint32)]
		line["endCharacter"] = offsets[line["endCharacter"].(uint32)]
		baselines[i] = line
	}
	derived = maps.Clone(derived)
	derived["baselines"] = baselines
	derived["glyphs"] = converted
	return source, derived
}

func matchesEmojiScalars(text []rune, points []any) bool {
	if len(points) == 0 || len(points) > len(text) || len(points) > 32 {
		return false
	}
	for i, p := range points {
		v, ok := p.(uint32)
		if !ok || !utf8.ValidRune(rune(v)) || rune(v) != text[i] {
			return false
		}
	}
	return true
}
