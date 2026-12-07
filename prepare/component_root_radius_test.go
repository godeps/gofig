package prepare

import (
	"slices"
	"testing"

	figcodec "github.com/godeps/gofig/codec"
)

func TestScaledRootCornerOverridesUseIndividualPlacedValues(t *testing.T) {
	var scene sceneProjection
	layer := map[string]any{}
	zero, uniform, right := float32(0), float32(5.991342), float32(5.7183)
	placement := figcodec.Node{HasRadius: true, CornerRadii: [4]float32{7.1601734}, CornerRadiiSet: [4]bool{true}}
	edit := figcodec.InstanceEdit{CornerRadius: &uniform, CornerRadii: [4]*float32{&zero, &right}}
	factor := float64(float32(1.1950867))
	claims := scene.projectInstanceCorners(figcodec.ID{}, layer, edit, &placement, factor)
	want := []preparedEntry{{"cornerRadius", float64(0)}, {"topLeftRadius", float64(placement.CornerRadii[0])}, {"topRightRadius", float64(right) * factor}}
	if !slices.Equal(claims, want) || layer["bottomLeftRadius"] != float64(0) || layer["topRightRadius"] != float64(right)*factor {
		t.Fatalf("placed radius claims = %v, fields = %v", claims, layer)
	}
	placement.HasRadius = false
	claims = scene.projectInstanceCorners(figcodec.ID{}, layer, figcodec.InstanceEdit{CornerRadius: &uniform}, &placement, factor)
	if !slices.Equal(claims, []preparedEntry{{"cornerRadius", float64(uniform) * factor}}) || layer["bottomRightRadius"] != float64(uniform)*factor {
		t.Fatalf("unsaved radius was not scaled in scene space: %v, %v", claims, layer)
	}
}

func TestNuxtWelcomeButtonRetainsPlacedCornerRadii(t *testing.T) {
	doc := openSceneFixture(t, "nuxtui.fig")
	id := figcodec.ID{Session: 4170, Local: 46465}
	scene := projectFixtureOccurrences(t, doc, id)
	layer := scene.nodes[id]
	node, _ := doc.Node(id)
	geometry, err := doc.InstanceGeometry(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	raw := geometry.Overrides[geometry.Definition.String()]
	self := layer["instanceOverrides"].(map[string]any)["self"].(map[string]any)["entries"].([]preparedEntry)
	for i, key := range sceneCorners {
		want := float64(node.CornerRadii[i])
		if !node.CornerRadiiSet[i] || want != 7.160173416137695 || raw.CornerRadii[i] == nil || float64(*raw.CornerRadii[i]) == want {
			t.Fatalf("fixture %s has placed value %v and component-space edit %v", key, want, raw.CornerRadii[i])
		}
		claimed := slices.ContainsFunc(self, func(entry preparedEntry) bool { return entry[0] == key && entry[1] == want })
		if layer[key] != want || !claimed {
			t.Errorf("%s = %v, claimed %t, want placed radius %v in both", key, layer[key], claimed, want)
		}
	}
}
