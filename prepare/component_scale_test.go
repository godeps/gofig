package prepare

import (
	"maps"
	"testing"

	figcodec "github.com/godeps/gofig/codec"
)

func TestScaleInstanceCopiesStylesAndLeavesSavedGeometryInPlacedSpace(t *testing.T) {
	style := map[string]any{
		"fontSize":      float32(12),
		"lineHeight":    map[string]any{"unit": "PIXELS", "value": float32(16)},
		"letterSpacing": map[string]any{"unit": "PERCENT", "value": float32(10)},
	}
	base := map[string]any{"styleRuns": []map[string]any{{"start": 0, "length": 2, "style": style}}}
	placed := maps.Clone(base)
	scalePlacedMetrics(placed, 1.5)
	styles := placed["styleRuns"].([]map[string]any)[0]["style"].(map[string]any)
	if style["fontSize"] != float32(12) || styles["fontSize"] != float64(18) ||
		styles["lineHeight"].(map[string]any)["value"] != float64(24) ||
		styles["letterSpacing"].(map[string]any)["value"] != float32(10) {
		t.Fatalf("实例文字没有按单位缩放或改动了源样式: %+v / %+v", styles, style)
	}
	node := figcodec.Node{Width: 20, Height: 10, Transform: [6]float32{1, 0, 4, 0, 1, 8}}
	node = figcodec.ScaleInstancePlacement(node, 1.5)
	edit := scaleComponentEdit(figcodec.InstanceEdit{Size: &[2]float32{18, 9}}, 1.5)
	derived := figcodec.InstanceEdit{Size: &[2]float32{28, 15}, Transform: &[6]float32{1, 0, 5, 0, 1, 12}}
	scene := &sceneProjection{}
	if _, err := scene.projectInstanceEdit(t.Context(), placed, node, figcodec.ID{}, edit, derived, false, 1); err != nil {
		t.Fatal(err)
	}
	if *edit.Size != [2]float32{27, 13.5} || placed["width"] != float64(28) || placed["height"] != float64(15) ||
		placed["x"] != float64(5) || placed["y"] != float64(12) {
		t.Fatalf("派生尺寸或位置被重复缩放: %+v", placed)
	}
}

func TestScaledComponentBorderWeights(t *testing.T) {
	base := map[string]any{"borderBottomWeight": float32(1), "borderTopWeight": float32(.7), "borderRightWeight": float64(0)}
	placed := maps.Clone(base)
	factor := float32(.5479167)
	scalePlacedMetrics(placed, float64(factor))
	if placed["borderBottomWeight"] != float64(factor) || placed["borderTopWeight"] != float64(float32(.7))*float64(factor) ||
		placed["borderRightWeight"] != float64(0) || placed["borderLeftWeight"] != nil || base["borderBottomWeight"] != float32(1) {
		t.Fatalf("scaled independent weights: %v; source: %v", placed, base)
	}
	scalePlacedMetrics(placed, .5)
	if placed["borderTopWeight"] != float64(float32(.7))*float64(factor)*.5 {
		t.Fatalf("nested border scale lost precision: %v", placed)
	}
}
