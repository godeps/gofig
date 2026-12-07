package preview

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"testing"

	figcodec "github.com/godeps/gofig/codec"
	figrender "github.com/godeps/gofig/render"
)

func TestPathImagePaintKeepsSamplingModes(t *testing.T) {
	var encoded bytes.Buffer
	pixel := image.NewRGBA(image.Rect(0, 0, 2, 2))
	pixel.SetRGBA(0, 0, color.RGBA{R: 255, A: 255})
	if err := png.Encode(&encoded, pixel); err != nil {
		t.Fatal(err)
	}
	network := &figcodec.VectorNetwork{
		Vertices: []figcodec.VectorVertex{
			{VectorPoint: figcodec.VectorPoint{X: 0, Y: 0}},
			{VectorPoint: figcodec.VectorPoint{X: 20, Y: 0}},
			{VectorPoint: figcodec.VectorPoint{X: 20, Y: 10}},
			{VectorPoint: figcodec.VectorPoint{X: 0, Y: 10}},
		},
		Segments: []figcodec.VectorSegment{{Start: 0, End: 1}, {Start: 1, End: 2}, {Start: 2, End: 3}, {Start: 3, End: 0}},
		Regions:  []figcodec.VectorRegion{{WindingRule: "NONZERO", Loops: [][]uint32{{0, 1, 2, 3}}}},
	}
	crop := [6]float32{.5, 0, .25, 0, .75, .1}
	for _, test := range []struct {
		name string
		mode string
		fit  figrender.ImageFit
		crop *[6]float32
	}{
		{name: "fill", mode: "FILL", fit: figrender.ImageFill},
		{name: "fit", mode: "FIT", fit: figrender.ImageContain},
		{name: "tile", mode: "TILE", fit: figrender.ImageTile},
		{name: "crop", mode: "CROP", fit: figrender.ImageFill, crop: &crop},
	} {
		t.Run(test.name, func(t *testing.T) {
			doc, err := figcodec.NewDocument(t.Context(), "路径图片")
			if err != nil {
				t.Fatal(err)
			}
			paint := figcodec.Paint{
				Kind: "IMAGE", Visible: true, Opacity: .6, ImageMode: test.mode,
				ImageTransform: test.crop, ImageRotation: 15,
			}
			if test.mode == "TILE" {
				paint.ImageScale = .5
			}
			id, err := doc.AddLayer(t.Context(), figcodec.LayerSpec{
				Parent: doc.Pages()[0], Kind: "VECTOR", Bounds: figcodec.Bounds{Width: 20, Height: 10}, Vector: network,
				Visual: figcodec.LayerVisual{Fills: []figcodec.LayerPaint{{Paint: paint, ImageData: encoded.Bytes()}}},
			})
			if err != nil {
				t.Fatal(err)
			}
			frame, err := Frame(t.Context(), doc, id, Viewport{
				Bounds: figcodec.Bounds{Width: 20, Height: 10}, Width: 20, Height: 10,
			})
			if err != nil {
				t.Fatal(err)
			}
			if len(frame.Draws) != 1 {
				t.Fatalf("路径图片绘制数 = %d", len(frame.Draws))
			}
			draw := frame.Draws[0]
			if draw.Op != figrender.Path || !bytes.Equal(draw.PaintImage, encoded.Bytes()) || draw.ImageFit != test.fit ||
				draw.ARGB>>24 != 153 || draw.ImageTurn != 15 || (draw.ImageCrop == nil) != (test.crop == nil) ||
				test.crop != nil && *draw.ImageCrop != *test.crop {
				t.Fatalf("路径图片取样参数不符: %+v", draw)
			}
		})
	}
}
