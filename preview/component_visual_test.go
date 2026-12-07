//go:build gofig_native && cgo

package preview

import (
	"bytes"
	"image/color"
	"testing"

	figcodec "github.com/godeps/gofig/codec"
	"github.com/godeps/gofig/prepare"
	figrender "github.com/godeps/gofig/render"
)

func TestOccurrenceCornerStrokeWithPlacedFrame(t *testing.T) {
	blue, red := occurrenceTestPaint(0, 0, 1, 1), occurrenceTestPaint(1, 0, 0, 1)
	master := occurrenceTestLayer(2, 1, "SYMBOL", 0, 0, 20, 20, map[string]any{
		"fillPaints": blue, "strokePaints": red, "strokeAlign": "INSIDE", "strokeWeight": float32(1),
	})
	override := map[string]any{
		"guidPath": occurrenceTestPath(2), "cornerRadius": float32(6), "strokeWeight": float32(2),
		"strokeJoin": "ROUND", "strokeCap": "ROUND", "rectangleCornerRadiiIndependent": true,
		"rectangleTopRightCornerRadius": float32(0), "cornerSmoothing": float32(.5),
	}
	placed := occurrenceTestLayer(3, 1, "INSTANCE", 2, 2, 24, 20, map[string]any{"symbolData": occurrenceTestSymbol(2, override)})
	doc := occurrenceTestDocument(t, nil, master, placed)
	if err := prepare.CheckCompatibility(t.Context(), doc); err != nil {
		t.Fatal(err)
	}
	renderer := cornerTestRenderer(t)
	view := Viewport{Bounds: figcodec.Bounds{Width: 28, Height: 24}, Width: 28, Height: 24}
	raster := occurrenceTestRaster(t, renderer, doc, view, 3)
	assertCornerPixel(t, raster, 2, 2, color.RGBA{255, 255, 255, 255})
	assertCornerPixel(t, raster, 24, 3, color.RGBA{255, 0, 0, 255})
	assertCornerPixel(t, raster, 13, 3, color.RGBA{255, 0, 0, 255})
	assertCornerPixel(t, raster, 13, 5, color.RGBA{0, 0, 255, 255})
}

func TestGoldScaledOccurrencePNGSaveReopen(t *testing.T) {
	ctx := t.Context()
	doc := openSizingFixture(t, "gold-preview.fig")
	root := sizingID(t, "1:3503")
	renderer := cornerTestRenderer(t)
	view := sizingViewport(t, doc, root, 400, 44)
	encode := func(doc *figcodec.Document) []byte {
		t.Helper()
		frame, err := Frame(ctx, doc, root, view)
		if err != nil {
			t.Fatal(err)
		}
		image, err := renderer.PNG(ctx, frame)
		if err != nil {
			t.Fatal(err)
		}
		return image
	}
	before := encode(doc)
	shift := float32(2)
	if _, err := doc.SetInstanceChildGeometry(ctx, "1:3503/1:1909/1:1820/1:936/1:768/1:727", figcodec.GeometryChange{X: &shift}); err != nil {
		t.Fatal(err)
	}
	after := encode(doc)
	if bytes.Equal(before, after) || !bytes.Equal(after, encode(saveSizingFixture(t, doc))) {
		t.Fatal("头像移动应改变 Gold 选区像素，保存重开后像素应保持一致")
	}
}

func TestRealOccurrenceChildGeometryPNGSaveReopen(t *testing.T) {
	for _, sample := range []struct {
		file, root, child string
		ink               uint32
	}{
		{"gold-preview.fig", "1:3471", "1:37", 0xff0acf83},
		{"material3.fig", "56576:34608", "54626:27715", 0},
	} {
		t.Run(sample.file, func(t *testing.T) {
			ctx := t.Context()
			renderer := cornerTestRenderer(t)
			doc := openSizingFixture(t, sample.file)
			root, child := sizingID(t, sample.root), sizingID(t, sample.child)
			view := sizingViewport(t, doc, root, 40, 40)
			initial, err := Frame(ctx, doc, root, view)
			if err != nil {
				t.Fatal(err)
			}
			baseline, err := renderer.PNG(ctx, initial)
			if err != nil {
				t.Fatal(err)
			}
			source, _ := doc.Node(child)
			path := sample.root + "/" + sample.child
			var start float32
			if err := doc.WalkInstance(ctx, root, func(o figcodec.InstanceOccurrence, children func() error) error {
				if o.Path == path {
					start = o.Layer.Transform[2]
				}
				return children()
			}); err != nil {
				t.Fatal(err)
			}
			const shift = 2
			next := start + shift
			count := 0
			// 手工参照只平移指定的矢量绘制，选区及其他路径保持原坐标。
			for i := range initial.Draws {
				draw := &initial.Draws[i]
				if draw.Op == figrender.Path && (sample.ink == 0 || draw.ARGB == sample.ink) {
					draw.Transform[2] += shift
					count++
				}
			}
			if count != 1 {
				t.Fatalf("手工参照需匹配单一原稿矢量: %d", count)
			}
			want, err := renderer.PNG(ctx, initial)
			if err != nil || bytes.Equal(want, baseline) {
				t.Fatalf("手工参照未改变 PNG: %v", err)
			}
			if _, err := doc.SetInstanceChildGeometry(ctx, path, figcodec.GeometryChange{X: &next}); err != nil {
				t.Fatal(err)
			}
			check := func(doc *figcodec.Document) []byte {
				t.Helper()
				frame, err := Frame(ctx, doc, root, view)
				if err != nil {
					t.Fatal(err)
				}
				encoded, err := renderer.PNG(ctx, frame)
				if err != nil || !bytes.Equal(encoded, want) {
					t.Fatalf("实例子层 PNG 与手工矢量参照不同: %v", err)
				}
				found, _ := doc.Node(child)
				if found.Transform != source.Transform || found.Width != source.Width || found.Height != source.Height {
					t.Fatalf("实例编辑改写了原稿矢量: %+v", found)
				}
				return encoded
			}
			edited := check(doc)
			doc = saveSizingFixture(t, doc)
			if !bytes.Equal(edited, check(doc)) {
				t.Fatal("实例子层的 PNG 保存重开后改变")
			}
		})
	}
}
