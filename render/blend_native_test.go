//go:build gofig_native && cgo

package render

import (
	"bytes"
	"image/color"
	"image/png"
	"os"
	"testing"
)

// 预期颜色来自仓内 blend.ts 的 CanvasKit 0.41.1 输出，源颜料含部分透明度。
func TestFIGPaintBlendPixels(t *testing.T) {
	font := os.Getenv("GOFIG_TEST_FONT")
	if font == "" {
		t.Skip("设置 GOFIG_TEST_FONT 以执行 Skia 混色测试")
	}
	r, err := NewRenderer([]string{font})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	for _, tc := range []struct {
		name string
		want color.RGBA
	}{
		{"NORMAL", color.RGBA{149, 80, 114, 255}},
		{"DARKEN", color.RGBA{12, 80, 114, 255}},
		{"MULTIPLY", color.RGBA{12, 60, 114, 255}},
		{"COLOR_BURN", color.RGBA{5, 44, 217, 255}},
		{"LIGHTEN", color.RGBA{149, 112, 249, 255}},
		{"SCREEN", color.RGBA{150, 132, 249, 255}},
		{"COLOR_DODGE", color.RGBA{120, 132, 253, 255}},
		{"OVERLAY", color.RGBA{18, 76, 246, 255}},
		{"SOFT_LIGHT", color.RGBA{28, 92, 246, 255}},
		{"HARD_LIGHT", color.RGBA{140, 76, 129, 255}},
		{"DIFFERENCE", color.RGBA{142, 76, 233, 255}},
		{"EXCLUSION", color.RGBA{143, 116, 234, 255}},
		{"HUE", color.RGBA{150, 69, 101, 255}},
		{"SATURATION", color.RGBA{17, 111, 240, 255}},
		{"COLOR", color.RGBA{142, 73, 107, 255}},
		{"LUMINOSITY", color.RGBA{22, 119, 253, 255}},
		{"LINEAR_BURN", color.RGBA{2, 0, 111, 255}},
		{"LINEAR_DODGE", color.RGBA{156, 148, 255, 255}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mode, ok := ParseBlendMode(tc.name)
			if !ok {
				t.Fatal("缺少合成模式")
			}
			f := Frame{Width: 4, Height: 4, BackgroundARGB: 0xff0c70f9, Draws: []Draw{{Op: Rectangle, Transform: [6]float32{1, 0, 0, 0, 1, 0}, Width: 4, Height: 4, ARGB: 0x9aef3b1a, Blend: mode}}}
			data, err := r.PNG(t.Context(), f)
			if err != nil {
				t.Fatal(err)
			}
			im, err := png.Decode(bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			got := color.RGBAModel.Convert(im.At(1, 1)).(color.RGBA)
			for _, pair := range [][2]uint8{{got.R, tc.want.R}, {got.G, tc.want.G}, {got.B, tc.want.B}, {got.A, tc.want.A}} {
				delta := int(pair[0]) - int(pair[1])
				if delta < -2 || delta > 2 {
					t.Fatalf("混色像素 %v，需要 %v", got, tc.want)
				}
			}
		})
	}
	if _, ok := ParseBlendMode("unknown"); ok {
		t.Fatal("未知混合模式被接受")
	}
}
