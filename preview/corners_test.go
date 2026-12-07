//go:build gofig_native && cgo

package preview

import (
	"github.com/godeps/gofig/internal/testfixture"

	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	figcodec "github.com/godeps/gofig/codec"
	"github.com/godeps/gofig/prepare"
	figrender "github.com/godeps/gofig/render"
)

func TestNativeMaterial3RectangleCorners(t *testing.T) {
	renderer := cornerTestRenderer(t)
	file, err := os.Open(testfixture.Require(t, filepath.Join("..", "testdata", "fixtures", "material3.fig")))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	size, err := file.Stat()
	if err != nil {
		t.Fatal(err)
	}
	archive, err := figcodec.OpenArchive(file, size.Size())
	if err != nil {
		t.Fatal(err)
	}
	doc, err := figcodec.OpenDocument(t.Context(), archive)
	if err != nil {
		t.Fatal(err)
	}
	white := color.RGBA{255, 255, 255, 255}
	for _, tc := range []struct {
		id        figcodec.ID
		radii     [4]float32
		smoothing float32
		ink       color.RGBA
	}{
		{figcodec.ID{Session: 51852, Local: 7690}, [4]float32{100, 100, 0, 0}, 0, color.RGBA{103, 80, 164, 255}},
		{figcodec.ID{Session: 58548, Local: 7209}, [4]float32{12, 12, 12, 12}, .48, color.RGBA{232, 222, 248, 255}},
	} {
		t.Run(tc.id.String(), func(t *testing.T) {
			node, found := doc.Node(tc.id)
			if !found || !node.IndependentCorners || node.ResolvedCornerRadii() != tc.radii || node.CornerSmoothing != tc.smoothing {
				t.Fatalf("Material 3 源圆角不符: %+v", node)
			}
			png := cornerTestPNG(t, renderer, doc, tc.id)
			assertCornerPixel(t, png, 32, 32, white)
			assertCornerPixel(t, png, png.Bounds().Dx()/2, 34, tc.ink)
		})
	}
}

func TestNativeSmoothedCornersShareOutline(t *testing.T) {
	renderer := cornerTestRenderer(t)
	ctx := t.Context()
	white, blue, red := color.RGBA{255, 255, 255, 255}, color.RGBA{32, 128, 224, 255}, color.RGBA{255, 0, 0, 255}
	bitmap := image.NewRGBA(image.Rect(0, 0, 1, 1))
	bitmap.SetRGBA(0, 0, blue)
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, bitmap); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"circular", "smooth", "clip", "image", "CENTER", "INSIDE", "OUTSIDE"} {
		t.Run(mode, func(t *testing.T) {
			doc, err := figcodec.NewDocument(ctx, "圆角")
			if err != nil {
				t.Fatal(err)
			}
			bounds := figcodec.Bounds{Width: 120, Height: 80}
			spec := figcodec.LayerSpec{Parent: doc.Pages()[0], Kind: "RECTANGLE", Bounds: bounds, Radius: 12}
			switch mode {
			case "clip":
				spec.Kind, spec.Clips = "FRAME", true
			case "image":
				spec.Image = encoded.Bytes()
			default:
				spec.Solid = &figcodec.Color{R: 32.0 / 255, G: 128.0 / 255, B: 224.0 / 255, A: 1}
			}
			id, err := doc.AddLayer(ctx, spec)
			if err != nil {
				t.Fatal(err)
			}
			if mode == "clip" {
				if _, err := doc.AddLayer(ctx, figcodec.LayerSpec{Parent: id, Kind: "RECTANGLE", Bounds: bounds, Image: encoded.Bytes()}); err != nil {
					t.Fatal(err)
				}
			}
			tl, br, bl, smoothing := float32(28), float32(32), float32(0), float32(.75)
			if mode == "circular" {
				smoothing = 0
			}
			if err := doc.SetGeometry(ctx, id, figcodec.GeometryChange{
				CornerRadii: [4]*float32{&tl, nil, &br, &bl}, CornerSmoothing: &smoothing,
			}); err != nil {
				t.Fatal(err)
			}
			switch mode {
			case "CENTER", "INSIDE", "OUTSIDE":
				weight := float32(6)
				if err := doc.SetSolidStroke(ctx, id, figcodec.Color{R: 1, A: 1}, &weight, &mode); err != nil {
					t.Fatal(err)
				}
			}
			if err := prepare.CheckCompatibility(ctx, doc); err != nil {
				t.Fatalf("普通矩形和裁切容器应进入原生画布: %v", err)
			}
			img := cornerTestPNG(t, renderer, doc, id)
			assertCornerPixel(t, img, 272, 200, blue)
			// 样点取自 smooth-corners.ts 和 CanvasKit 的参考 PNG。
			switch mode {
			case "CENTER":
				assertCornerPixel(t, img, 272, 24, red)
				assertCornerPixel(t, img, 272, 32, red)
			case "INSIDE":
				assertCornerPixel(t, img, 272, 24, white)
				assertCornerPixel(t, img, 272, 48, red)
			case "OUTSIDE":
				assertCornerPixel(t, img, 272, 24, red)
				assertCornerPixel(t, img, 272, 32, blue)
			default:
				assertCornerPixel(t, img, 32, 32, white)
				assertCornerPixel(t, img, 32, 351, blue)
				if mode == "circular" {
					assertCornerPixel(t, img, 145, 32, blue)
				} else {
					assertCornerPixel(t, img, 145, 32, white)
				}
			}
		})
	}
}

func cornerTestRenderer(t *testing.T) *figrender.Renderer {
	t.Helper()
	font := os.Getenv("GOFIG_TEST_FONT")
	if font == "" {
		t.Skip("设置 GOFIG_TEST_FONT 以验证原生圆角绘制")
	}
	renderer, err := figrender.NewRenderer([]string{font})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(renderer.Close)
	return renderer
}

func cornerTestPNG(t *testing.T, renderer *figrender.Renderer, doc *figcodec.Document, id figcodec.ID) image.Image {
	t.Helper()
	node, _ := doc.Node(id)
	world, _ := doc.WorldTransform(id)
	bounds := figcodec.Bounds{X: world[2] - 8, Y: world[5] - 8, Width: node.Width + 16, Height: node.Height + 16}
	frame, err := Frame(t.Context(), doc, id, Viewport{Bounds: bounds, Width: int(bounds.Width) * 4, Height: int(bounds.Height) * 4})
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

func assertCornerPixel(t *testing.T, img image.Image, x, y int, expected color.RGBA) {
	t.Helper()
	if got := color.RGBAModel.Convert(img.At(x, y)); got != expected {
		t.Fatalf("像素 (%d, %d) = %v，预期 %v", x, y, got, expected)
	}
}
