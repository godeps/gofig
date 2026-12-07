package prepare

import (
	"context"
	"errors"
	"testing"

	figcodec "github.com/godeps/gofig/codec"
)

func TestBooleanProjectionKeepsSavedResultAndUnsupportedOperand(t *testing.T) {
	ctx := context.Background()
	doc, err := figcodec.NewDocument(ctx, "布尔运算")
	if err != nil {
		t.Fatal(err)
	}
	id, err := doc.AddLayer(ctx, figcodec.LayerSpec{Parent: doc.Pages()[0], Kind: "BOOLEAN_OPERATION", BooleanOperation: "XOR"})
	if err != nil {
		t.Fatal(err)
	}
	text, err := doc.AddLayer(ctx, figcodec.LayerSpec{
		Parent: id, Kind: "TEXT", Text: "A", FontFamily: "Inter", FontStyle: "Regular", FontSize: 12,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := doc.SetGeometry(ctx, text, figcodec.GeometryChange{Visible: new(false)}); err != nil {
		t.Fatal(err)
	}
	resolved, err := doc.ResolvedBooleanEdits(ctx)
	if err != nil {
		t.Fatal(err)
	}
	projection, err := project(ctx, resolved)
	if err != nil {
		t.Fatal(err)
	}
	layer := projection.nodes[id]
	if layer["booleanOperation"] != "EXCLUDE" || len(layer["fillGeometry"].([]map[string]any)) != 0 {
		t.Fatalf("准备场景丢失空布尔路径或 XOR 运算: %+v", layer)
	}
	if err := CheckCompatibility(ctx, doc); err != nil {
		t.Fatalf("隐藏操作数后的空布尔结果应通过门禁: %v", err)
	}
	if err := doc.SetGeometry(ctx, text, figcodec.GeometryChange{Visible: new(true)}); err != nil {
		t.Fatal(err)
	}
	if err := CheckCompatibility(ctx, doc); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("需要重算文字轮廓的布尔结果应触发门禁: %v", err)
	}
}

func TestBooleanProjectionAllowsCombinedResultStrokeWithoutCachedOutline(t *testing.T) {
	records := []any{
		map[string]any{"guid": wireFallbackGUID(0), "phase": "CREATED", "type": "DOCUMENT"},
		wireFallbackLayer(1, 0, "CANVAS", 0, nil),
		wireFallbackLayer(2, 1, "BOOLEAN_OPERATION", 0, map[string]any{
			"booleanOperation": "UNION",
			"fillGeometry": []any{
				map[string]any{"commandsBlob": uint32(0), "windingRule": "NONZERO"},
				map[string]any{"commandsBlob": uint32(1), "windingRule": "ODD", "styleID": uint32(7)},
			},
			"fillPaints":   wireFallbackPaint(1, 0, 0),
			"strokePaints": wireFallbackPaint(0, 0, 1),
			"strokeWeight": float32(3),
			"strokeAlign":  "INSIDE",
			"strokeCap":    "ROUND",
			"strokeJoin":   "BEVEL",
			"dashPattern":  []any{float32(2), float32(1)},
		}),
	}
	doc := documentWithIdentityRecords(t, records,
		map[string]any{"bytes": wireFallbackRectanglePath(8, 10)},
		map[string]any{"bytes": wireFallbackRectanglePath(20, 4)},
	)
	scene, err := project(t.Context(), doc)
	if err != nil || scene.nativeBlock != "" {
		t.Fatalf("多区域布尔结果或实时描边被静态投影拒绝: %q / %v", scene.nativeBlock, err)
	}
	layer := scene.nodes[figcodec.ID{Local: 2}]
	fills, _ := layer["fillGeometry"].([]map[string]any)
	strokes, _ := layer["strokeGeometry"].([]map[string]any)
	painted, _ := layer["strokes"].([]map[string]any)
	if len(fills) != 2 || len(strokes) != 0 || len(painted) != 1 || painted[0]["weight"] != float64(3) {
		t.Fatalf("布尔投影没有保留结果区域和实时描边数据: %+v", layer)
	}
	if err := CheckCompatibility(t.Context(), doc); err != nil {
		t.Fatalf("有效原始轮廓不应要求纯 Go 转换器运行 Skia: %v", err)
	}
}
