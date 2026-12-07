package preview

import (
	"github.com/godeps/gofig/internal/testfixture"

	"bytes"
	"context"
	"encoding/binary"
	"math"
	"os"
	"slices"
	"testing"

	figcodec "github.com/godeps/gofig/codec"
	"github.com/godeps/gofig/codec/kiwi"
	figrender "github.com/godeps/gofig/render"
)

func TestBooleanPaintsAndStrokesUseOneResultPath(t *testing.T) {
	blob := booleanPaintTestRectBlob(0, 0, 20, 20)
	path := blob["bytes"].([]byte)
	color := func(r, g, b float32) map[string]any {
		return map[string]any{"r": r, "g": g, "b": b, "a": float32(1)}
	}
	paint := func(kind string, c map[string]any, opacity float32) map[string]any {
		return map[string]any{"type": kind, "color": c, "visible": true, "opacity": opacity}
	}
	pattern := paint("PATTERN", color(0, 1, 0), 1)
	pattern["sourceNodeId"] = booleanPaintTestGUID(3)
	gradient := paint("GRADIENT_LINEAR", color(0, 0, 0), 1)
	gradient["transform"] = map[string]any{
		"m00": float32(1), "m01": float32(0), "m02": float32(0),
		"m10": float32(0), "m11": float32(1), "m12": float32(0),
	}
	gradient["stops"] = []any{
		map[string]any{"position": float32(0), "color": color(1, 0, 0)},
		map[string]any{"position": float32(1), "color": color(0, 0, 1)},
	}
	red := paint("SOLID", color(1, 0, 0), .25)
	red["blendMode"] = "MULTIPLY"
	blue := paint("SOLID", color(0, 0, 1), .5)
	boolean := booleanPaintTestLayer(2, 1, "BOOLEAN_OPERATION", 0, 0, 20, 20, map[string]any{
		"booleanOperation": "UNION",
		"fillGeometry":     booleanPaintTestOutline(0),
		"fillPaints":       []any{pattern, gradient},
		"strokePaints":     []any{red, blue},
		"strokeWeight":     float32(4),
		"strokeAlign":      "OUTSIDE",
		"strokeCap":        "ROUND",
		"strokeJoin":       "BEVEL",
		"miterLimit":       float32(7),
		"dashPattern":      []any{float32(3)},
	})
	source := booleanPaintTestLayer(3, 1, "RECTANGLE", 0, 0, 4, 5, map[string]any{
		"fillPaints": booleanPaintTestSolid(1, 0, 0, 1),
	})
	doc := booleanPaintTestDocument(t, []any{blob}, boolean, source)
	frame, err := Frame(t.Context(), doc, figcodec.ID{Local: 2}, Viewport{
		Bounds: figcodec.Bounds{Width: 24, Height: 24}, Width: 24, Height: 24,
	})
	if err != nil {
		t.Fatal(err)
	}
	draws := frame.Draws
	if len(draws) != 6 || draws[0].Op != figrender.Path || draws[0].Pattern == nil ||
		draws[1].Op != figrender.Path || draws[1].Gradient == nil {
		t.Fatalf("布尔填充没有按图案、渐变顺序绘制: %+v", draws)
	}
	if tile := draws[0].Pattern.Draws; len(tile) != 1 || tile[0].Op != figrender.Rectangle || tile[0].ARGB != 0xffff0000 {
		t.Fatalf("布尔图案没有记录真实源图层: %+v", tile)
	}
	clip := draws[2]
	if clip.Op != figrender.BeginClip || !clip.ClipOutside || !bytes.Equal(clip.Encoded, path) {
		t.Fatalf("外侧布尔描边没有沿结果路径裁切: %+v", clip)
	}
	multiply, _ := figrender.ParseBlendMode("MULTIPLY")
	for i, want := range []struct {
		argb  uint32
		blend figrender.BlendMode
	}{{0x40ff0000, multiply}, {0x800000ff, 0}} {
		draw := draws[3+i]
		if draw.Op != figrender.Path || !draw.ShadowStroke || draw.StrokeWidth != 8 ||
			draw.StrokeCap != "ROUND" || draw.StrokeJoin != "BEVEL" || draw.StrokeMiterLimit == nil ||
			*draw.StrokeMiterLimit != 7 || !slices.Equal(draw.StrokeDashes, []float32{3, 3}) ||
			draw.ARGB != want.argb || draw.Blend != want.blend || !bytes.Equal(draw.Encoded, path) {
			t.Fatalf("第 %d 个布尔描边画笔未保留几何和样式: %+v", i, draw)
		}
	}
	if draws[5].Op != figrender.EndGroup || !draws[5].ShadowStroke {
		t.Fatalf("布尔描边裁切没有闭合: %+v", draws[5])
	}
}

