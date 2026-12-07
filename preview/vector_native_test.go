//go:build gofig_native && cgo

package preview

import (
	"encoding/binary"
	"errors"
	"image/color"
	"math"
	"slices"
	"strings"
	"testing"

	figcodec "github.com/godeps/gofig/codec"
	"github.com/godeps/gofig/prepare"
	figrender "github.com/godeps/gofig/render"
)

func TestNativeVectorRegionPaintOrderAndReopen(t *testing.T) {
	renderer := cornerTestRenderer(t)
	ctx := t.Context()
	id := figcodec.ID{Local: 2}
	view := Viewport{Bounds: figcodec.Bounds{Width: 60, Height: 12}, Width: 60, Height: 12}
	for _, test := range []struct {
		name   string
		styles []uint32
	}{
		{name: "保存的轮廓", styles: []uint32{2, 7, 9, 11}},
		{name: "部分轮廓按网络重建", styles: []uint32{7}},
		{name: "仅有编辑网络"},
	} {
		t.Run(test.name, func(t *testing.T) {
			doc := vectorRegionTestDocument(t, test.styles, 0)
			check := func(doc *figcodec.Document, scale int, inherited color.RGBA) {
				t.Helper()
				if err := prepare.CheckCompatibility(ctx, doc); err != nil {
					t.Fatal(err)
				}
				frame, err := Frame(ctx, doc, id, view)
				if err != nil {
					t.Fatal(err)
				}
				colors := make([]uint32, 0, len(frame.Draws))
				for _, draw := range frame.Draws {
					if draw.Op != figrender.Path {
						t.Fatalf("预期区域路径，实际 %v", draw.Op)
					}
					colors = append(colors, draw.ARGB)
				}
				base := uint32(0xff000000) | uint32(inherited.R)<<16 | uint32(inherited.G)<<8 | uint32(inherited.B)
				if !slices.Equal(colors, []uint32{base, 0xffff0000, 0xff0000ff, 0xffffff00}) {
					t.Fatalf("区域或颜料绘制顺序不符: %08x", colors)
				}
				img := occurrenceTestRaster(t, renderer, doc, view, id.Local)
				assertCornerPixel(t, img, 2*scale, 5, inherited)
				assertCornerPixel(t, img, 6*scale, 5, color.RGBA{B: 255, A: 255})
				assertCornerPixel(t, img, 12*scale, 5, color.RGBA{R: 255, G: 255, A: 255})
				assertCornerPixel(t, img, 24*scale, 5, color.RGBA{R: 255, G: 255, B: 255, A: 255})
			}
			check(doc, 1, color.RGBA{G: 255, A: 255})
			width := float32(52)
			if err := doc.Resize(ctx, id, figcodec.GeometryChange{Width: &width}, false, nil); err != nil {
				t.Fatal(err)
			}
			if err := doc.SetSolidFill(ctx, id, figcodec.Color{G: 1, B: 1, A: 1}); err != nil {
				t.Fatal(err)
			}
			cyan := color.RGBA{G: 255, B: 255, A: 255}
			check(doc, 2, cyan)
			reopened := reopenEffectFixture(t, doc)
			check(reopened, 2, cyan)
			paths, err := reopened.Geometry(ctx, id, false)
			if err != nil {
				t.Fatal(err)
			}
			styles := make([]uint32, 0, len(paths))
			for _, path := range paths {
				styles = append(styles, path.Style)
			}
			if !slices.Equal(styles, test.styles) {
				t.Fatalf("保存后路径 styleID 改变: %v", styles)
			}
		})
	}
}

func TestNativeVectorRegionStyleDiagnostics(t *testing.T) {
	for _, test := range []struct {
		name        string
		fills       []uint32
		strokeStyle uint32
		diagnostic  string
	}{
		{name: "未知填充编号", fills: []uint32{99, 7, 9, 11}, diagnostic: "不存在的 styleID 99"},
		{name: "独立描边路径", fills: []uint32{2, 7, 9, 11}, strokeStyle: 2, diagnostic: "轮廓的独立区域样式"},
	} {
		t.Run(test.name, func(t *testing.T) {
			doc := vectorRegionTestDocument(t, test.fills, test.strokeStyle)
			err := prepare.CheckCompatibility(t.Context(), doc)
			if !errors.Is(err, prepare.ErrUnsupported) || !strings.Contains(err.Error(), test.diagnostic) {
				t.Fatalf("准备阶段预期诊断 %q，实际 %v", test.diagnostic, err)
			}
			_, err = Frame(t.Context(), doc, figcodec.ID{Local: 2}, Viewport{
				Bounds: figcodec.Bounds{Width: 26, Height: 10}, Width: 26, Height: 10,
			})
			if err == nil || !strings.Contains(err.Error(), test.diagnostic) {
				t.Fatalf("绘制阶段预期诊断 %q，实际 %v", test.diagnostic, err)
			}
		})
	}
}

