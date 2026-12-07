package prepare

import (
	figcodec "github.com/godeps/gofig/codec"
	"testing"
)

func TestNuxtSlotPaintClaimsUseTheClearedDashPattern(t *testing.T) {
	roots := []figcodec.ID{{Session: 3644, Local: 283213}, {Session: 3721, Local: 207057}, {Session: 3724, Local: 10161}}
	doc := openSceneFixture(t, "nuxtui.fig")
	p := projectFixtureOccurrences(t, doc, roots...)
	for _, root := range roots {
		checked := 0
		overrides := p.nodes[root]["instanceOverrides"].(map[string]any)
		entries := overrides["descendants"].(map[string]any)["entries"].([]preparedEntry)
		for _, row := range entries {
			id, err := figcodec.ParseID(row[0].(string))
			if err != nil {
				t.Fatal(err)
			}
			layer := p.nodes[id]
			if layer["componentId"] != "1714:55358" {
				continue
			}
			fields := map[string]any{}
			for _, v := range row[1].(map[string]any)["entries"].([]preparedEntry) {
				fields[v[0].(string)] = v[1]
			}
			if _, ok := fields["dashPattern"]; !ok {
				continue
			}
			checked++
			for _, value := range []any{layer["strokes"], fields["strokes"]} {
				paints, ok := value.([]map[string]any)
				if !ok || len(paints) != 1 {
					t.Fatalf("%s should own one stroke: %v", root, value)
				}
				pattern, ok := paints[0]["dashPattern"].([]any)
				if !ok || len(pattern) != 0 {
					t.Errorf("%s inherited stale dashes %v", root, pattern)
				}
			}
		}
		if checked != 1 {
			t.Errorf("expected one cleared slot for %s, found %d", root, checked)
		}
	}
	base := p.nodes[figcodec.ID{Session: 1714, Local: 55358}]
	if original := base["dashPattern"].([]any); len(original) != 2 {
		t.Fatalf("component's source dashes changed: %v", original)
	}
}
