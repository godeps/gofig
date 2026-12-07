package prepare

import (
	figcodec "github.com/godeps/gofig/codec"
	"testing"
)

func TestNuxtStyleClearKeepsEarlierPaintOwnership(t *testing.T) {
	doc := openSceneFixture(t, "nuxtui.fig")
	stroke, fill := figcodec.ID{Session: 862, Local: 3290}, figcodec.ID{Session: 236, Local: 10353}
	p := projectFixtureOccurrences(t, doc, stroke, fill)
	for _, tc := range []struct {
		owner         figcodec.ID
		source, field string
	}{{stroke, "236:12051", "strokes"}, {fill, "233:18501", "fills"}} {
		root := p.nodes[tc.owner]
		desc := root["instanceOverrides"].(map[string]any)["descendants"].(map[string]any)["entries"].([]preparedEntry)
		var found bool
		for _, target := range desc {
			id, err := figcodec.ParseID(target[0].(string))
			if err != nil {
				t.Fatal(err)
			}
			n := p.nodes[id]
			if n["componentId"] != tc.source {
				continue
			}
			claims := map[string]any{}
			for _, v := range target[1].(map[string]any)["entries"].([]preparedEntry) {
				claims[v[0].(string)] = v[1]
			}
			arr, ok := claims[tc.field].([]map[string]any)
			if !ok {
				t.Errorf("%s missing %s in %v", tc.owner, tc.field, claims)
				continue
			}
			if tc.field == "strokes" {
				if len(arr) != 0 {
					t.Errorf("%s strokes %v", id, arr)
				}
			} else {
				vars, _ := n["boundVariables"].(map[string]string)
				if len(arr) != 1 || arr[0]["color"].(map[string]float64)["r"] != 0.0941176488995552 || vars["fills/0/color"] != "" || claims["boundVariables/fills/0/color"] != "236:9896" || claims["boundVariables"] != true {
					t.Errorf("%s retained claims %v, effective bindings %v", id, claims, vars)
				}
			}
			found = true
		}
		if !found {
			t.Errorf("%s missing target %s paint claim", tc.owner, tc.source)
		}
	}
}