func vectorRegionTestDocument(t *testing.T, fillStyles []uint32, strokeStyle uint32) *figcodec.Document {
	t.Helper()
	styleIDs := [...]uint32{2, 7, 9, 11}
	// 四个区域依次重叠。末区显式无填充，第三个区域仅引用共享样式。
	bounds := [...][2]float32{{0, 14}, {4, 18}, {8, 22}, {10, 26}}
	var network []byte
	word := func(value uint32) { network = binary.LittleEndian.AppendUint32(network, value) }
	word(16)
	word(16)
	word(4)
	for _, x := range bounds {
		for _, point := range [][2]float32{{x[0], 0}, {x[1], 0}, {x[1], 10}, {x[0], 10}} {
			word(0)
			word(math.Float32bits(point[0]))
			word(math.Float32bits(point[1]))
		}
	}
	for i := range uint32(16) {
		for _, value := range [...]uint32{0, i, 0, 0, i/4*4 + (i+1)%4, 0, 0} {
			word(value)
		}
	}
	for i, style := range styleIDs {
		for _, value := range [...]uint32{style<<1 | 1, 1, 4, uint32(4 * i), uint32(4*i + 1), uint32(4*i + 2), uint32(4*i + 3)} {
			word(value)
		}
	}
	blobs := []any{map[string]any{"bytes": network}}
	local := append(occurrenceTestPaint(1, 0, 0, 1), occurrenceTestPaint(0, 0, 1, 1)...)
	patch := map[string]any{
		"fillPaints": occurrenceTestPaint(0, 1, 0, 1),
		"vectorData": map[string]any{
			"vectorNetworkBlob": uint32(0), "normalizedSize": map[string]any{"x": float32(26), "y": float32(10)},
			"styleOverrideTable": []any{
				map[string]any{"styleID": uint32(9), "styleIdForFill": map[string]any{"guid": occurrenceTestGUID(3)}},
				map[string]any{"styleID": uint32(2)},
				map[string]any{"styleID": uint32(11), "fillPaints": []any{}},
				map[string]any{"styleID": uint32(7), "fillPaints": local},
			},
		},
	}
	if len(fillStyles) != 0 {
		var fills []any
		for i, id := range fillStyles {
			fills = append(fills, map[string]any{"styleID": id, "commandsBlob": uint32(len(blobs)), "windingRule": "NONZERO"})
			blobs = append(blobs, occurrenceTestRectBlob(bounds[i][0], 0, bounds[i][1], 10))
		}
		patch["fillGeometry"] = fills
	}
	if strokeStyle != 0 {
		patch["strokePaints"] = occurrenceTestPaint(1, 0, 0, 1)
		patch["strokeWeight"] = float32(1)
		patch["strokeGeometry"] = []any{map[string]any{"styleID": strokeStyle, "commandsBlob": uint32(len(blobs))}}
		blobs = append(blobs, occurrenceTestRectBlob(0, 0, 26, 10))
	}
	vector := occurrenceTestLayer(2, 1, "VECTOR", 0, 0, 26, 10, patch)
	style := occurrenceTestLayer(3, 1, "RECTANGLE", 0, 0, 1, 1, map[string]any{
		"styleType": "FILL", "fillPaints": occurrenceTestPaint(1, 1, 0, 1),
	})
	return occurrenceTestDocument(t, blobs, vector, style)
}

func TestNativeOpenVectorFillLeavesPlacedStroke(t *testing.T) {
	var network []byte
	// Two vertices, one vertical segment and zero regions. Tangents are zero.
	for _, value := range []uint32{2, 1, 0, 0, 0, 0, 0, 0, math.Float32bits(8), 0, 0, 0, 0, 1, 0, 0} {
		network = binary.LittleEndian.AppendUint32(network, value)
	}
	patch := map[string]any{
		"vectorData": map[string]any{"vectorNetworkBlob": uint32(0), "normalizedSize": map[string]any{"x": float32(0), "y": float32(8)}},
		"fillPaints": occurrenceTestPaint(1, 0, 0, 1), "fillGeometry": occurrenceTestOutline(1),
		"strokePaints": occurrenceTestPaint(0, 0, 1, 1), "strokeGeometry": occurrenceTestOutline(2),
		"strokeWeight": float32(2), "strokeAlign": "CENTER",
	}
	vector := occurrenceTestLayer(3, 2, "VECTOR", 5, 1, 0, 8, patch)
	symbol := occurrenceTestLayer(2, 1, "SYMBOL", 0, 0, 10, 10, nil)
	placed := occurrenceTestLayer(4, 1, "INSTANCE", 0, 0, 10, 10, map[string]any{
		"symbolData": occurrenceTestSymbol(2), "derivedSymbolData": []any{map[string]any{
			"guidPath": occurrenceTestPath(3), "fillGeometry": occurrenceTestOutline(1), "strokeGeometry": occurrenceTestOutline(2),
		}},
	})
	blobs := []any{map[string]any{"bytes": network}, map[string]any{"bytes": []byte{}}, occurrenceTestRectBlob(-1, 0, 1, 8)}
	doc := occurrenceTestDocument(t, blobs, symbol, vector, placed)
	view := Viewport{Bounds: figcodec.Bounds{Width: 10, Height: 10}, Width: 10, Height: 10}
	img := occurrenceTestRaster(t, cornerTestRenderer(t), doc, view, 4)
	assertCornerPixel(t, img, 5, 5, color.RGBA{0, 0, 255, 255})
	assertCornerPixel(t, img, 2, 5, color.RGBA{255, 255, 255, 255})

	// A curved open segment can enclose a fill when closed, so an empty cache alone is insufficient.
	binary.LittleEndian.PutUint32(network[11*4:], math.Float32bits(4))
	doc = occurrenceTestDocument(t, blobs, symbol, vector, placed)
	if _, err := Frame(t.Context(), doc, figcodec.ID{Local: 4}, view); err == nil {
		t.Fatal("curved segment without a verified fill should require its outline")
	}
}
