//go:build gofig_native && cgo

package preview

import (
	"bytes"
	"context"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"strings"
	"testing"

	figcodec "github.com/godeps/gofig/codec"
	figrender "github.com/godeps/gofig/render"
)

func TestMaterialBooleanEditedPixels(t *testing.T) {
	ctx := context.Background()
	renderer := booleanTestRenderer(t)
	cases := []struct {
		id, child, operation string
		moveX                float32
	}{
		{"50731:11314", "50731:11316", "XOR", 9},
		{"50731:11354", "50731:11356", "SUBTRACT", 5},
	}
	for _, tc := range cases {
		t.Run(tc.operation, func(t *testing.T) {
			doc := loadMaterialBooleans(t)
			id, _ := figcodec.ParseID(tc.id)
			child, _ := figcodec.ParseID(tc.child)
			viewport := materialBooleanViewport(t, doc, id)
			before := checkMaterialBooleanRaster(t, renderer, doc, id, viewport)
			if err := doc.SetGeometry(ctx, child, figcodec.GeometryChange{X: &tc.moveX}); err != nil {
				t.Fatal(err)
			}
			after := checkMaterialBooleanRaster(t, renderer, doc, id, viewport)
			changed := 0
			for i := range before {
				if before[i] != 0 && after[i] != 0 && before[i] != after[i] {
					changed++
				}
			}
			if changed < 16 {
				t.Fatalf("独立参考中可确认的变化像素只有 %d 个", changed)
			}
			t.Logf("%s 编辑前后有 %d 个远离轮廓边缘的像素发生预期变化", tc.id, changed)
			reopened := roundTripBooleanDocument(t, doc)
			checkMaterialBooleanRaster(t, renderer, reopened, id, viewport)
			beforeWrite, err := Frame(ctx, doc, id, viewport)
			if err != nil {
				t.Fatal(err)
			}
			afterWrite, err := Frame(ctx, reopened, id, viewport)
			if err != nil {
				t.Fatal(err)
			}
			if len(beforeWrite.Draws) != 1 || len(afterWrite.Draws) != 1 ||
				beforeWrite.Draws[0].EvenOdd != afterWrite.Draws[0].EvenOdd ||
				!bytes.Equal(beforeWrite.Draws[0].Encoded, afterWrite.Draws[0].Encoded) {
				t.Fatal("重新打开后的路径与编辑后的绘制路径不一致")
			}
		})
	}
}

func booleanTestRenderer(t *testing.T) *figrender.Renderer {
	t.Helper()
	font := os.Getenv("GOFIG_TEST_FONT")
	if font == "" {
		t.Skip("设置 GOFIG_TEST_FONT 以初始化原生绘制")
	}
	renderer, err := figrender.NewRenderer([]string{font})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(renderer.Close)
	return renderer
}

func roundTripBooleanDocument(t *testing.T, doc *figcodec.Document) *figcodec.Document {
	t.Helper()
	ctx := context.Background()
	var buf bytes.Buffer
	if err := doc.Write(ctx, &buf); err != nil {
		t.Fatal(err)
	}
	archive, err := figcodec.OpenArchive(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatal(err)
	}
	reopened, err := figcodec.OpenDocument(ctx, archive)
	if err != nil {
		t.Fatal(err)
	}
	return reopened
}

func renderBooleanFrame(t *testing.T, renderer *figrender.Renderer, doc *figcodec.Document, id figcodec.ID, viewport Viewport) image.Image {
	t.Helper()
	ctx := context.Background()
	frame, err := Frame(ctx, doc, id, viewport)
	if err != nil {
		t.Fatal(err)
	}
	data, err := renderer.PNG(ctx, frame)
	if err != nil {
		t.Fatal(err)
	}
	raster, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	return raster
}

type oraclePoint struct{ x, y float64 }
type oracleEdge struct{ start, end oraclePoint }

