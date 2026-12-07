package codec

import (
	"strings"
	"unicode/utf16"
)

// Some Figma collections spell a family as a token (e.g. Public_Sans).
// The spelling alone does not establish which font actually drew the text.
// For an unchanged source layer, the glyph cache can identify the selected
// mode's family and distinguish its regular and bold runs.
func sourceRunFace(before, after Node, derived map[string]any) (Node, bool) {
	if before.HasFontAxes || after.HasFontAxes || before.DetachedOpticalSize != after.DetachedOpticalSize || after.FontFamily == "" {
		return Node{}, false
	}
	metrics := after
	metrics.FontFamily = before.FontFamily
	if TypographyChanged(before, metrics) {
		return Node{}, false
	}
	_, weight, italic := namedFontWeight(after.FontStyle)
	if weight == 0 {
		return Node{}, false
	}
	faces, _ := derived["fontMetaData"].([]any)
	family := ""
	found := false
	for _, raw := range faces {
		face, _ := raw.(map[string]any)
		key, _ := face["key"].(map[string]any)
		name, _ := key["family"].(string)
		if name == "" || family != "" && family != name ||
			name != after.FontFamily && strings.ReplaceAll(name, " ", "_") != after.FontFamily {
			return Node{}, false
		}
		family = name
		if face["fontWeight"] != int32(weight) {
			continue
		}
		style, _ := key["style"].(string)
		_, namedWeight, namedItalic := namedFontWeight(style)
		slant := face["fontStyle"]
		if namedWeight != weight || namedItalic != italic ||
			(slant != "NORMAL" && slant != "ITALIC" && slant != "OBLIQUE") ||
			(slant != "NORMAL") != italic {
			continue
		}
		if found {
			return Node{}, false
		}
		found = true
		metrics.FontFamily, metrics.FontStyle = name, style
		metrics.FontPostScript, _ = key["postscript"].(string)
	}
	return metrics, found
}

// Verify the homogeneous point size and leading separately from the faces.
// List marker glyphs have no character index. Their recorded paragraph and
// baseline must agree before they can be omitted from the character check.
func (d *Document) sourceRunGeometry(node Node, source, derived map[string]any) bool {
	if source["characters"] != node.Text || node.Text == "" || derived["characters"] != nil && derived["characters"] != node.Text ||
		checkPlacedTextBaselines(node.Text, derived) != nil {
		return false
	}
	box, _ := derived["layoutSize"].(map[string]any)
	if box["x"] != node.Width || box["y"] != node.Height {
		return false
	}
	leading := node.LineHeight.Pixels(node.FontSize)
	lines, _ := derived["baselines"].([]any)
	var last uint32
	for _, item := range lines {
		line, _ := item.(map[string]any)
		if line["firstCharacter"] != last || line["lineHeight"] != leading {
			return false
		}
		last, _ = line["endCharacter"].(uint32)
	}
	if int(last) != TextUTF16Length(node.Text) {
		return false
	}
	markers, err := archivedListMarkers(node.Text, source, derived)
	if err != nil {
		return false
	}
	glyphs := textOutlineRecords(node.Text, derived, true)
	remaining := []rune(node.Text)
	var offset uint32
	var previous map[string]any
	var priorCharacter rune
	for i, item := range glyphs {
		glyph, _ := item.(map[string]any)
		blob, ok := glyph["commandsBlob"].(uint32)
		if _, exists := d.Blob(blob); !ok || !exists || glyph["fontSize"] != node.FontSize {
			return false
		}
		if _, marker := markers[i]; marker {
			continue
		}
		for len(remaining) > 0 && remaining[0] == '\n' {
			offset++
			remaining = remaining[1:]
		}
		if priorCharacter == 'f' && glyph["firstCharacter"] == offset+1 && len(remaining) >= 2 && (remaining[0] == 'i' || remaining[0] == 'l') &&
			followsSavedFLigature(offset, previous, glyph, source, derived) {
			remaining = remaining[1:]
			offset++
		}
		if len(remaining) == 0 || glyph["firstCharacter"] != offset {
			return false
		}
		previous, priorCharacter = glyph, remaining[0]
		offset += uint32(utf16.RuneLen(remaining[0]))
		remaining = remaining[1:]
	}
	return len(remaining) == 0
}

// Figma lays out fi and fl with one outline but keeps an editable caret for
// each character. Prove the middle caret bisects the cluster and that both
// surrounding glyph pens agree with those caret positions on the same line.
func followsSavedFLigature(missing uint32, previous, next, source, derived map[string]any) bool {
	if missing == 0 || previous["firstCharacter"] != missing-1 || next["firstCharacter"] != missing+1 {
		return false
	}
	styles, _ := source["characterStyleIDs"].([]any)
	styleAt := func(i uint32) any {
		if int(i) >= len(styles) {
			return uint32(0)
		}
		return styles[i]
	}
	if styleAt(missing-1) != styleAt(missing) {
		return false
	}
	pens, _ := derived["logicalIndexToCharacterOffsetMap"].([]any)
	if int(missing)+1 >= len(pens) {
		return false
	}
	left, a := pens[missing-1].(float32)
	middle, b := pens[missing].(float32)
	right, c := pens[missing+1].(float32)
	p, _ := previous["position"].(map[string]any)
	q, _ := next["position"].(map[string]any)
	x1, a1 := p["x"].(float32)
	x2, a2 := q["x"].(float32)
	y1, b1 := p["y"].(float32)
	y2, b2 := q["y"].(float32)
	return a && b && c && a1 && a2 && b1 && b2 && finite(left) && finite(right) && right > left &&
		middle == (right+left)*0.5 && y1 == y2 && x2-x1 == right-left
}
