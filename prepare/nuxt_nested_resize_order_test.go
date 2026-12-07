package prepare

import (
	figcodec "github.com/godeps/gofig/codec"
	"testing"
)

func TestNuxtNavigationGearUsesNestedConstraintOrder(t *testing.T) {
	doc := openSceneFixture(t, "nuxtui.fig")
	owner := figcodec.ID{Session: 4170, Local: 46468}
	p := projectFixtureOccurrences(t, doc, owner)
	matched := 0
	for _, n := range p.nodes {
		if n["componentId"] != "4332:19042" || n["componentScale"] != 0.5028735478033965 {
			continue
		}
		matched++
		network := n["vectorNetwork"].(map[string]any)
		first := network["segments"].([]figcodec.VectorSegment)[0]
		if first.TangentStart.X != 1.066962922024549 || first.TangentStart.Y != -1.786565774583112e-15 || first.TangentEnd.X != -0.7544566708039587 || first.TangentEnd.Y != 0.7544566708039587 {
			t.Errorf("gear curve no longer follows its placed size: %+v", first)
		}
		if n["width"] != 10.057471195856731 || n["height"] != 10.057471195856731 {
			t.Errorf("scaled gear size: %v × %v", n["width"], n["height"])
		}
	}
	if matched != 1 {
		t.Fatalf("expected one placed gear, got %d", matched)
	}
}
