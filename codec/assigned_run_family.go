package codec

import (
	"math"
	"reflect"
)

// A placed range that covers the whole assigned literal can keep the face its
// glyphs were drawn in when the bound family is unavailable. Its numeric
// layout, glyph coverage and unique saved face have to agree independently.
func matchesAssignedRunFamily(before, after Node, derived map[string]any, available func(string) bool) bool {
	if before.FontFamily == after.FontFamily || available(after.FontFamily) || !available(before.FontFamily) ||
		before.Text != after.Text || before.FontPostScript == "" || before.HasFontAxes {
		return false
	}
	after.FontFamily = before.FontFamily
	if TypographyChanged(before, after) || !SavedGlyphsCoverLiteral(before.Text, derived) {
		return false
	}
	faces, _ := derived["fontMetaData"].([]any)
	font := map[string]any{"family": before.FontFamily, "style": before.FontStyle, "postscript": before.FontPostScript}
	if len(faces) != 1 || CheckPlacedFontFace(font, derived) != nil {
		return false
	}
	weight, italic := RecordedFontFace(before.FontFamily, before.FontStyle, nil)
	recordedWeight, recordedItalic := RecordedFontFace(before.FontFamily, before.FontStyle, derived)
	if weight != recordedWeight || italic != recordedItalic {
		return false
	}
	glyphs, _ := derived["glyphs"].([]any)
	for _, raw := range glyphs {
		glyph, _ := raw.(map[string]any)
		if glyph["fontSize"] != before.FontSize {
			return false
		}
	}
	lines, _ := derived["baselines"].([]any)
	if len(lines) != 1 {
		return false
	}
	line, _ := lines[0].(map[string]any)
	box, _ := derived["layoutSize"].(map[string]any)
	height := before.LineHeight.Pixels(before.FontSize)
	width, ok := line["width"].(float32)
	if !ok || !finite(width) || width <= 0 || height <= 0 || box["y"] != height || line["lineHeight"] != height || before.Height != height {
		return false
	}
	// WIDTH_AND_HEIGHT measures an unwrapped line, then lays it out at least
	// at ceil(longestLine). A left-aligned line keeps its ink when the outer
	// instance saved the adjacent lower integer box and the inner one rounded up.
	rounded := float32(math.Ceil(float64(width)))
	return box["x"] == rounded && (before.Width == rounded || before.TextFormat.AutoResize == "WIDTH_AND_HEIGHT" &&
		(before.TextFormat.Horizontal == "LEFT" || before.TextFormat.Horizontal == "") && before.Width == float32(math.Floor(float64(width))))
}

// Assignment geometry belongs to the instance level where the walker resolved
// the property. Outer instances can also cache the same string and dimensions.
func (o *InstanceOccurrence) ownsAssignedTextCache(text string, data, metrics map[string]any) bool {
	if o == nil || o.TextChanged || o.PropertyTextData == nil {
		return false
	}
	var saved map[string]any
	for _, edit := range o.Edits {
		if edit.TextMetrics == nil {
			continue
		}
		if saved != nil || !edit.IsDerivedRecord() {
			return false
		}
		saved = edit.TextMetrics
	}
	if saved == nil {
		return false
	}
	source, derived := NativeTextIndexes(text, o.PropertyTextData, saved)
	return reflect.DeepEqual(data, source) && reflect.DeepEqual(metrics, derived)
}
