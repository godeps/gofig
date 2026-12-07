package prepare

import (
	figcodec "github.com/godeps/gofig/codec"
	"testing"
)

func TestNuxtWelcomeNestedRadiiAndStrokesUseTheOriginalPlacement(t *testing.T) {
	doc := openSceneFixture(t, "nuxtui.fig")
	menu, input := figcodec.ID{Session: 4170, Local: 46461}, figcodec.ID{Session: 4170, Local: 46428}
	p := projectFixtureOccurrences(t, doc, menu, input)
	pending := []figcodec.ID{menu}
	checked := make(map[string]int)
	for len(pending) > 0 {
		id := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		n := p.nodes[id]
		children, err := preparedChildIDs(n)
		if err != nil {
			t.Fatal(err)
		}
		pending = append(pending, children...)
		component, _ := n["componentId"].(string)
		switch component {
		case "4170:9137":
			want := 2.766395325755866
			for _, corner := range sceneCorners {
				if n[corner] != want {
					t.Errorf("%s %s %s = %v, expected %.17g", n["id"], component, corner, n[corner], want)
					break
				}
			}
		case "4332:14921":
			parent, err := figcodec.ParseID(n["parentId"].(string))
			if err != nil {
				t.Fatal(err)
			}
			grandparent, err := figcodec.ParseID(p.nodes[parent]["parentId"].(string))
			if err != nil {
				t.Fatal(err)
			}
			row := p.nodes[grandparent]
			if row["componentId"] != "1717:25130" {
				t.Fatalf("unexpected row %s: %v", grandparent, row["componentId"])
			}
			for _, corner := range sceneCorners {
				if row[corner] != 4.149592659116649 {
					t.Errorf("row %s %s = %v", grandparent, corner, row[corner])
					break
				}
			}
			want := 1.1517459703324278
			strokes, _ := n["strokes"].([]map[string]any)
			if n["strokeWeight"] != want || len(strokes) != 1 || strokes[0]["weight"] != want {
				t.Errorf("%s stroke = %v; painted %v", id, n["strokeWeight"], strokes)
			}
		default:
			continue
		}
		checked[component]++
	}
	for _, key := range []string{"4170:9137", "4332:14921"} {
		if checked[key] == 0 {
			t.Fatalf("missing %s", key)
		}
	}
	n := p.nodes[input]
	if n["borderBottomWeight"] != 0.5875000357627869 {
		t.Errorf("physical bottom edge for %s = %v", input, n["borderBottomWeight"])
	}
}