func materialOperandEdges(path figcodec.GeometryPath, matrix [6]float32) []oracleEdge {
	var edges []oracleEdge
	var first, last oraclePoint
	commands := path.Commands
	for len(commands) != 0 {
		op := commands[0]
		commands = commands[1:]
		if op == 0 {
			edges = append(edges, oracleEdge{last, first})
			last = first
			continue
		}
		count := [...]int{0, 1, 1, 2, 3}[op]
		var points [4]oraclePoint
		points[0] = last
		for i := 1; i <= count; i++ {
			x := math.Float32frombits(binary.LittleEndian.Uint32(commands))
			y := math.Float32frombits(binary.LittleEndian.Uint32(commands[4:]))
			commands = commands[8:]
			points[i] = oraclePoint{
				float64(matrix[0])*float64(x) + float64(matrix[1])*float64(y) + float64(matrix[2]),
				float64(matrix[3])*float64(x) + float64(matrix[4])*float64(y) + float64(matrix[5]),
			}
		}
		switch op {
		case 1:
			first, last = points[1], points[1]
		case 2:
			edges = append(edges, oracleEdge{last, points[1]})
			last = points[1]
		default:
			for step := 1; step <= 48; step++ {
				weight := float64(step) / 48
				lerp := func(a, b oraclePoint) oraclePoint {
					return oraclePoint{a.x + (b.x-a.x)*weight, a.y + (b.y-a.y)*weight}
				}
				p := points
				for remaining := count; remaining > 0; remaining-- {
					for i := 0; i < remaining; i++ {
						p[i] = lerp(p[i], p[i+1])
					}
				}
				edges = append(edges, oracleEdge{last, p[0]})
				last = p[0]
			}
		}
	}
	return edges
}

func insideOraclePath(edges []oracleEdge, x, y float64, evenOdd bool) bool {
	winding := 0
	for _, edge := range edges {
		a, b := edge.start, edge.end
		direction := 1
		if a.y > b.y {
			a, b, direction = b, a, -1
		}
		if a.y <= y && y < b.y && x < a.x+(y-a.y)*(b.x-a.x)/(b.y-a.y) {
			winding += direction
		}
	}
	if evenOdd {
		return winding%2 != 0
	}
	return winding != 0
}

func checkMaterialBooleanRaster(t *testing.T, renderer *figrender.Renderer, doc *figcodec.Document, id figcodec.ID, viewport Viewport) []uint8 {
	t.Helper()
	ctx := context.Background()
	raster := renderBooleanFrame(t, renderer, doc, id, viewport)
	node, _ := doc.Node(id)
	var operands []func(float64, float64) bool
	for _, operand := range node.Children {
		child, _ := doc.Node(operand)
		if !child.Visible {
			continue
		}
		paths, err := doc.Geometry(ctx, operand, false)
		if err != nil || len(paths) != 1 {
			t.Fatalf("缺少参考操作数 %s 的路径: %v", operand, err)
		}
		edges := materialOperandEdges(paths[0], child.Transform)
		evenOdd := paths[0].WindingRule == "EVENODD"
		operands = append(operands, func(x, y float64) bool { return insideOraclePath(edges, x, y, evenOdd) })
	}
	expected := func(px, py float64) bool {
		x, y := px/4-2, py/4-2
		filled := operands[0](x, y)
		for _, path := range operands[1:] {
			switch node.BooleanOperation {
			case "XOR":
				filled = filled != path(x, y)
			case "SUBTRACT":
				filled = filled && !path(x, y)
			}
		}
		return filled
	}
	// 用独立绕组判定计算像素内部。边缘覆盖率取决于栅格化器，跳过距边缘过近的像素。
	var checked, filled int
	reference := make([]uint8, viewport.Width*viewport.Height)
	for y := range viewport.Height {
		for x := range viewport.Width {
			px, py := float64(x)+.5, float64(y)+.5
			want := expected(px, py)
			stable := true
			for _, dx := range []float64{-1, 0, 1} {
				for _, dy := range []float64{-1, 0, 1} {
					stable = stable && expected(px+dx, py+dy) == want
				}
			}
			if !stable {
				continue
			}
			i := y*viewport.Width + x
			reference[i] = 1
			channel := uint8(255)
			if want {
				channel = 0
				reference[i] = 2
				filled++
			}
			checked++
			pixel := color.RGBA{R: channel, G: channel, B: channel, A: 255}
			if got := color.RGBAModel.Convert(raster.At(x, y)); got != pixel {
				t.Fatalf("%s 像素 (%d,%d) = %v, 独立参考为 %v", id, x, y, got, pixel)
			}
		}
	}
	if checked < 7000 || filled < 500 {
		t.Fatalf("图层 %s 参考覆盖不足: checked=%d filled=%d", id, checked, filled)
	}
	t.Logf("%s 核对 %d 个像素，其中 %d 个为填充", id, checked, filled)
	return reference
}

