//go:build gofig_native && cgo

package preview

import (
	"image"
	"image/color"
	"reflect"
	"testing"

	figcodec "github.com/godeps/gofig/codec"
	"github.com/godeps/gofig/prepare"
)

func TestNativeWireFallbackDrawsLikeRectangleAndVectorControls(t *testing.T) {
	red, blue := occurrenceTestPaint(1, 0, 0, 1), occurrenceTestPaint(0, 0, 1, 1)
	vectorData := map[string]any{
		"vectorNetworkBlob": uint32(0),
		"normalizedSize":    map[string]any{"x": float32(20), "y": float32(10)},
	}
	geometry := []any{map[string]any{
		"commandsBlob": uint32(1), "styleID": uint32(0), "windingRule": "NONZERO",
	}}
	doc := occurrenceTestDocument(t, []any{
		map[string]any{"bytes": make([]byte, 12)}, occurrenceTestRectBlob(0, 0, 20, 10),
	},
		occurrenceTestLayer(2, 1, "RECTANGLE", 0, 0, 20, 10, map[string]any{"fillPaints": red}),
		occurrenceTestLayer(3, 1, "CODE_BLOCK", 30, 0, 20, 10, map[string]any{
			"codeBlockLanguage": "GO", "codeBlockTheme": "DRACULA",
			"textData": map[string]any{"characters": "fmt.Println()"}, "fillPaints": red,
		}),
		occurrenceTestLayer(4, 1, "SLICE", 60, 0, 20, 10, map[string]any{"fillPaints": red}),
		occurrenceTestLayer(5, 1, "BRUSH", 90, 0, 20, 10, map[string]any{
			"brushType": "STRETCH", "fillPaints": red,
		}),
		occurrenceTestLayer(6, 1, "VECTOR", 120, 0, 20, 10, map[string]any{
			"vectorData": vectorData, "fillGeometry": geometry, "fillPaints": blue,
		}),
		occurrenceTestLayer(7, 1, "BRUSH", 150, 0, 20, 10, map[string]any{
			"brushType": "STRETCH", "vectorData": vectorData, "fillGeometry": geometry, "fillPaints": blue,
		}),
	)
	if err := prepare.CheckCompatibility(t.Context(), doc); err != nil {
		t.Fatalf("wire fallback 原生门禁失败: %v", err)
	}
	frame := func(local uint32, x float32) []any {
		t.Helper()
		result, err := Frame(t.Context(), doc, figcodec.ID{Local: local}, Viewport{
			Bounds: figcodec.Bounds{X: x, Width: 20, Height: 10}, Width: 20, Height: 10,
		})
		if err != nil {
			t.Fatal(err)
		}
		draws := make([]any, len(result.Draws))
		for index, draw := range result.Draws {
			draws[index] = draw
		}
		return draws
	}
	rectangle := frame(2, 0)
	for local, x := range map[uint32]float32{3: 30, 4: 60, 5: 90} {
		if got := frame(local, x); !reflect.DeepEqual(got, rectangle) {
			t.Errorf("fallback 0:%d 的绘制与矩形不同: %#v / %#v", local, got, rectangle)
		}
	}
	vector := frame(6, 120)
	if got := frame(7, 150); !reflect.DeepEqual(got, vector) {
		t.Errorf("公开 BRUSH 的绘制与 VECTOR 不同: %#v / %#v", got, vector)
	}

	renderer := cornerTestRenderer(t)
	view := Viewport{Bounds: figcodec.Bounds{Width: 170, Height: 10}, Width: 170, Height: 10}
	for local, point := range map[uint32]image.Point{
		2: {X: 10, Y: 5}, 3: {X: 40, Y: 5}, 4: {X: 70, Y: 5}, 5: {X: 100, Y: 5},
		6: {X: 130, Y: 5}, 7: {X: 160, Y: 5},
	} {
		bitmap := occurrenceTestRaster(t, renderer, doc, view, local)
		pixel := color.RGBAModel.Convert(bitmap.At(point.X, point.Y)).(color.RGBA)
		if local <= 5 && (pixel.R != 255 || pixel.G != 0 || pixel.B != 0 || pixel.A != 255) {
			t.Errorf("矩形 fallback 0:%d 中心像素为 %v", local, pixel)
		}
		if local >= 6 && (pixel.R != 0 || pixel.G != 0 || pixel.B != 255 || pixel.A != 255) {
			t.Errorf("矢量 fallback 0:%d 中心像素为 %v", local, pixel)
		}
	}
}
