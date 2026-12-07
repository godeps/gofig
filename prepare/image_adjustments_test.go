package prepare

import (
	"encoding/json/v2"
	"testing"

	figcodec "github.com/godeps/gofig/codec"
)

func TestNuxtImageAdjustmentJSONKeepsOnlyActiveControls(t *testing.T) {
	doc := openSceneFixture(t, "nuxtui.fig")
	paints, err := doc.Fills(t.Context(), figcodec.ID{Session: 3576, Local: 7915})
	if err != nil || len(paints) != 1 || !paints[0].ImageAdjustments.Grayscale() {
		t.Fatalf("expected the authored grayscale preview image, got %v, %v", paints, err)
	}
	scene := &sceneProjection{}
	projected, err := scene.projectPaints(paints)
	if err != nil {
		t.Fatal(err)
	}
	got, err := json.Marshal(projected[0]["imageAdjustments"], preparedJSONOptions)
	if err != nil || string(got) != `{"vibrance":-1}` {
		t.Fatalf("expected only the saved nonzero adjustment, got %s, %v", got, err)
	}

	paints[0].ImageAdjustments = figcodec.ImageAdjustments{}
	paints[0].ImageFilter = false
	projected, err = scene.projectPaints(paints)
	if err != nil {
		t.Fatal(err)
	}
	if _, exists := projected[0]["imageAdjustments"]; exists {
		t.Fatal("added adjustment controls to an unfiltered image")
	}
}