func TestNativeBooleanNestedEditsAndRefit(t *testing.T) {
	ctx := context.Background()
	renderer := booleanTestRenderer(t)
	doc, err := figcodec.NewDocument(ctx, "布尔运算")
	if err != nil {
		t.Fatal(err)
	}
	ink := &figcodec.Color{A: 1}
	add := func(parent figcodec.ID, kind string, x, y, w, h float32, fill *figcodec.Color) figcodec.ID {
		t.Helper()
		id, err := doc.AddLayer(ctx, figcodec.LayerSpec{
			Parent: parent, Kind: kind, Bounds: figcodec.Bounds{X: x, Y: y, Width: w, Height: h}, Solid: fill,
		})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	page := doc.Pages()[0]
	outer := add(page, "BOOLEAN_OPERATION", 1, 1, 30, 25, ink)
	inner := add(outer, "BOOLEAN_OPERATION", 1, 1, 25, 20, nil)
	left := add(inner, "RECTANGLE", 2, 2, 10, 10, nil)
	right := add(inner, "RECTANGLE", 7, 2, 10, 10, nil)
	viewport := Viewport{Bounds: figcodec.Bounds{Width: 40, Height: 30}, Width: 40, Height: 30}
	pixelIsInk := func(img image.Image, x, y int) bool {
		t.Helper()
		got := color.RGBAModel.Convert(img.At(x, y))
		switch got {
		case color.RGBA{A: 255}:
			return true
		case color.RGBA{R: 255, G: 255, B: 255, A: 255}:
			return false
		default:
			t.Fatalf("像素 (%d,%d) 色值 %v 既不是填充也不是背景", x, y, got)
			return false
		}
	}
	for _, entry := range []struct {
		operation string
		want      [3]bool
	}{
		{"UNION", [3]bool{true, true, true}},
		{"XOR", [3]bool{true, false, true}},
		{"INTERSECT", [3]bool{false, true, false}},
		{"SUBTRACT", [3]bool{true, false, false}},
	} {
		if err := doc.SetBooleanOperation(ctx, inner, entry.operation); err != nil {
			t.Fatal(err)
		}
		img := renderBooleanFrame(t, renderer, doc, outer, viewport)
		for i, x := range []int{5, 10, 15} {
			if got := pixelIsInk(img, x, 7); got != entry.want[i] {
				t.Fatalf("%s 像素 (%d,7) 填充 = %v, want %v", entry.operation, x, got, entry.want[i])
			}
		}
	}
	if err := doc.SetGeometry(ctx, right, figcodec.GeometryChange{Visible: new(false)}); err != nil {
		t.Fatal(err)
	}
	if img := renderBooleanFrame(t, renderer, doc, outer, viewport); !pixelIsInk(img, 10, 7) {
		t.Fatal("隐藏减数后交叠区域应恢复填充")
	}
	extra := add(outer, "ELLIPSE", 23, 3, 8, 8, nil)
	if img := renderBooleanFrame(t, renderer, doc, outer, viewport); !pixelIsInk(img, 28, 8) || pixelIsInk(img, 24, 4) {
		t.Fatal("新增椭圆应填充中心并保留矩形外角")
	}
	leftBefore, _ := doc.WorldTransform(left)
	reopened := roundTripBooleanDocument(t, doc)
	leftAfter, _ := reopened.WorldTransform(left)
	resized, _ := reopened.Node(outer)
	if leftBefore != leftAfter || resized.Width != 28 || resized.Height != 10 || resized.Transform[2] != 4 || resized.Transform[5] != 4 {
		t.Fatalf("重开后外层布尔边界或操作数页面变换错误: %+v / %v / %v", resized, leftBefore, leftAfter)
	}
	doc = reopened
	if err := doc.Reparent(ctx, extra, page); err != nil {
		t.Fatal(err)
	}
	if img := renderBooleanFrame(t, renderer, doc, outer, viewport); pixelIsInk(img, 28, 8) {
		t.Fatal("移出组合的椭圆不应出现在布尔结果")
	}
	if err := doc.Delete(ctx, left); err != nil {
		t.Fatal(err)
	}
	doc = roundTripBooleanDocument(t, doc)
	if frame, err := Frame(ctx, doc, outer, viewport); err != nil || len(frame.Draws) != 0 {
		t.Fatalf("最后一个可见操作数移除后，重开应保持空结果: draws=%d err=%v", len(frame.Draws), err)
	}
}

func TestNativeBooleanAffineOperands(t *testing.T) {
	ctx := context.Background()
	result, err := figrender.CombinePaths(ctx, figrender.PathIntersect, []figrender.PathOperand{
		{Shape: figrender.Rectangle, Width: 8, Height: 4, Matrix: [6]float32{0, -1, 10, 1, 0, 3}},
		{Shape: figrender.Rectangle, Width: 5, Height: 4, Matrix: [6]float32{1, 0, 8, 0, 1, 5}},
	})
	if err != nil || result.Bounds != ([4]float32{8, 5, 10, 9}) || len(result.Data) == 0 {
		t.Fatalf("旋转操作数相交后包围盒为 %v: %v", result.Bounds, err)
	}
}

func TestNativeBooleanSavedRegionsPaintAsOneCombinedPath(t *testing.T) {
	first := booleanPaintTestRectBlob(0, 0, 10, 10)
	second := booleanPaintTestRectBlob(5, 0, 15, 10)
	paint := []any{map[string]any{
		"type": "SOLID", "color": map[string]any{
			"r": float32(1), "g": float32(0), "b": float32(0), "a": float32(1),
		},
		"visible": true, "opacity": float32(.5),
	}}
	boolean := booleanPaintTestLayer(2, 1, "BOOLEAN_OPERATION", 0, 0, 15, 10, map[string]any{
		"booleanOperation": "UNION",
		"fillGeometry": []any{
			map[string]any{"commandsBlob": uint32(0), "windingRule": "NONZERO"},
			map[string]any{"commandsBlob": uint32(1), "windingRule": "ODD", "styleID": uint32(19)},
		},
		"fillPaints": paint,
	})
	doc := booleanPaintTestDocument(t, []any{first, second}, boolean)
	viewport := Viewport{Bounds: figcodec.Bounds{Width: 15, Height: 10}, Width: 30, Height: 20}
	frame, err := Frame(t.Context(), doc, figcodec.ID{Local: 2}, viewport)
	if err != nil {
		t.Fatal(err)
	}
	if len(frame.Draws) != 1 || frame.Draws[0].Op != figrender.Path {
		t.Fatalf("多个结果区域没有合成一次画笔绘制: %+v", frame.Draws)
	}
	raster := renderBooleanFrame(t, booleanTestRenderer(t), doc, figcodec.ID{Local: 2}, viewport)
	single := color.RGBAModel.Convert(raster.At(4, 10))
	overlap := color.RGBAModel.Convert(raster.At(14, 10))
	if single != overlap || overlap == (color.RGBA{R: 255, G: 255, B: 255, A: 255}) {
		t.Fatalf("交叠结果区域被重复着色: single=%v overlap=%v", single, overlap)
	}
}

func TestNativeResizedBooleanStrokeUsesPlacedResultOutline(t *testing.T) {
	red := occurrenceTestPaint(1, 0, 0, 1)
	symbol := occurrenceTestLayer(2, 1, "SYMBOL", 0, 0, 20, 20, nil)
	union := occurrenceTestLayer(3, 2, "BOOLEAN_OPERATION", 0, 0, 20, 20, map[string]any{
		"booleanOperation": "UNION", "fillPaints": red, "fillGeometry": occurrenceTestOutline(0),
		"strokeWeight": float32(2),
	})
	derived := map[string]any{
		"guidPath": occurrenceTestPath(3), "size": map[string]any{"x": float32(15), "y": float32(19)},
		"fillGeometry": occurrenceTestOutline(1),
	}
	placed := occurrenceTestLayer(4, 1, "INSTANCE", 0, 0, 20, 20, map[string]any{
		"symbolData": occurrenceTestSymbol(2), "derivedSymbolData": []any{derived},
	})
	blobs := []any{occurrenceTestRectBlob(0, 0, 20, 20), occurrenceTestRectBlob(5, 5, 15, 19)}
	viewport := Viewport{Bounds: figcodec.Bounds{Width: 20, Height: 20}, Width: 20, Height: 20}
	doc := occurrenceTestDocument(t, blobs, symbol, union, placed)
	raster := occurrenceTestRaster(t, cornerTestRenderer(t), doc, viewport, 4)
	assertCornerPixel(t, raster, 2, 2, color.RGBA{255, 255, 255, 255})
	assertCornerPixel(t, raster, 10, 10, color.RGBA{255, 0, 0, 255})

	union["strokePaints"] = red
	doc = occurrenceTestDocument(t, blobs, symbol, union, placed)
	frame, err := SelectionFrame(t.Context(), doc, []figcodec.ID{{Local: 4}}, viewport)
	if err != nil {
		t.Fatal(err)
	}
	if len(frame.Draws) != 2 || !frame.Draws[1].ShadowStroke || frame.Draws[1].StrokeWidth != 2 ||
		!bytes.Equal(frame.Draws[0].Encoded, frame.Draws[1].Encoded) {
		t.Fatalf("resized boolean stroke did not reuse its placed result: %+v", frame.Draws)
	}
}

func TestNativePlacedBooleanUsesMatchingPhysicalResult(t *testing.T) {
	factory := func(outerResult, outerOperand, literal bool) *figcodec.Document {
		symbol := occurrenceTestLayer(2, 1, "SYMBOL", 0, 0, 20, 20, nil)
		union := occurrenceTestLayer(3, 2, "BOOLEAN_OPERATION", 0, 0, 20, 20, map[string]any{
			"booleanOperation": "UNION", "fillGeometry": occurrenceTestOutline(0), "fillPaints": occurrenceTestPaint(1, 0, 0, 1),
		})
		child := occurrenceTestLayer(4, 3, "RECTANGLE", 0, 0, 20, 20, nil)
		inner := occurrenceTestLayer(5, 6, "INSTANCE", 0, 0, 20, 20, map[string]any{
			"symbolData": occurrenceTestSymbol(2), "derivedSymbolData": []any{
				map[string]any{"guidPath": occurrenceTestPath(3), "fillGeometry": occurrenceTestOutline(1)},
				map[string]any{"guidPath": occurrenceTestPath(4), "fillGeometry": occurrenceTestOutline(1)},
			},
		})
		container := occurrenceTestLayer(6, 1, "SYMBOL", 0, 0, 20, 20, nil)
		path := func(last uint32) map[string]any {
			return map[string]any{"guids": []any{occurrenceTestGUID(5), occurrenceTestGUID(last)}}
		}
		var rows []any
		if outerResult {
			rows = append(rows, map[string]any{"guidPath": path(3), "fillGeometry": occurrenceTestOutline(1)})
		}
		if outerOperand {
			rows = append(rows, map[string]any{"guidPath": path(4), "fillGeometry": occurrenceTestOutline(1)})
		}
		data := occurrenceTestSymbol(6)
		if literal {
			data = occurrenceTestSymbol(6, map[string]any{"guidPath": path(4), "visible": false})
		}
		outer := occurrenceTestLayer(7, 1, "INSTANCE", 0, 0, 20, 20, map[string]any{"symbolData": data, "derivedSymbolData": rows})
		return occurrenceTestDocument(t, []any{occurrenceTestRectBlob(0, 0, 20, 20), occurrenceTestRectBlob(5, 5, 15, 15)}, symbol, union, child, inner, container, outer)
	}
	view := Viewport{Bounds: figcodec.Bounds{Width: 20, Height: 20}, Width: 20, Height: 20}
	doc := factory(true, true, false)
	x := float32(3)
	if _, err := doc.SetInstanceChildGeometry(t.Context(), "0:7/0:5/0:4", figcodec.GeometryChange{X: &x}); err == nil {
		t.Fatal("moving an operand would leave the placed boolean result stale")
	}
	for _, doc := range []*figcodec.Document{doc, reopenEffectFixture(t, doc)} {
		img := occurrenceTestRaster(t, cornerTestRenderer(t), doc, view, 7)
		assertCornerPixel(t, img, 2, 2, color.RGBA{255, 255, 255, 255})
		assertCornerPixel(t, img, 10, 10, color.RGBA{255, 0, 0, 255})
	}
	for _, doc := range []*figcodec.Document{factory(true, false, false), factory(false, true, false), factory(true, true, true)} {
		_, err := Frame(t.Context(), doc, figcodec.ID{Local: 7}, view)
		if err == nil || !strings.Contains(err.Error(), "实例操作数覆盖需要重新计算布尔轮廓") {
			t.Fatalf("mismatched placement or literal edits must invalidate a saved result: %v", err)
		}
	}
}

// 没有可见填充的操作数只提供描边区域；有填充时取其与描边的并集。
func TestBooleanOperandStrokeAlignmentAndFill(t *testing.T) {
	for _, tc := range []struct {
		align    string
		from, to int
	}{{"INSIDE", 16, 20}, {"CENTER", 14, 18}, {"OUTSIDE", 12, 16}} {
		for _, filled := range []bool{false, true} {
			name := tc.align
			if filled {
				name += "-filled"
			}
			t.Run(name, func(t *testing.T) {
				operation := booleanPaintTestLayer(2, 1, "BOOLEAN_OPERATION", 0, 0, 48, 48, map[string]any{
					"booleanOperation": "UNION", "fillPaints": booleanPaintTestSolid(1, 0, 0, 1),
				})
				style := map[string]any{
					"strokePaints": booleanPaintTestSolid(0, 0, 1, 1), "strokeWeight": float32(4), "strokeAlign": tc.align,
				}
				if filled {
					style["fillPaints"] = booleanPaintTestSolid(0, 1, 0, 1)
				}
				source := booleanPaintTestLayer(3, 2, "RECTANGLE", 16, 16, 16, 16, style)
				doc := booleanPaintTestDocument(t, nil, operation, source)
				viewport := Viewport{Bounds: figcodec.Bounds{Width: 48, Height: 48}, Width: 48, Height: 48}
				im := renderBooleanFrame(t, booleanTestRenderer(t), doc, figcodec.ID{Local: 2}, viewport)
				for x := 10; x < 24; x++ {
					ink := tc.from <= x && (x < tc.to || filled)
					c := color.RGBAModel.Convert(im.At(x, 24)).(color.RGBA)
					if actual := c.R > 200 && c.G < 80 && c.B < 80; actual != ink {
						t.Fatalf("x=%d, color=%v; expected painted=%t", x, c, ink)
					}
				}
			})
		}
	}
}
