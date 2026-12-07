package prepare

import (
	"testing"

	figcodec "github.com/godeps/gofig/codec"
)

func TestNuxtNestedStrokeWidthsRetainPlacedPrecision(t *testing.T) {
	doc := openSceneFixture(t, "nuxtui.fig")
	tree := figcodec.ID{Session: 4040, Local: 158221}
	pencil := figcodec.ID{Session: 850, Local: 89481}
	scene := projectFixtureOccurrences(t, doc, tree, pencil)
	for _, tc := range []struct {
		root      figcodec.ID
		component string
		want      float64
		claim     bool
	}{
		{tree, "1983:13618", 1.9999999761581364, true},
		{tree, "1983:13394", 2.000000031789142, true},
		{pencil, "236:11936", 1.5000001788139343, false},
	} {
		checked := false
		pending := []figcodec.ID{tc.root}
		for len(pending) > 0 {
			id := pending[len(pending)-1]
			pending = pending[:len(pending)-1]
			layer := scene.nodes[id]
			children, err := preparedChildIDs(layer)
			if err != nil {
				t.Fatal(err)
			}
			pending = append(pending, children...)
			if layer["componentId"] != tc.component {
				continue
			}
			checked = true
			paints, _ := layer["strokes"].([]map[string]any)
			if layer["strokeWeight"] != tc.want || len(paints) != 1 || paints[0]["weight"] != tc.want {
				t.Errorf("%s layer weight %v, paint weight %v; expected %.17g", tc.component, layer["strokeWeight"], paints, tc.want)
			}
			if !tc.claim {
				continue
			}
			parent, err := figcodec.ParseID(layer["parentId"].(string))
			if err != nil {
				t.Fatal(err)
			}
			owner := scene.nodes[parent]["instanceOverrides"].(map[string]any)
			declared := false
			for _, entry := range owner["descendants"].(map[string]any)["entries"].([]preparedEntry) {
				if entry[0] != id.String() {
					continue
				}
				for _, field := range entry[1].(map[string]any)["entries"].([]preparedEntry) {
					if field[0] == "strokeWeight" {
						declared = true
						if field[1] != tc.want {
							t.Errorf("%s owned width %v, expected %.17g", tc.component, field[1], tc.want)
						}
					}
				}
			}
			if !declared {
				t.Fatalf("missing nested stroke declaration for %s", tc.component)
			}
		}
		if !checked {
			t.Fatalf("missing placed icon %s under %s", tc.component, tc.root)
		}
	}
}

func TestScaledStrokeClaimKeepsNativeGeometryPrecision(t *testing.T) {
	source, scale := float32(2.4000000953674316), float32(0.8333333134651184)
	node := figcodec.Node{Kind: "RECTANGLE", StrokeWeight: 1}
	edit := scaleComponentEdit(figcodec.InstanceEdit{StrokeWeight: &source}, scale)
	nativeWeight := float64(edit.ApplyAppearance(node, 1).StrokeWeight)
	reviewWeight := float64(source) * float64(scale)
	if nativeWeight == reviewWeight {
		t.Fatal("test widths must exercise the native rounding boundary")
	}
	for _, tc := range []struct {
		native bool
		want   float64
	}{{false, reviewWeight}, {true, nativeWeight}} {
		scene := sceneProjection{nativeOnly: tc.native}
		layer := map[string]any{"strokeWeight": float64(1), "strokes": []map[string]any{{"weight": float64(1)}}}
		claims, err := scene.projectPlacedInstanceEdit(t.Context(), layer, node, figcodec.ID{}, edit, figcodec.InstanceEdit{}, false, scale, placedInstanceLengths{stroke: &source, factor: float64(scale)})
		if err != nil {
			t.Fatal(err)
		}
		if got := layer["strokes"].([]map[string]any)[0]["weight"]; got != tc.want || layer["strokeWeight"] != tc.want {
			t.Fatalf("native %t: weight %v / %v, expected %.17g", tc.native, layer["strokeWeight"], got, tc.want)
		}
		if len(claims) != 1 || claims[0] != (preparedEntry{"strokeWeight", tc.want}) {
			t.Fatalf("native %t: wrong owned claim %v", tc.native, claims)
		}
	}
}
