//go:build gofig_native && cgo

package preview

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"math"
	"slices"
	"testing"

	figcodec "github.com/godeps/gofig/codec"
	"github.com/godeps/gofig/codec/kiwi"
	"github.com/godeps/gofig/prepare"
	figrender "github.com/godeps/gofig/render"
)

func TestNativeOccurrenceSiblingMasksAndStackOrder(t *testing.T) {
	red, blue, white := occurrenceTestPaint(1, 0, 0, 1), occurrenceTestPaint(0, 0, 1, 1), occurrenceTestPaint(1, 1, 1, 1)
	maskSymbol := occurrenceTestLayer(2, 1, "SYMBOL", 0, 0, 20, 20, map[string]any{
		"frameMaskDisabled": false, "rectangleCornerRadiiIndependent": true,
		"rectangleTopLeftCornerRadius": float32(12), "cornerSmoothing": float32(.7),
	})
	maskContents := occurrenceTestLayer(3, 2, "RECTANGLE", 0, 0, 20, 20, map[string]any{"fillPaints": white})
	symbol := occurrenceTestLayer(4, 1, "SYMBOL", 0, 0, 60, 40, nil)
	masked := occurrenceTestLayer(5, 4, "GROUP", 0, 0, 60, 20, nil)
	alpha := occurrenceTestLayer(6, 5, "INSTANCE", 0, 0, 20, 20, map[string]any{
		"mask": true, "maskType": "ALPHA", "visible": false, "opacity": float32(.5), "symbolData": occurrenceTestSymbol(2),
	})
	luma := occurrenceTestLayer(7, 5, "INSTANCE", 20, 0, 20, 20, map[string]any{
		"mask": true, "maskType": "LUMINANCE", "opacity": float32(.5), "symbolData": occurrenceTestSymbol(2),
	})
	maskedRed := occurrenceTestLayer(8, 5, "RECTANGLE", 0, 0, 60, 20, map[string]any{"fillPaints": red})
	stack := occurrenceTestLayer(9, 4, "FRAME", 0, 20, 60, 20, map[string]any{"stackMode": "HORIZONTAL", "stackReverseZIndex": true})
	first := occurrenceTestLayer(10, 9, "RECTANGLE", 0, 0, 60, 20, map[string]any{"fillPaints": red})
	last := occurrenceTestLayer(11, 9, "RECTANGLE", 0, 0, 60, 20, map[string]any{"fillPaints": blue})
	left := occurrenceTestLayer(12, 1, "INSTANCE", 0, 0, 60, 40, map[string]any{
		"symbolData": occurrenceTestSymbol(4, map[string]any{"guidPath": occurrenceTestPath(6), "visible": true}),
	})
	right := occurrenceTestLayer(13, 1, "INSTANCE", 60, 0, 60, 40, map[string]any{
		"symbolData": occurrenceTestSymbol(4, map[string]any{"guidPath": occurrenceTestPath(9), "stackReverseZIndex": false}),
	})
	doc := occurrenceTestDocument(t, nil, maskSymbol, maskContents, symbol, masked, alpha, luma, maskedRed, stack, first, last, left, right)
	renderer := cornerTestRenderer(t)
	view := Viewport{Bounds: figcodec.Bounds{Width: 120, Height: 40}, Width: 120, Height: 40}
	raster := occurrenceTestRaster(t, renderer, doc, view, 12, 13)
	whitePixel, redPixel := color.RGBA{255, 255, 255, 255}, color.RGBA{255, 0, 0, 255}
	assertCornerPixel(t, raster, 1, 1, whitePixel)
	assertCornerPixel(t, raster, 10, 10, color.RGBA{255, 127, 127, 255})
	assertCornerPixel(t, raster, 30, 10, color.RGBA{255, 191, 191, 255})
	assertCornerPixel(t, raster, 50, 10, whitePixel)
	assertCornerPixel(t, raster, 70, 10, whitePixel)
	assertCornerPixel(t, raster, 90, 10, color.RGBA{255, 191, 191, 255})
	assertCornerPixel(t, raster, 30, 30, redPixel)
	assertCornerPixel(t, raster, 90, 30, color.RGBA{0, 0, 255, 255})
	if err := prepare.CheckCompatibilityWithDrawing(t.Context(), doc, NewLayoutView(doc, renderer).CheckInstanceDrawing, figcodec.ID{Local: 13}); err != nil {
		t.Fatal(err)
	}
	saved, _ := doc.Node(figcodec.ID{Local: 9})
	if !slices.Equal(saved.Children, []figcodec.ID{{Local: 10}, {Local: 11}}) {
		t.Fatalf("绘制改写了源子项次序: %v", saved.Children)
	}
	// 直接选中蒙版实例和另一个容器中的红色图层。
	assertCornerPixel(t, occurrenceTestRaster(t, renderer, doc, view, 7, 10), 30, 30, redPixel)
}

