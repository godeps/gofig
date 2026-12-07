package prepare

import (
	"testing"

	figcodec "github.com/godeps/gofig/codec"
)

func TestNativeCompatibilityAllowsSourceSizing(t *testing.T) {
	ctx := t.Context()
	doc, err := figcodec.NewDocument(ctx, "尺寸")
	if err != nil {
		t.Fatal(err)
	}
	id, err := doc.AddLayer(ctx, figcodec.LayerSpec{
		Parent: doc.Pages()[0], Kind: "RECTANGLE", Bounds: figcodec.Bounds{Width: 90, Height: 40},
	})
	if err != nil {
		t.Fatal(err)
	}
	minWidth, maxHeight := float32(20), float32(0)
	if err := doc.SetSizeLimits(ctx, id, figcodec.SizeLimits{MinWidth: &minWidth, MaxHeight: &maxHeight}); err != nil {
		t.Fatal(err)
	}
	if err := doc.SetTargetAspectRatio(ctx, id, &figcodec.AspectRatioTarget{X: 9, Y: 4}); err != nil {
		t.Fatal(err)
	}
	scene, err := projectScene(ctx, doc, nil, true, false)
	if err != nil {
		t.Fatal(err)
	}
	layer := scene.nodes[id]
	ratio, _ := layer["targetAspectRatio"].(map[string]float32)
	if layer["minWidth"] != float32(20) || layer["minHeight"] != nil ||
		layer["maxWidth"] != nil || layer["maxHeight"] != float32(0) || ratio["x"] != 9 || ratio["y"] != 4 {
		t.Fatalf("Go 准备包不能表达各轴独立的源尺寸约束: %+v", layer)
	}
}