func TestBooleanIgnoresCachedStrokeGeometry(t *testing.T) {
	fill := booleanPaintTestRectBlob(0, 0, 20, 20)
	stale := booleanPaintTestRectBlob(8, 8, 12, 12)
	boolean := booleanPaintTestLayer(2, 1, "BOOLEAN_OPERATION", 0, 0, 20, 20, map[string]any{
		"booleanOperation": "UNION",
		"fillGeometry":     booleanPaintTestOutline(0),
		"strokeGeometry":   booleanPaintTestOutline(1),
		"fillPaints":       booleanPaintTestSolid(1, 0, 0, 1),
		"strokePaints":     booleanPaintTestSolid(0, 0, 1, 1),
		"strokeWeight":     float32(2),
		"strokeAlign":      "CENTER",
		"strokeJoin":       "MITER",
	})
	doc := booleanPaintTestDocument(t, []any{fill, stale}, boolean)
	fills, strokes, err := doc.BooleanGeometry(t.Context(), figcodec.ID{Local: 2})
	if err != nil || len(fills) != 1 || len(strokes) != 1 {
		t.Fatalf("准备协议未保留归档中的路径记录: fills=%d strokes=%d err=%v", len(fills), len(strokes), err)
	}
	frame, err := Frame(t.Context(), doc, figcodec.ID{Local: 2}, Viewport{
		Bounds: figcodec.Bounds{Width: 20, Height: 20}, Width: 20, Height: 20,
	})
	if err != nil {
		t.Fatal(err)
	}
	path := fill["bytes"].([]byte)
	if len(frame.Draws) != 2 || frame.Draws[1].StrokeWidth != 2 || !frame.Draws[1].ShadowStroke ||
		!bytes.Equal(frame.Draws[0].Encoded, path) || !bytes.Equal(frame.Draws[1].Encoded, path) {
		t.Fatalf("打开后的布尔描边没有沿填充结果路径绘制: %+v", frame.Draws)
	}
}

