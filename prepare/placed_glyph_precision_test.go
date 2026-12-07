package prepare

import (
	"encoding/json/v2"
	"testing"

	figcodec "github.com/godeps/gofig/codec"
)

func TestNuxtPlacedTableLabelsRetainSourceGlyphCoordinates(t *testing.T) {
	doc := openSceneFixture(t, "nuxtui.fig")
	root := figcodec.ID{Session: 4170, Local: 46480}
	scene := projectFixtureOccurrences(t, doc, root)
	factor := float64(float32(0.4671633243560791))
	var labels int
	for _, layer := range scene.nodes {
		if layer["componentId"] != "1717:25132" || layer["text"] != "Label" || layer["componentScale"] != factor {
			continue
		}
		glyphs, ok := layer["derivedTextGlyphs"].([]map[string]any)
		if !ok || len(glyphs) != 5 {
			continue
		}
		// The saved second glyph starts at 7.4375 in the source component. JS applies
		// the placement factor before serializing the glyph's position into the scene.
		if glyphs[1]["x"] != 7.4375*factor || glyphs[1]["y"] != float64(float32(14.774))*factor {
			t.Fatalf("saved glyph position got (%v,%v), expected (%v,%v)", glyphs[1]["x"], glyphs[1]["y"], 7.4375*factor, float64(float32(14.774))*factor)
		}
		layout, _ := layer["derivedLayout"].(map[string]any)
		if layout["width"] != 35*factor || layout["height"] != 20*factor {
			t.Fatalf("saved text box: %v", layout)
		}
		labels++
	}
	if labels < 2 {
		t.Fatalf("found %d placed source labels", labels)
	}
}

func TestNuxtPlacedEffectsAndPixelLineHeight(t *testing.T) {
	doc := openSceneFixture(t, "nuxtui.fig")
	table := projectFixtureOccurrences(t, doc, figcodec.ID{Session: 4170, Local: 46480})
	factor := float64(float32(0.4671633243560791))
	found := false
	for _, layer := range table.nodes {
		if layer["componentId"] != "1717:8810" || layer["componentScale"] != factor {
			continue
		}
		effects, _ := layer["effects"].([]map[string]any)
		if len(effects) != 2 {
			t.Fatalf("placed DropdownMenu shadows: %v", effects)
		}
		for i, base := range [][3]float64{{6, 4, -2}, {15, 10, -3}} {
			offset, _ := effects[i]["offset"].(map[string]any)
			if effects[i]["radius"] != base[0]*factor || offset["y"] != base[1]*factor || effects[i]["spread"] != base[2]*factor {
				t.Fatalf("placed shadow %d: %v", i, effects[i])
			}
		}
		found = true
	}
	if !found {
		t.Fatal("missing scaled DropdownMenu from the original Table")
	}
	sidebar := projectFixtureOccurrences(t, doc, figcodec.ID{Session: 3984, Local: 274116})
	factor = float64(float32(0.8333333134651184))
	found = false
	for _, layer := range sidebar.nodes {
		if layer["componentId"] != "1706:43809" || layer["text"] != "Label" || layer["componentScale"] != factor {
			continue
		}
		raw, err := json.Marshal(layer["lineHeight"], preparedJSONOptions)
		var length struct {
			Unit  string  `json:"unit"`
			Value float64 `json:"value"`
		}
		if err != nil || json.Unmarshal(raw, &length) != nil || length.Unit != "PIXELS" || length.Value != 20*factor {
			t.Fatalf("placed sidebar line height: %s, expected %v: %v", raw, 20*factor, err)
		}
		found = true
	}
	if !found {
		t.Fatal("missing scaled SelectMenu label from the original DashboardSidebar")
	}
}

func TestNuxtScaledEffectOwnersKeepPlacedValuesAndClaims(t *testing.T) {
	doc := openSceneFixture(t, "nuxtui.fig")
	accordion, toast, menu := figcodec.ID{Session: 4170, Local: 46457}, figcodec.ID{Session: 4170, Local: 46474}, figcodec.ID{Session: 4170, Local: 46461}
	p := projectFixtureOccurrences(t, doc, accordion, toast, menu)
	for id, want := range map[figcodec.ID][2]float32{accordion: {1.8250000476837158, 2.7375001907348633}, toast: {4.387111663818359, 10.967780113220215}} {
		n := p.nodes[id]
		check := func(name string, raw any) {
			t.Helper()
			rows, _ := raw.([]map[string]any)
			if len(rows) != 2 || rows[0]["radius"] != want[0] || rows[1]["radius"] != want[1] {
				t.Fatalf("%s %s: %v", id, name, raw)
			}
		}
		check("physical", n["effects"])
		claims := n["instanceOverrides"].(map[string]any)["self"].(map[string]any)["entries"].([]preparedEntry)
		found := false
		for _, e := range claims {
			if e[0] == "effects" {
				check("root claim", e[1])
				found = true
			}
		}
		if !found {
			t.Fatal("missing root effect claim")
		}
	}
	children, err := preparedChildIDs(p.nodes[menu])
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range children {
		n := p.nodes[id]
		if n["componentId"] == "1717:8810" {
			rows, _ := n["effects"].([]map[string]any)
			if len(rows) != 2 || rows[0]["radius"] != 4.14628529548645 || rows[1]["radius"] != 10.365713238716125 {
				t.Fatalf("rounded inherited shadows: %v", rows)
			}
			return
		}
	}
	t.Fatal("missing source DropdownMenu")
}
