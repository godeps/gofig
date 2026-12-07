package preview

import (
	"maps"
	"testing"

	"github.com/godeps/gofig/codec"
)

func TestPlacedMultiFaceTextRequiresItsExactPhysicalOutlinesAndFaces(t *testing.T) {
	font := func(style string) map[string]any { return map[string]any{"family": "Mono", "style": style} }
	a, b := font("Regular"), font("Semibold")
	row := func(id uint32, f map[string]any) any { return map[string]any{"styleID": id, "fontName": f} }
	face := func(f map[string]any) any {
		digest := [20]byte{0x55}
		return map[string]any{"key": f, "fontDigest": digest[:]}
	}
	source := map[string]any{"characters": "ab", "styleOverrideTable": []any{row(4, a), row(5, b)}, "characterStyleIDs": []any{uint32(4), uint32(5)}}
	metrics := map[string]any{"glyphs": []any{map[string]any{"firstCharacter": uint32(0), "commandsBlob": uint32(8)}, map[string]any{"firstCharacter": uint32(1), "commandsBlob": uint32(9)}}, "fontMetaData": []any{face(a), face(b)}}
	ids := []uint32{4, 5}
	check := func(p, s map[string]any, used []uint32) bool {
		return samePhysicalRunOutlines("ab", source, metrics, p, s, used)
	}
	if !check(source, metrics, ids) {
		t.Fatal("identical saved source rejected")
	}
	bad := maps.Clone(metrics)
	bad["glyphs"] = []any{map[string]any{"commandsBlob": uint32(9)}}
	if check(source, bad, ids) {
		t.Fatal("changed outline accepted")
	}
	bad = maps.Clone(metrics)
	bad["fontMetaData"] = []any{face(a), face(a)}
	if check(source, bad, ids) {
		t.Fatal("ambiguous source faces accepted")
	}
	other := maps.Clone(source)
	other["characterStyleIDs"] = []any{uint32(5), uint32(4)}
	if check(other, metrics, ids) || check(source, metrics, []uint32{4, 0}) {
		t.Fatal("changed or inherited range reused its saved face")
	}
}

func TestLiteralLayoutPairsEachClusterWithItsActiveArchivedFace(t *testing.T) {
	font := func(name string) map[string]any { return map[string]any{"family": "DM Sans", "style": name} }
	row := func(id uint32, name string) any { return map[string]any{"styleID": id, "fontName": font(name)} }
	face := func(name string) any {
		h := [20]byte{7}
		return map[string]any{"key": font(name), "fontDigest": h[:]}
	}
	source := map[string]any{"characterStyleIDs": []any{uint32(2), uint32(2), uint32(7)}, "styleOverrideTable": []any{row(2, "Italic"), row(7, "Regular")}}
	data := map[string]any{"fontMetaData": []any{face("Italic"), face("Regular")}}
	a, b := uint32(0), uint32(2)
	glyphs := []codec.TextOutline{{FirstCharacter: &a}, {FirstCharacter: &b}}
	styles := map[uint32]codec.TextRunStyle{2: {Node: codec.Node{FontFamily: "DM Sans", FontStyle: "Italic"}}, 7: {Node: codec.Node{FontFamily: "DM Sans", FontStyle: "Regular"}}}
	check := func() bool { return placedLiteralRunFaces("fix", source, data, styles, glyphs, []uint32{2, 7}) }
	if !check() || placedLiteralRunFaces("fax", source, data, styles, glyphs, []uint32{2, 7}) {
		t.Fatal("ligature ownership or incomplete cluster accepted incorrectly")
	}
	source["characterStyleIDs"].([]any)[1] = uint32(7)
	if check() {
		t.Fatal("glyph crossed style boundary")
	}
	source["characterStyleIDs"].([]any)[1] = uint32(2)
	styles[2] = styles[7]
	if check() {
		t.Fatal("changed effective face")
	}
}
