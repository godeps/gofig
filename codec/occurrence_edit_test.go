package codec

import (
	"bytes"
	"testing"
)

func TestOccurrenceAppearancePersistsOnlyOnOwningPlacement(t *testing.T) {
	ctx := t.Context()
	doc, err := NewDocument(ctx, "覆盖")
	if err != nil {
		t.Fatal(err)
	}
	page := doc.Pages()[0]
	master := occurrenceTestLayer(t, doc, page, "SYMBOL", 10, 10, 0, 0, nil)
	blue := Color{B: 1, A: 1}
	leaf := occurrenceTestLayer(t, doc, master, "RECTANGLE", 10, 10, 0, 0, map[string]any{
		"fillPaints":  []any{solidPaint(blue)},
		"overrideKey": encodeID(ID{Session: 99, Local: 1}),
	})
	outer := occurrenceTestLayer(t, doc, page, "SYMBOL", 20, 10, 0, 0, nil)
	placement := func(parent, definition ID, x float32) ID {
		return occurrenceTestLayer(t, doc, parent, "INSTANCE", 10, 10, x, 0, map[string]any{
			"symbolData": map[string]any{"symbolID": encodeID(definition)},
		})
	}
	left, right := placement(outer, master, 0), placement(outer, master, 10)
	owner, sibling := placement(page, outer, 20), placement(page, outer, 40)
	doc = reopenOccurrenceTest(t, doc)
	guarded := map[ID][]byte{}
	for _, id := range []ID{leaf, master, outer, left, right, sibling} {
		guarded[id] = bytes.Clone(doc.records[doc.nodes[id].recordIndex])
	}
	path := owner.String() + "/" + left.String() + "/" + leaf.String()
	red := Color{R: 1, A: .75}
	if err := doc.SetOccurrenceAppearance(ctx, path, OccurrenceAppearanceChange{
		Opacity: new(float32(.4)),
		Fill:    &red,
	}); err != nil {
		t.Fatal(err)
	}
	if err := doc.SetOccurrenceAppearance(ctx, path, OccurrenceAppearanceChange{Opacity: new(float32(.6))}); err != nil {
		t.Fatal(err)
	}
	doc = reopenOccurrenceTest(t, doc)
	for id, expected := range guarded {
		if !bytes.Equal(doc.records[doc.nodes[id].recordIndex], expected) {
			t.Fatalf("写回改变了源图层或兄弟实例 %s", id)
		}
	}
	for _, test := range []struct {
		id, nested ID
		opacity    float32
		fill       Color
	}{
		{id: owner, nested: left, opacity: .6, fill: red},
		{id: owner, nested: right, opacity: 1, fill: blue},
		{id: sibling, nested: left, opacity: 1, fill: blue},
	} {
		path := test.id.String() + "/" + test.nested.String() + "/" + leaf.String()
		target, err := doc.occurrenceAppearanceTarget(ctx, test.id, path)
		if err != nil {
			t.Fatal(err)
		}
		paints, err := NewStyleResolver(doc).OccurrencePaints(ctx, target, false)
		if err != nil || len(paints) != 1 || paints[0].Color != test.fill || target.Layer.Opacity != test.opacity {
			t.Fatalf("实例 %s 的覆盖无效: opacity=%g fills=%+v err=%v", test.id, target.Layer.Opacity, paints, err)
		}
	}
}