func booleanPaintTestDocument(t *testing.T, blobs []any, layers ...any) *figcodec.Document {
	t.Helper()
	ctx := t.Context()
	doc, err := figcodec.NewDocument(ctx, "布尔画笔")
	if err != nil {
		t.Fatal(err)
	}
	var seed, saved bytes.Buffer
	if err := doc.Write(ctx, &seed); err != nil {
		t.Fatal(err)
	}
	archive, err := figcodec.OpenArchive(bytes.NewReader(seed.Bytes()), int64(seed.Len()))
	if err != nil {
		t.Fatal(err)
	}
	canvas, err := archive.ReadCanvas(ctx)
	if err != nil {
		t.Fatal(err)
	}
	schema, err := kiwi.DecodeSchema(ctx, canvas.Schema)
	if err != nil {
		t.Fatal(err)
	}
	message, err := schema.Message("Message")
	if err != nil {
		t.Fatal(err)
	}
	nodes := []any{
		map[string]any{"guid": booleanPaintTestGUID(0), "phase": "CREATED", "type": "DOCUMENT"},
		booleanPaintTestLayer(1, 0, "CANVAS", 0, 0, 0, 0, nil),
	}
	canvas.Data, err = message.Build(ctx, map[string]any{
		"type": "NODE_CHANGES", "sessionID": uint32(0), "ackID": uint32(0),
		"nodeChanges": append(nodes, layers...), "blobs": blobs,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := archive.WriteCanvas(ctx, &saved, canvas); err != nil {
		t.Fatal(err)
	}
	archive, err = figcodec.OpenArchive(bytes.NewReader(saved.Bytes()), int64(saved.Len()))
	if err != nil {
		t.Fatal(err)
	}
	doc, err = figcodec.OpenDocument(ctx, archive)
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

func booleanPaintTestLayer(id, parent uint32, kind string, x, y, width, height float32, patch map[string]any) map[string]any {
	node := map[string]any{
		"guid": booleanPaintTestGUID(id), "phase": "CREATED", "type": kind,
		"parentIndex": map[string]any{"guid": booleanPaintTestGUID(parent), "position": string(rune('A' + id))},
		"size":        map[string]any{"x": width, "y": height},
		"transform": map[string]any{
			"m00": float32(1), "m01": float32(0), "m02": x,
			"m10": float32(0), "m11": float32(1), "m12": y,
		},
	}
	for key, value := range patch {
		node[key] = value
	}
	return node
}

func booleanPaintTestGUID(id uint32) map[string]any {
	return map[string]any{"sessionID": uint32(0), "localID": id}
}

func booleanPaintTestSolid(r, g, b, a float32) []any {
	return []any{map[string]any{
		"type": "SOLID", "color": map[string]any{"r": r, "g": g, "b": b, "a": a},
		"visible": true, "opacity": float32(1),
	}}
}

func booleanPaintTestOutline(blob uint32) []any {
	return []any{map[string]any{"commandsBlob": blob}}
}

func booleanPaintTestRectBlob(x1, y1, x2, y2 float32) map[string]any {
	var path []byte
	for i, point := range [][2]float32{{x1, y1}, {x2, y1}, {x2, y2}, {x1, y2}} {
		op := byte(2)
		if i == 0 {
			op = 1
		}
		path = append(path, op)
		path = binary.LittleEndian.AppendUint32(path, math.Float32bits(point[0]))
		path = binary.LittleEndian.AppendUint32(path, math.Float32bits(point[1]))
	}
	return map[string]any{"bytes": append(path, 0)}
}

func loadMaterialBooleans(t *testing.T) *figcodec.Document {
	t.Helper()
	file, err := os.Open(testfixture.Require(t, "../testdata/fixtures/material3.fig"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { file.Close() })
	stat, err := file.Stat()
	if err != nil {
		t.Fatal(err)
	}
	archive, err := figcodec.OpenArchive(file, stat.Size())
	if err != nil {
		t.Fatal(err)
	}
	doc, err := figcodec.OpenDocument(context.Background(), archive)
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

func materialBooleanViewport(t *testing.T, doc *figcodec.Document, id figcodec.ID) Viewport {
	t.Helper()
	matrix, ok := doc.WorldTransform(id)
	if !ok || matrix[0] != 1 || matrix[1] != 0 || matrix[3] != 0 || matrix[4] != 1 {
		t.Fatalf("图层 %s 缺少预期的平移矩阵: %v", id, matrix)
	}
	return Viewport{
		Bounds: figcodec.Bounds{X: matrix[2] - 2, Y: matrix[5] - 2, Width: 24, Height: 24},
		Width:  96, Height: 96,
	}
}

func TestMaterialBooleanSavedOutlines(t *testing.T) {
	ctx := context.Background()
	doc := loadMaterialBooleans(t)
	count := 0
	for _, id := range doc.Nodes() {
		node, _ := doc.Node(id)
		if node.Kind != "BOOLEAN_OPERATION" {
			continue
		}
		count++
		fills, strokes, err := doc.BooleanGeometry(ctx, id)
		if err != nil || len(fills) != 1 || len(strokes) != 0 {
			t.Fatalf("图层 %s 原存轮廓为 %d 填充、%d 描边: %v", id, len(fills), len(strokes), err)
		}
		switch id.String() {
		case "50731:11314", "50731:11354":
			selection := append([]figcodec.ID{id}, node.Children...)
			frame, err := SelectionFrame(ctx, doc, selection, materialBooleanViewport(t, doc, id))
			if err != nil {
				t.Fatal(err)
			}
			if len(frame.Draws) != 1 || frame.Draws[0].Op != figrender.Path ||
				!frame.Draws[0].EvenOdd || frame.Draws[0].ARGB != 0xff000000 {
				t.Fatalf("图层 %s 未按布尔层样式绘制一个奇偶填充轮廓，绘制数 %d", id, len(frame.Draws))
			}
		}
	}
	if count != 29 {
		t.Fatalf("布尔图层数 = %d, want 29", count)
	}
}
