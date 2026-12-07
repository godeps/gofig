//go:build gofig_native && cgo

package preview

import (
	"bytes"
	figcodec "github.com/godeps/gofig/codec"
	figrender "github.com/godeps/gofig/render"
	"image/color"
	"image/png"
	"testing"
)

func TestMaterialImageConvertsItsEmbeddedDisplayProfile(t *testing.T) {
	doc := openEffectFixture(t, "material3")
	ctx := t.Context()
	id := figcodec.ID{Session: 54727, Local: 23625}
	r := cornerTestRenderer(t)
	view := NewLayoutView(doc, r)
	m, _, err := view.WorldTransform(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	frame, err := Frame(ctx, doc, id, Viewport{Bounds: figcodec.Bounds{X: m[2], Y: m[5], Width: 1953, Height: 651}, Width: 960, Height: 320})
	if err != nil {
		t.Fatal(err)
	}
	var image figrender.Draw
	for _, draw := range frame.Draws {
		if draw.Op == figrender.Image {
			image = draw
			break
		}
	}
	if !image.ImageColorManaged || len(image.Encoded) != 510216 {
		t.Fatal("可见画布未使用含原始 ICC 的图片")
	}
	// 同一原图的固有尺寸，用 CanvasKit 和 LittleCMS 分别核实 sRGB 采样。
	image.Transform = [6]float32{1, 0, 0, 0, 1, 0}
	image.Width, image.Height = 960, 320
	image.ImageFit, image.ImageCrop, image.ImageTurn, image.ImageScale, image.ARGB = figrender.ImageFill, nil, 0, 1, 0xffffffff
	for _, s := range []struct {
		managed bool
		want    [3]uint8
	}{{true, [3]uint8{0, 188, 232}}, {false, [3]uint8{82, 186, 227}}} {
		image.ImageColorManaged = s.managed
		b, err := r.PNG(ctx, figrender.Frame{Width: 960, Height: 320, BackgroundARGB: 0xffffffff, Draws: []figrender.Draw{image}})
		if err != nil {
			t.Fatal(err)
		}
		result, err := png.Decode(bytes.NewReader(b))
		if err != nil {
			t.Fatal(err)
		}
		c := color.NRGBAModel.Convert(result.At(660, 215)).(color.NRGBA)
		if c.A != 255 || [3]uint8{c.R, c.G, c.B} != s.want {
			t.Fatalf("嵌入颜色配置处理(%t)后像素=%v，期望%v", s.managed, c, s.want)
		}
	}
}
