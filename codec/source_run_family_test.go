package codec

import (
	"maps"
	"slices"
	"testing"
)

func TestNuxtSourceRangesUseTheFamilyRecordedForTheirPageMode(t *testing.T) {
	ctx := t.Context()
	doc, err := OpenDocument(ctx, openFixture(t, "nuxtui"))
	if err != nil {
		t.Fatal(err)
	}
	id := ID{Session: 3518, Local: 11074}
	node, ok := doc.Node(id)
	if !ok || node.FontFamily != "DM Sans" || node.Width != 840 || node.Height != 168 {
		t.Fatal("missing original Accordion paragraph")
	}
	r := NewStyleResolver(doc)
	n, err := r.TextNode(ctx, node)
	if err != nil {
		t.Fatal(err)
	}
	source, derived, err := doc.TextData(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	source, derived = NativeTextIndexes(n.Text, source, derived)
	ranges, styles, err := r.NativeTextRuns(ctx, n, source, derived, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(ranges) != 11 || styles[0].Node.FontFamily != "Public Sans" || styles[9].Node.FontFamily != "Public Sans" ||
		styles[0].Weight != 400 || styles[9].Weight != 600 {
		t.Fatalf("wrong source ranges or faces: %v / %v / %v", ranges, styles[0].Node.FontStyle, styles[9].Node.FontStyle)
	}
	glyphs, rects, err := doc.DecodeSourceTextDrawing(ctx, n, source, derived)
	if err != nil || len(glyphs) != 352 {
		t.Fatalf("paragraph outlines: %d / %v", len(glyphs), err)
	}
	ids, err := SavedGlyphStyles(ranges, styles, glyphs, rects)
	if err != nil || !slices.Contains(ids, uint32(9)) || !slices.Contains(ids, uint32(0)) {
		t.Fatalf("run paints: %v", err)
	}
	if _, _, err := r.NativePlacedTextRuns(ctx, n, source, derived, nil); err == nil {
		t.Fatal("unverified instance reused source paragraph geometry")
	}
	reject := func(name string, content, metrics map[string]any) {
		t.Helper()
		if _, _, err := r.NativeTextRuns(ctx, n, content, metrics, nil); err == nil {
			t.Errorf("accepted %s", name)
		}
	}
	stale := maps.Clone(source)
	stale["characters"] = "Changed paragraph"
	reject("another literal", stale, derived)
	wrongBox := maps.Clone(derived)
	wrongBox["layoutSize"] = map[string]any{"x": float32(839), "y": float32(168)}
	reject("wrong layout box", source, wrongBox)
	wrongFont := maps.Clone(derived)
	faces := slices.Clone(derived["fontMetaData"].([]any))
	face := maps.Clone(faces[0].(map[string]any))
	key := maps.Clone(face["key"].(map[string]any))
	key["family"] = "Unrelated family"
	face["key"] = key
	faces[0] = face
	wrongFont["fontMetaData"] = faces
	reject("unrelated fallback face", source, wrongFont)
	badPen := maps.Clone(derived)
	rows := slices.Clone(derived["glyphs"].([]any))
	changed := maps.Clone(rows[3].(map[string]any))
	changed["firstCharacter"] = uint32(1)
	rows[3] = changed
	badPen["glyphs"] = rows
	reject("stale character offsets", source, badPen)
	// The next paragraph uses the same selected mode but contains real fl
	// and fi ligatures. Each cluster has a caret bisecting its two letters.
	id = ID{Session: 3518, Local: 11500}
	other, _ := doc.Node(id)
	n, err = r.TextNode(ctx, other)
	if err != nil {
		t.Fatal(err)
	}
	source, derived, err = doc.TextData(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	source, derived = NativeTextIndexes(n.Text, source, derived)
	_, styles, err = r.NativeTextRuns(ctx, n, source, derived, nil)
	if err != nil || styles[5].Weight != 600 || styles[7].Weight != 600 || styles[9].Weight != 600 {
		t.Fatalf("ligature paragraph: %v", err)
	}
	pens := slices.Clone(derived["logicalIndexToCharacterOffsetMap"].([]any))
	pens[151] = pens[150]
	staleCarets := maps.Clone(derived)
	staleCarets["logicalIndexToCharacterOffsetMap"] = pens
	reject("lost caret inside the fl ligature", source, staleCarets)
	mixed := maps.Clone(source)
	runIDs := slices.Clone(source["characterStyleIDs"].([]any))
	runIDs[151] = uint32(9)
	mixed["characterStyleIDs"] = runIDs
	reject("ligature spanning different fills", mixed, derived)
}
