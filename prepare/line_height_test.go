package prepare

import (
	"encoding/json/v2"
	"testing"

	figcodec "github.com/godeps/gofig/codec"
)

func TestPreparedLineHeightFollowsOnlyAnUnstyledShorterFirstLine(t *testing.T) {
	layer := map[string]any{"lineHeight": figcodec.TextLength{Unit: "PIXELS", Value: 20}}
	measured := func(value float32) map[string]any {
		return map[string]any{"baselines": []any{map[string]any{"firstCharacter": uint32(0), "endCharacter": uint32(4), "lineHeight": value}}}
	}
	expect := func(value float64) {
		t.Helper()
		got, err := json.Marshal(layer["lineHeight"], preparedJSONOptions)
		want, _ := json.Marshal(map[string]any{"value": value, "unit": "PIXELS"}, preparedJSONOptions)
		var actual, expected map[string]any
		if err != nil || json.Unmarshal(got, &actual) != nil || json.Unmarshal(want, &expected) != nil || len(actual) != 2 || actual["value"] != expected["value"] || actual["unit"] != "PIXELS" {
			t.Fatalf("unexpected line height %s (wanted %s): %v", got, want, err)
		}
	}
	run := map[string]any{"start": 4, "length": 2, "style": map[string]any{"lineHeight": nil}}
	layer["styleRuns"] = []map[string]any{run}
	applySavedFirstLineHeight(layer, measured(16))
	expect(16)
	applySavedFirstLineHeight(layer, measured(23))
	expect(20)
	run["start"] = 3
	applySavedFirstLineHeight(layer, measured(14))
	expect(20)
	run["start"] = 4
	applySavedFirstLineHeight(layer, measured(16))
	scalePlacedMetrics(layer, 1.5)
	expect(24)
	clearPreparedTextMetrics(layer)
	expect(30)
}

func TestNuxtPlacedButtonUsesItsSavedFirstLineHeight(t *testing.T) {
	doc := openSceneFixture(t, "nuxtui.fig")
	for _, tc := range []struct {
		root figcodec.ID
		want float64
	}{{figcodec.ID{Session: 3794, Local: 71812}, 16}, {figcodec.ID{Session: 3523, Local: 26960}, 20}} {
		p := projectFixtureOccurrences(t, doc, tc.root)
		found := false
		for _, n := range p.nodes {
			if n["componentId"] != "1701:65742" || n["text"] != "Read docs" {
				continue
			}
			id, err := figcodec.ParseID(n["id"].(string))
			if err != nil {
				t.Fatal(err)
			}
			for id != tc.root {
				owner := p.nodes[id]
				if owner == nil {
					break
				}
				parentID, _ := owner["parentId"].(string)
				parent, e := figcodec.ParseID(parentID)
				if e != nil {
					break
				}
				id = parent
			}
			if id != tc.root {
				continue
			}
			raw, err := json.Marshal(n["lineHeight"], preparedJSONOptions)
			var length struct {
				Value float64 `json:"value"`
				Unit  string  `json:"unit"`
			}
			if err != nil || json.Unmarshal(raw, &length) != nil || length.Value != tc.want || length.Unit != "PIXELS" {
				t.Errorf("root %s expected %v px, got %s", tc.root, tc.want, raw)
			}
			found = true
		}
		if !found {
			t.Fatalf("missing real documentation button in %s", tc.root)
		}
	}
}
