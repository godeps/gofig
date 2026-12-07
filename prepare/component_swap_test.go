package prepare

import (
	"reflect"
	"testing"

	figcodec "github.com/godeps/gofig/codec"
)

// Nuxt's placed icons have no constraints of their own. Each swap must use the
// new icon's stored constraints and relaunch commands, including empty defaults.
func TestNuxtIconReplacementRootFields(t *testing.T) {
	doc := openSceneFixture(t, "nuxtui.fig")
	roots := []figcodec.ID{{Session: 4040, Local: 918941}, {Session: 3724, Local: 8862}}
	scene := projectFixtureOccurrences(t, doc, roots...)
	for i, want := range []struct {
		component string
		commands  []string
	}{
		{"3701:164880", []string{"replace", "code"}},
		{"1945:18760", nil},
	} {
		pending := []figcodec.ID{roots[i]}
		found := 0
		for len(pending) > 0 {
			id := pending[len(pending)-1]
			pending = pending[:len(pending)-1]
			layer := scene.nodes[id]
			if layer["componentId"] == want.component && layer["type"] == "INSTANCE" {
				found++
				for _, key := range []string{"horizontalConstraint", "verticalConstraint"} {
					value := layer[key]
					if value == nil {
						value = scene.defaults["INSTANCE"][key]
					}
					if value != "MIN" {
						t.Errorf("%s %s %v", id, key, value)
					}
				}
				relaunch, _ := layer["pluginRelaunchData"].([]map[string]any)
				if len(relaunch) != len(want.commands) {
					t.Errorf("%s commands %v", id, relaunch)
				} else {
					for j, cmd := range want.commands {
						if relaunch[j]["command"] != cmd {
							t.Errorf("%s commands %v", id, relaunch)
						}
					}
				}
			}
			children, err := preparedChildIDs(layer)
			if err != nil {
				t.Fatal(err)
			}
			pending = append(pending, children...)
		}
		if found == 0 {
			t.Fatalf("no instance of %s under %s", want.component, roots[i])
		}
	}
}

func TestNuxtInputNumberRetainsPlacedWeightOnReplacementStrokePaint(t *testing.T) {
	doc := openSceneFixture(t, "nuxtui.fig")
	physical := figcodec.ID{Session: 3540, Local: 237228}
	source := figcodec.ID{Session: 2086, Local: 6019}
	master := figcodec.ID{Session: 1701, Local: 64480}
	scene := projectFixtureOccurrences(t, doc, physical)
	children, err := preparedChildIDs(scene.nodes[physical])
	if err != nil || len(children) != 4 {
		t.Fatalf("unexpected InputNumber children: %v, %v", children, err)
	}
	placed := scene.nodes[children[3]]
	paints, _ := placed["strokes"].([]map[string]any)
	if placed["componentId"] != master.String() || placed["strokeWeight"] != float64(1) || len(paints) != 1 || paints[0]["weight"] != float64(1) {
		t.Fatalf("placed button has weight %v, strokes %v", placed["strokeWeight"], paints)
	}
	bindings, _ := placed["boundVariables"].(map[string]string)
	if bindings["strokes/0/color"] != "1858:68646" {
		t.Fatalf("replacement paint lost its source variable: %v", bindings)
	}
	masterPaints := scene.nodes[master]["strokes"].([]map[string]any)
	if len(masterPaints) != 1 || masterPaints[0]["weight"] != float64(2) ||
		scene.nodes[master]["strokeWeight"] != float64(2) || !reflect.DeepEqual(paints[0]["color"], masterPaints[0]["color"]) {
		t.Fatalf("master stroke changed: %v", masterPaints)
	}
	prevPaints := scene.nodes[source]["strokes"].([]map[string]any)
	if scene.nodes[source]["componentId"] != "1701:64192" || scene.nodes[source]["strokeWeight"] != float64(1) || len(prevPaints) != 0 {
		t.Fatalf("unchanged button placement gained paint: %v", prevPaints)
	}
}