func TestNativeOccurrenceStrokeUsesPlacedOutlineAndClip(t *testing.T) {
	red, blue := occurrenceTestPaint(1, 0, 0, .5), occurrenceTestPaint(0, 0, 1, .5)
	inner := occurrenceTestLayer(2, 1, "SYMBOL", 0, 0, 20, 20, nil)
	vector := occurrenceTestLayer(3, 2, "VECTOR", 0, 0, 20, 20, map[string]any{
		"strokeWeight": float32(2), "strokeAlign": "INSIDE", "strokeCap": "ROUND", "strokePaints": red,
		"fillGeometry": occurrenceTestOutline(0), "strokeGeometry": occurrenceTestOutline(1),
	})
	outer := occurrenceTestLayer(4, 1, "SYMBOL", 0, 0, 60, 20, nil)
	leftSymbol := occurrenceTestSymbol(2, map[string]any{"guidPath": occurrenceTestPath(3), "strokePaints": blue})
	left := occurrenceTestLayer(5, 4, "INSTANCE", 0, 0, 20, 20, map[string]any{
		"symbolData": leftSymbol, "derivedSymbolData": []any{map[string]any{
			"guidPath": occurrenceTestPath(3), "fillGeometry": occurrenceTestOutline(2), "strokeGeometry": occurrenceTestOutline(3),
		}},
	})
	right := occurrenceTestLayer(6, 4, "INSTANCE", 30, 0, 20, 20, map[string]any{"symbolData": occurrenceTestSymbol(2)})
	placedSymbol := occurrenceTestSymbol(4)
	placedSymbol["uniformScaleFactor"] = float32(2)
	placed := occurrenceTestLayer(7, 1, "INSTANCE", 0, 0, 120, 40, map[string]any{"symbolData": placedSymbol})
	doc := occurrenceTestDocument(t, []any{
		occurrenceTestRectBlob(0, 0, 20, 20), occurrenceTestRectBlob(0, -2, 20, 2),
		occurrenceTestRectBlob(4, 4, 20, 18), occurrenceTestRectBlob(0, 4, 24, 8),
	}, inner, vector, outer, left, right, placed)
	renderer := cornerTestRenderer(t)
	view := Viewport{Bounds: figcodec.Bounds{Width: 120, Height: 40}, Width: 120, Height: 40}
	raster := occurrenceTestRaster(t, renderer, doc, view, 7)
	whitePixel, redPixel, bluePixel := color.RGBA{255, 255, 255, 255}, color.RGBA{255, 127, 127, 255}, color.RGBA{127, 127, 255, 255}
	assertCornerPixel(t, raster, 12, 10, bluePixel)
	assertCornerPixel(t, raster, 4, 10, whitePixel)
	assertCornerPixel(t, raster, 44, 10, whitePixel)
	assertCornerPixel(t, raster, 12, 1, whitePixel)
	assertCornerPixel(t, raster, 70, 1, redPixel)
	assertCornerPixel(t, raster, 70, 10, whitePixel)
	assertCornerPixel(t, occurrenceTestRaster(t, renderer, doc, view, 3), 12, 1, redPixel)
}

func occurrenceTestRaster(t *testing.T, renderer *figrender.Renderer, doc *figcodec.Document, view Viewport, layers ...uint32) image.Image {
	t.Helper()
	ids := make([]figcodec.ID, 0, len(layers))
	for _, id := range layers {
		ids = append(ids, figcodec.ID{Local: id})
	}
	frame, err := SelectionFrame(t.Context(), doc, ids, view)
	if err != nil {
		t.Fatal(err)
	}
	data, err := renderer.PNG(t.Context(), frame)
	if err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	return img
}

