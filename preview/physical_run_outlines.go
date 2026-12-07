package preview

import (
	"reflect"
	"slices"

	"github.com/godeps/gofig/codec"
)

// FIG does not store a font key per glyph. For a multi-face placement, the
// physical layer can establish the correspondence when its character runs and
// every archived pen, outline blob, size and advance match the placement.
func samePhysicalRunOutlines(text string, physical, saved, placed, metrics map[string]any, styleIDs []uint32) bool {
	if physical["characters"] != text || len(styleIDs) == 0 || slices.Contains(styleIDs, uint32(0)) {
		return false
	}
	physical, saved = codec.NativeTextIndexes(text, physical, saved)
	for _, key := range []string{"characterStyleIDs", "styleOverrideTable"} {
		if !reflect.DeepEqual(physical[key], placed[key]) {
			return false
		}
	}
	glyphs, _ := metrics["glyphs"].([]any)
	if len(glyphs) == 0 || !reflect.DeepEqual(saved["glyphs"], glyphs) {
		return false
	}
	sourceFonts, _ := saved["fontMetaData"].([]any)
	fonts, _ := metrics["fontMetaData"].([]any)
	if len(fonts) < 2 || len(fonts) > len(sourceFonts) {
		return false
	}
	seen := make(map[[2]string]bool, len(fonts))
	for _, item := range fonts {
		f, _ := item.(map[string]any)
		key, _ := f["key"].(map[string]any)
		family, _ := key["family"].(string)
		style, _ := key["style"].(string)
		id := [2]string{family, style}
		digest, _ := f["fontDigest"].([]byte)
		if family == "" || style == "" || seen[id] || len(digest) != 20 ||
			!slices.ContainsFunc(digest, func(b byte) bool { return b != 0 }) ||
			!slices.ContainsFunc(sourceFonts, func(s any) bool { return reflect.DeepEqual(s, item) }) {
			return false
		}
		seen[id] = true
	}
	table := codec.TextStyleTable(placed)
	for _, id := range styleIDs {
		font, _ := table[id]["fontName"].(map[string]any)
		family, _ := font["family"].(string)
		style, _ := font["style"].(string)
		if font == nil || !seen[[2]string{family, style}] {
			return false
		}
	}
	return true
}

// A literal override and its own placement layout may contain several fonts.
// Every cluster must belong to one declared font, including both characters
// of a Latin ligature. Font variables must still resolve to that exact face.
func placedLiteralRunFaces(text string, source, metrics map[string]any, styles map[uint32]codec.TextRunStyle, glyphs []codec.TextOutline, ids []uint32) bool {
	charStyles, _ := source["characterStyleIDs"].([]any)
	if len(charStyles) != len(text) || len(glyphs) == 0 || len(ids) != len(glyphs) {
		return false
	}
	table := codec.TextStyleTable(source)
	faceRows, _ := metrics["fontMetaData"].([]any)
	faces := make(map[[2]string]bool, len(faceRows))
	for _, raw := range faceRows {
		face, _ := raw.(map[string]any)
		key, _ := face["key"].(map[string]any)
		family, _ := key["family"].(string)
		style, _ := key["style"].(string)
		name := [2]string{family, style}
		digest, _ := face["fontDigest"].([]byte)
		if family == "" || style == "" || len(digest) != 20 || !slices.ContainsFunc(digest, func(b byte) bool { return b != 0 }) || faces[name] {
			return false
		}
		faces[name] = true
	}
	used := make(map[[2]string]bool)
	end := len(text)
	for i := len(glyphs) - 1; i >= 0; i-- {
		start := glyphs[i].FirstCharacter
		id := ids[i]
		if start == nil || uint64(*start) >= uint64(end) || id == 0 {
			return false
		}
		cluster := text[*start:end]
		if len(cluster) > 1 && cluster != "fi" && cluster != "fl" || len(cluster) == 1 && cluster[0] >= 0x80 {
			return false
		}
		for _, charStyle := range charStyles[*start:end] {
			if charStyle != id {
				return false
			}
		}
		font, _ := table[id]["fontName"].(map[string]any)
		resolved := styles[id].Node
		name := [2]string{resolved.FontFamily, resolved.FontStyle}
		if font["family"] != name[0] || font["style"] != name[1] || !faces[name] {
			return false
		}
		used[name] = true
		end = int(*start)
	}
	return end == 0 && len(used) == len(faces)
}
