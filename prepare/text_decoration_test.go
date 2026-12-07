package prepare

import (
	"errors"
	"testing"

	figcodec "github.com/godeps/gofig/codec"
)

func TestPrepareNodeAndRangeDecorationsKeepIndependentAppearance(t *testing.T) {
	length := func(value float32) map[string]any { return map[string]any{"units": "PIXELS", "value": value} }
	override := map[string]any{"styleID": uint32(1), "textDecorationStyle": "DOTTED",
		"textDecorationThickness": length(4), "textUnderlineOffset": length(5),
		"textDecorationFillPaints": wireFallbackPaint(0, 1, 0), "textDecorationSkipInk": true}
	record := wireFallbackLayer(2, 1, "TEXT", 0, map[string]any{
		"fontName": map[string]any{"family": "Inter", "style": "Regular", "postscript": "Inter-Regular"}, "fontSize": float32(18),
		"textDecoration": "UNDERLINE", "textDecorationStyle": "WAVY", "textDecorationSkipInk": false,
		"textDecorationThickness": length(2), "textUnderlineOffset": length(3),
		"textDecorationFillPaints": wireFallbackPaint(1, 0, 0),
		"textData":                 map[string]any{"characters": "AB", "characterStyleIDs": []any{uint32(1), uint32(0)}, "styleOverrideTable": []any{override}},
	})
	open := func() *figcodec.Document {
		return documentWithIdentityRecords(t, []any{map[string]any{"guid": wireFallbackGUID(0), "phase": "CREATED", "type": "DOCUMENT"}, wireFallbackLayer(1, 0, "CANVAS", 0, nil), record})
	}
	scene, err := project(t.Context(), open())
	if err != nil {
		t.Fatal(err)
	}
	layer := scene.nodes[figcodec.ID{Local: 2}]
	want := func(source map[string]any, style string, thickness, offset float32, skip bool, red bool) {
		t.Helper()
		if source["textDecorationStyle"] != style || source["textDecorationThickness"] != thickness || source["textUnderlineOffset"] != offset || source["textDecorationSkipInk"] != skip {
			t.Fatalf("装饰字段不同: %v", source)
		}
		fills, _ := source["textDecorationFills"].([]map[string]any)
		if len(fills) != 1 {
			t.Fatal("缺少装饰颜色", fills)
		}
		col := fills[0]["color"].(map[string]float64)
		if red && col["r"] != float64(1) || !red && col["g"] != float64(1) {
			t.Fatal("错误的装饰颜色", col)
		}
	}
	want(layer, "WAVY", 2, 3, false, true)
	ranges := layer["styleRuns"].([]map[string]any)
	if len(ranges) != 1 {
		t.Fatalf("字符区间 %v", ranges)
	}
	want(ranges[0]["style"].(map[string]any), "DOTTED", 4, 5, true, false)
	if err := CheckCompatibility(t.Context(), open()); err != nil {
		t.Fatal("原生拒绝已实现的图层/分段装饰", err)
	}
	record["textDecorationThickness"] = map[string]any{"units": "PERCENT", "value": float32(25)}
	if err := CheckCompatibility(t.Context(), open()); !errors.Is(err, ErrUnsupported) {
		t.Fatal("原生未拒绝暂不支持的装饰厚度单位", err)
	}
}