func occurrenceTestDocument(t *testing.T, blobs []any, layers ...any) *figcodec.Document {
	t.Helper()
	ctx := t.Context()
	doc, err := figcodec.NewDocument(ctx, "实例渲染")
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
	nodes := []any{map[string]any{"guid": occurrenceTestGUID(0), "phase": "CREATED", "type": "DOCUMENT"},
		occurrenceTestLayer(1, 0, "CANVAS", 0, 0, 0, 0, nil)}
	canvas.Data, err = message.Build(ctx, map[string]any{
		"type": "NODE_CHANGES", "sessionID": uint32(0), "ackID": uint32(0), "nodeChanges": append(nodes, layers...), "blobs": blobs,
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

func occurrenceTestLayer(id, parent uint32, kind string, x, y, width, height float32, patch map[string]any) map[string]any {
	node := map[string]any{
		"guid": occurrenceTestGUID(id), "phase": "CREATED", "type": kind,
		"parentIndex": map[string]any{"guid": occurrenceTestGUID(parent), "position": string(rune('A' + id))},
		"size":        map[string]any{"x": width, "y": height},
		"transform":   map[string]any{"m00": float32(1), "m01": float32(0), "m02": x, "m10": float32(0), "m11": float32(1), "m12": y},
	}
	for key, value := range patch {
		node[key] = value
	}
	return node
}

func occurrenceTestGUID(id uint32) map[string]any {
	return map[string]any{"sessionID": uint32(0), "localID": id}
}

func occurrenceTestPath(id uint32) map[string]any {
	return map[string]any{"guids": []any{occurrenceTestGUID(id)}}
}

func occurrenceTestSymbol(id uint32, overrides ...any) map[string]any {
	return map[string]any{"symbolID": occurrenceTestGUID(id), "symbolOverrides": overrides}
}

func occurrenceTestPaint(r, g, b, a float32) []any {
	return []any{map[string]any{"type": "SOLID", "color": map[string]any{"r": r, "g": g, "b": b, "a": a}, "visible": true, "opacity": float32(1)}}
}

func occurrenceTestOutline(blob uint32) []any {
	return []any{map[string]any{"commandsBlob": blob}}
}

func occurrenceTestRectBlob(x1, y1, x2, y2 float32) map[string]any {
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

// 两个同源缩放实例分别使用显式覆盖及派生结果，不得相互污染。
func TestNativeOccurrenceEffectsScaleInTheirOwnCoordinates(t *testing.T) {
	effect := func(dx float32) []any {
		return []any{map[string]any{"type": "DROP_SHADOW", "visible": true, "showShadowBehindNode": true,
			"color":  map[string]any{"r": float32(0), "g": float32(0), "b": float32(0), "a": float32(1)},
			"offset": map[string]any{"x": dx, "y": float32(0)}, "radius": float32(0)}}
	}
	def := occurrenceTestLayer(2, 1, "SYMBOL", 0, 0, 20, 20, map[string]any{"frameMaskDisabled": true})
	rect := occurrenceTestLayer(3, 2, "RECTANGLE", 0, 0, 8, 8, map[string]any{"effects": effect(2), "fillPaints": occurrenceTestPaint(1, 0, 0, 1)})
	placement := func(index uint32, x float32, override, derived []any) map[string]any {
		symbol := occurrenceTestSymbol(2, override...)
		symbol["uniformScaleFactor"] = float32(2)
		return occurrenceTestLayer(index, 1, "INSTANCE", x, 0, 40, 40, map[string]any{"symbolData": symbol, "derivedSymbolData": derived})
	}
	first := placement(4, 0, []any{map[string]any{"guidPath": occurrenceTestPath(3), "effects": effect(4)}}, nil)
	second := placement(5, 40, nil, []any{map[string]any{"guidPath": occurrenceTestPath(3), "effects": effect(3)}})
	doc := occurrenceTestDocument(t, nil, def, rect, first, second)
	view := Viewport{Bounds: figcodec.Bounds{Width: 80, Height: 40}, Width: 80, Height: 40}
	renderer := cornerTestRenderer(t)
	check := func(d *figcodec.Document) {
		raster := occurrenceTestRaster(t, renderer, d, view, 4, 5)
		black, white, red := color.RGBA{0, 0, 0, 255}, color.RGBA{255, 255, 255, 255}, color.RGBA{255, 0, 0, 255}
		assertCornerPixel(t, raster, 8, 7, red)
		assertCornerPixel(t, raster, 21, 7, black)
		assertCornerPixel(t, raster, 24, 7, white)
		assertCornerPixel(t, raster, 58, 7, black)
		assertCornerPixel(t, raster, 59, 7, white)
	}
	check(doc)
	check(reopenEffectFixture(t, doc))
	// 根放置保存的直接效果应覆盖主组件效果，重开保留本地声明。
	shape := occurrenceTestLayer(2, 1, "SYMBOL", 0, 0, 8, 8, map[string]any{"fillPaints": occurrenceTestPaint(1, 0, 0, 1), "effects": effect(2)})
	placed := occurrenceTestLayer(3, 1, "INSTANCE", 0, 0, 8, 8, map[string]any{"symbolData": occurrenceTestSymbol(2), "effects": effect(5)})
	root := occurrenceTestDocument(t, nil, shape, placed)
	if err := prepare.CheckCompatibility(t.Context(), root); err != nil {
		t.Fatalf("带本地投影的实例应进入原生画布: %v", err)
	}
	for _, d := range []*figcodec.Document{root, reopenEffectFixture(t, root)} {
		img := occurrenceTestRaster(t, renderer, d, view, 3)
		assertCornerPixel(t, img, 12, 4, color.RGBA{0, 0, 0, 255})
		assertCornerPixel(t, img, 13, 4, color.RGBA{255, 255, 255, 255})
	}
}
