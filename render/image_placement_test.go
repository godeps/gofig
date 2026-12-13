package render

import (
	"image"
	"image/color"
	"testing"
)

func TestDrawImagePlacement(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 80, 40))
	for y := range 40 {
		for x := range 80 {
			src.SetRGBA(x, y, color.RGBA{uint8(x * 3), 0, 0, 255})
		}
	}
	for _, c := range []struct {
		op          Draw
		first       int
		transparent bool
	}{
		{Draw{}, 60, false}, {Draw{ImageFit: ImageContain}, 0, true},
		{Draw{ImageCrop: &[6]float32{1, 0, 0, 0, 1, 0}}, 0, false},
		{Draw{ImageCrop: &[6]float32{.5, 0, .5, 0, 1, 0}}, 120, false},
	} {
		dst := image.NewRGBA(image.Rect(0, 0, 60, 60))
		if err := DrawImagePlacement(dst, image.Rect(10, 10, 50, 50), src, c.op); err != nil {
			t.Fatal(err)
		}
		v := int(dst.RGBAAt(10, 30).R)
		if v < c.first-4 || v > c.first+4 || dst.RGBAAt(9, 30).A != 0 || (dst.RGBAAt(30, 11).A == 0) != c.transparent {
			t.Fatalf("incorrect placement %v %v", c, v)
		}
	}
}
