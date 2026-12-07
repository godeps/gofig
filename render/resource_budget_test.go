package render

import (
	"strings"
	"testing"
)

func TestFrameChargesIndependentResourceSpans(t *testing.T) {
	const size = 56 << 20
	storage := make([]byte, size+2)
	repeated := Draw{Op: Image, Encoded: storage[:size]}
	f := Frame{Width: 8, Height: 8, Draws: []Draw{repeated, repeated, repeated}}
	if err := f.validate(t.Context()); err != nil {
		t.Fatalf("共享同一图片不应重复保留: %v", err)
	}
	f.Draws[1].Encoded = storage[1 : size+1]
	f.Draws[2].Encoded = storage[2 : size+2]
	if err := f.validate(t.Context()); err == nil || !strings.Contains(err.Error(), "素材超限") {
		t.Fatalf("不同资源区间必须各自计入素材预算: %v", err)
	}
}

func TestFrameAcceptsTextShaderPaints(t *testing.T) {
	base := Draw{
		Op: Text, Transform: [6]float32{1, 0, 0, 0, 1, 0}, Width: 120, Height: 32,
		Characters: "Paint", FontFamily: "Inter", FontSize: 24, ARGB: 0xff000000,
	}
	gradient := base
	gradient.Gradient = &Gradient{Kind: GradientLinear, Transform: [6]float32{1, 0, 0, 0, 1, 0}, Stops: []GradientStop{
		{Position: 0, ARGB: 0xffff0000}, {Position: 1, ARGB: 0xff0000ff},
	}}
	image := base
	image.PaintImage = []byte("encoded image")
	for _, draw := range []Draw{gradient, image} {
		if err := (Frame{Width: 120, Height: 32, Draws: []Draw{draw}}).validate(t.Context()); err != nil {
			t.Fatalf("有效的文字 shader 被拒绝: %v", err)
		}
	}
}
