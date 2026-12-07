package codec

import "testing"

func TestScalarEmojiAssignmentUsesTheSavedLigatureAndNativeStyleRanges(t *testing.T) {
	const text = "👁️ A"
	glyph := func(offset uint32) map[string]any { return map[string]any{"firstCharacter": offset} }
	first := glyph(0)
	first["emojiCodePoints"] = []any{uint32(0x1f441), uint32(0xfe0f)}
	line := map[string]any{"firstCharacter": uint32(0), "endCharacter": uint32(4), "lineHeight": float32(16), "position": map[string]any{"x": float32(0), "y": float32(12)}}
	source := map[string]any{"characters": text, "characterStyleIDs": []any{uint32(3), uint32(3), uint32(0), uint32(4)}}
	glyphs := []any{first, glyph(2), glyph(3)}
	metrics := map[string]any{"baselines": []any{line}, "glyphs": glyphs, "logicalIndexToCharacterOffsetMap": []any{float32(0), float32(5), float32(10), float32(15)}}
	draw, cache := NativeTextIndexes(text, source, metrics)
	ids := draw["characterStyleIDs"].([]any)
	mapped := cache["glyphs"].([]any)
	if len(ids) != 5 || ids[4] != uint32(4) || mapped[1].(map[string]any)["firstCharacter"] != uint32(3) || !SavedGlyphsCoverLiteral(text, cache) {
		t.Fatal("scalar cache did not map the original emoji and following styled run")
	}
	if len(source["characterStyleIDs"].([]any)) != 4 || glyphs[1].(map[string]any)["firstCharacter"] != uint32(2) || line["endCharacter"] != uint32(4) {
		t.Fatal("native drawing changed the original archive")
	}
	first["emojiCodePoints"] = []any{uint32(0x1f441), uint32(0x61)}
	_, bad := NativeTextIndexes(text, source, metrics)
	if SavedGlyphsCoverLiteral(text, bad) || bad["baselines"].([]any)[0].(map[string]any)["endCharacter"] != uint32(4) {
		t.Fatal("unrelated emoji sequence accepted as current literal")
	}
}
