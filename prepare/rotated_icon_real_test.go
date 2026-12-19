package prepare

import (
	"math"
	"testing"

	figcodec "github.com/godeps/gofig/codec"
)

func TestNuxtScaledChevronKeepsItsRotationCenter(t *testing.T) {
	doc := openSceneFixture(t, "nuxtui.fig")
	root := figcodec.ID{Session: 1286, Local: 10736}
	scene := projectFixtureOccurrences(t, doc, root)
	// The source icon has a small rotation. Its 0.833333373 component scale is
	// undone by SCALE constraints when the parent goes back to its authored 20×20 box.
	var hits int
	for _, layer := range scene.nodes {
		if layer["componentId"] != "236:12051" || layer["componentScale"] != float64(float32(0.8333333730697632)) {
			continue
		}
		hits++
		if layer["x"] != 5.000000000000001 || layer["y"] != 6.999999999999999 {
			t.Errorf("source %v center %v,%v", layer["componentId"], layer["x"], layer["y"])
		}
	}
	// A rotated nested template must also survive the staged large-document path.
	raw, ok := doc.Node(figcodec.ID{Session: 236, Local: 12051})
	if !ok {
		t.Fatal("source missing")
	}
	original := [2]float64{5.000000000000001, 6.999999999999999}
	staged := stagePlacement(materializedPlacement{node: raw, affineOrigin: &original})
	var codec templateStageCodec
	encoded, err := codec.encode(occurrenceTemplate{Layer: map[string]any{"id": raw.ID.String()}, Placement: &staged})
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := codec.decode(encoded)
	if err != nil {
		t.Fatal(err)
	}
	restored, err := decoded.Placement.restore(doc)
	if err != nil || restored.affineOrigin == nil || *restored.affineOrigin != original {
		t.Fatalf("restored affine origin %v: %v", restored.affineOrigin, err)
	}
	if hits == 0 {
		t.Fatal("source icon not found")
	}
}

func TestRotatedTransformUsesThePlacedBoxAndAffineOrigin(t *testing.T) {
	layer := map[string]any{}
	node := figcodec.Node{
		Kind: "VECTOR", Width: 20, Height: 10,
		Transform: [6]float32{0, -1, 2, -1, 0, 6},
	}
	// Horizontal flip followed by a negative quarter turn. The integer codec box is
	// deliberately different from the inherited fractional box used for the pivot.
	projectSceneTransform(layer, node, [2]float64{2.75, 6.5}, [2]float64{20.5, 10.25})
	plain := map[string]any{}
	if err := projectPlacement(plain, node); err != nil {
		t.Fatal(err)
	}
	x, xok := layer["x"].(float64)
	y, yok := layer["y"].(float64)
	if layer["rotation"] != float64(-90) || layer["flipX"] != true || !xok || !yok || !(math.Abs(x+12.625) <= 1e-12 && math.Abs(y+8.875) <= 1e-12) {
		t.Fatalf("wrong mirrored pivot: %v", layer)
	}
	if layer["x"] == plain["x"] || layer["y"] == plain["y"] {
		t.Fatal("fractional geometry was lost")
	}
}
