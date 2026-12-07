package prepare

import (
	"maps"
	"testing"

	figcodec "github.com/godeps/gofig/codec"
)

func TestNuxtPlacedVectorsScaleOnceFromTheNormalizedBlob(t *testing.T) {
	doc := openSceneFixture(t, "nuxtui.fig")
	triangle := figcodec.ID{Session: 1705, Local: 15478}
	symbol := figcodec.ID{Session: 1701, Local: 62095}
	scene := projectFixtureOccurrences(t, doc, triangle, symbol)
	var vertices, tangents bool
	for _, layer := range scene.nodes {
		network, _ := layer["vectorNetwork"].(map[string]any)
		switch layer["parentId"] {
		case triangle.String():
			if layer["componentId"] != "1700:35813" {
				continue
			}
			point := network["vertices"].([]figcodec.VectorVertex)[1]
			if point.X != 3.5000003814697265 || point.Y != 7.875000476837158 {
				t.Errorf("placed triangle vertex: %+v", point.VectorPoint)
			}
			vertices = true
		case symbol.String():
			if layer["componentId"] != "1700:37715" {
				continue
			}
			point := network["segments"].([]figcodec.VectorSegment)[4].TangentStart
			if point.X != -0.7557642681639295 || point.Y != -0.5992615222930908 {
				t.Errorf("placed symbol tangent: %+v", point)
			}
			tangents = true
		}
	}
	// An inner override can supply a different network. Its archived geometry remains the
	// source of each later placement even when the main layer has a different topology.
	altID := figcodec.ID{Session: 1700, Local: 37715}
	alt, err := doc.VectorNetwork(t.Context(), altID)
	if err != nil || alt == nil {
		t.Fatalf("missing saved vector source: %v", err)
	}
	raw := alt.CoordinateSource()
	node, _ := doc.Node(altID)
	staged := stagePlacement(materializedPlacement{node: node, savedNetwork: &raw})
	var codec templateStageCodec
	encoded, err := codec.encode(occurrenceTemplate{Layer: map[string]any{}, Placement: &staged})
	if err != nil {
		t.Fatal(err)
	}
	restored, err := codec.decode(encoded)
	if err != nil {
		t.Fatal(err)
	}
	placement, err := restored.Placement.restore(doc)
	if err != nil || placement.savedNetwork == nil {
		t.Fatalf("staged saved vector source: %v", err)
	}
	original, err := scene.projectNode(t.Context(), node, false)
	if err != nil {
		t.Fatal(err)
	}
	layer := maps.Clone(original)
	before := [2]float64{float64(node.Width), float64(node.Height)}
	after := [2]float64{16.250017166137695, 16.25}
	if err := scene.placeOccurrenceNetwork(t.Context(), layer, figcodec.ID{Session: 1700, Local: 35813}, placement.savedNetwork, before, after, nil); err != nil {
		t.Fatal(err)
	}
	point := layer["vectorNetwork"].(map[string]any)["segments"].([]figcodec.VectorSegment)[4].TangentStart
	if point.X != -0.7557642681639295 || point.Y != -0.5992615222930908 {
		t.Fatalf("nested saved network used another blob: %+v", point)
	}
	if !vertices || !tangents {
		t.Fatalf("missing real vector evidence %t %t", vertices, tangents)
	}
}
