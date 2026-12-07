package codec

import (
	"maps"
	"slices"
	"testing"
)

func TestNuxtVariantTextCacheKeepsActiveAndHistoricalSourcesSeparate(t *testing.T) {
	ctx := t.Context()
	d, err := OpenDocument(ctx, openFixture(t, "nuxtui"))
	if err != nil {
		t.Fatal(err)
	}
	g, err := d.InstanceGeometry(ctx, ID{4170, 46468})
	if err != nil {
		t.Fatal(err)
	}
	const old = "1714:64877/1714:62753/1702:33773"
	const active = "1714:64877/1714:62753/1702:33901"
	result, err := d.ResolveInstanceEdits(ctx, g)
	if err != nil || len(result.Derived[active].TextMetrics) == 0 || len(result.Derived[old].TextMetrics) != 0 || !slices.ContainsFunc(result.HistoricalPaths, func(p InstancePathDiagnostic) bool {
		return InstancePathKey(p.Path) == old && p.Reason == "replaced-variant-text" && p.SourceComponent == (ID{1702, 33771}) && p.ActiveComponent == (ID{1702, 33899})
	}) {
		t.Fatalf("independent current and previous text caches unresolved: %v", err)
	}
	for _, mutation := range []func(map[string]InstanceEdit){
		func(edits map[string]InstanceEdit) { delete(edits, active) },
		func(edits map[string]InstanceEdit) {
			entry := edits[old]
			entry.Opacity = new(float32(.4))
			edits[old] = entry
		},
	} {
		input := g
		input.Derived = maps.Clone(g.Derived)
		mutation(input.Derived)
		if _, err := d.ResolveInstanceEdits(ctx, input); err == nil {
			t.Fatal("accepted an unproven former layout or property")
		}
	}
}
