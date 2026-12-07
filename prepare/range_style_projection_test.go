package prepare

import (
	"testing"

	figcodec "github.com/godeps/gofig/codec"
)

func TestRangeStyleReferencesFollowThePlacedLayerStyle(t *testing.T) {
	layer := map[string]any{"textStyleId": "1:2", "fillStyleId": "3:4"}
	runs := []map[string]any{
		{"style": map[string]any{"textStyleId": "1:2", "fillStyleId": "3:4", "hyperlink": "link"}},
		{"style": map[string]any{"textStyleId": "1:2"}},
		{"style": map[string]any{"textStyleId": nil}},
	}
	placed := placedTextRuns(layer, runs)
	if len(placed) != 2 || len(placed[0]["style"].(map[string]any)) != 1 || placed[0]["style"].(map[string]any)["hyperlink"] != "link" {
		t.Fatalf("matching styles should leave only the link: %#v", placed)
	}
	if value, present := placed[1]["style"].(map[string]any)["textStyleId"]; !present || value != nil {
		t.Fatal("an explicit clear on a styled layer must survive")
	}
	layer["textStyleId"] = "5:6"
	placed = placedTextRuns(layer, runs)
	if len(placed) != 3 || placed[0]["style"].(map[string]any)["textStyleId"] != "1:2" || runs[0]["style"].(map[string]any)["fillStyleId"] != "3:4" {
		t.Fatalf("reusing the same template must retain the original range references: %#v", placed)
	}
}

func TestNuxtRangeLinksRetainOnlyTheirOwnTextStyle(t *testing.T) {
	doc := openSceneFixture(t, "nuxtui.fig")
	cases := []struct {
		root              figcodec.ID
		text, link, style string
	}{
		{figcodec.ID{Session: 3766, Local: 258353}, "Learn more about Swap style and component librairies", "https://help.figma.com/hc/en-us/articles/4404856784663-Swap-style-and-component-libraries", "3825:35976"},
		{figcodec.ID{Session: 4005, Local: 7886}, "ColorModeSelect", "3578:5630", ""},
		{figcodec.ID{Session: 4005, Local: 7953}, "ContentSearch", "3660:11763", ""},
	}
	for _, tc := range cases {
		scene := projectFixtureOccurrences(t, doc, tc.root)
		found := false
		for _, node := range scene.nodes {
			if node["text"] != tc.text {
				continue
			}
			runs, _ := node["styleRuns"].([]map[string]any)
			if len(runs) != 1 {
				continue
			}
			full := make(map[string]any)
			completeNode(full, node, scene.defaults)
			style := full["styleRuns"].([]map[string]any)[0]["style"].(map[string]any)
			link, _ := style["hyperlink"].(map[string]string)
			if link["value"] != tc.link {
				continue
			}
			got, present := style["textStyleId"]
			if present != (tc.style != "") || present && got != tc.style {
				t.Errorf("root %s: layer style %v, range style %v, want %q", tc.root, full["textStyleId"], got, tc.style)
			}
			found = true
		}
		if !found {
			t.Errorf("root %s did not project its actual linked text %q", tc.root, tc.text)
		}
	}
}
