//go:build gofig_native && cgo

package preview

import (
	"github.com/godeps/gofig/internal/testfixture"

	"bytes"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	figcodec "github.com/godeps/gofig/codec"
	figrender "github.com/godeps/gofig/render"
)

// 两个连续蒙版共同限制后续红色矩形，半透明亮度蒙版比透明度蒙版再乘一次透明度。
func TestConsecutiveAlphaAndLuminanceMasks(t *testing.T) {
	font := os.Getenv("GOFIG_TEST_FONT")
	if font == "" {
		t.Skip("设置 GOFIG_TEST_FONT 以绘制蒙版")
	}
	r, err := figrender.NewRenderer([]string{font})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	builder := frameBuilder{frame: figrender.Frame{Width: 40, Height: 10, BackgroundARGB: 0xffffffff}}
	var group paintMasks
	add := func(mask string, x, width float32, argb uint32) {
		t.Helper()
		n := figcodec.Node{IsMask: mask != "", MaskType: mask, Visible: true}
		err := group.paint(&builder, n, func() error {
			builder.frame.Draws = append(builder.frame.Draws, figrender.Draw{Op: figrender.Rectangle,
				Transform: [6]float32{1, 0, x, 0, 1, 0}, Width: width, Height: 10, ARGB: argb})
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	add("ALPHA", 0, 10, 0x80ffffff)
	add("LUMINANCE", 10, 10, 0x80ffffff)
	add("", 0, 30, 0xffff0000)
	add("ALPHA", 30, 10, 0xffffffff)
	add("", 0, 40, 0xff0000ff)
	add("ALPHA", 20, 10, 0xff000000)
	group.finish(&builder)
	pixels, err := r.PNG(t.Context(), builder.frame)
	if err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(bytes.NewReader(pixels))
	if err != nil {
		t.Fatal(err)
	}
	for x, want := range map[int]color.RGBA{
		5: {R: 255, G: 127, B: 127, A: 255}, 15: {R: 255, G: 191, B: 191, A: 255},
		25: {R: 255, G: 255, B: 255, A: 255}, 35: {B: 255, A: 255},
	} {
		if got := color.RGBAModel.Convert(img.At(x, 5)); got != want {
			t.Errorf("位置 %d 的蒙版像素 %v，需要 %v", x, got, want)
		}
	}
}

// Material 3 的椭圆蒙版包住实际图像，更改蒙版透明度只能影响覆盖区域。
func TestMaterialMaskEditReopen(t *testing.T) {
	ctx := t.Context()
	font := os.Getenv("GOFIG_TEST_FONT")
	if font == "" {
		t.Skip("设置 GOFIG_TEST_FONT 以绘制蒙版")
	}
	r, err := figrender.NewRenderer([]string{font})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	f, err := os.Open(testfixture.Require(t, filepath.Join("..", "testdata", "fixtures", "material3.fig")))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	stat, err := f.Stat()
	if err != nil {
		t.Fatal(err)
	}
	a, err := figcodec.OpenArchive(f, stat.Size())
	if err != nil {
		t.Fatal(err)
	}
	doc, err := figcodec.OpenDocument(ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	mask := figcodec.ID{Session: 52999, Local: 30228}
	n, ok := doc.Node(mask)
	if !ok || !n.IsMask || n.Kind != "ELLIPSE" {
		t.Fatalf("真实椭圆蒙版缺失: %+v", n)
	}
	parent, ok := doc.Node(n.Parent)
	if !ok || len(parent.Children) != 2 {
		t.Fatal("真实蒙版同级图层缺失")
	}
	trans, _ := doc.WorldTransform(parent.ID)
	view := Viewport{Bounds: figcodec.Bounds{X: trans[2], Y: trans[5], Width: parent.Width, Height: parent.Height}, Width: 100, Height: 100}
	pixels := func(d *figcodec.Document) ([]byte, color.RGBA) {
		t.Helper()
		fr, e := Frame(ctx, d, parent.ID, view)
		if e != nil {
			t.Fatal(e)
		}
		b, e := r.PNG(ctx, fr)
		if e != nil {
			t.Fatal(e)
		}
		im, e := png.Decode(bytes.NewReader(b))
		if e != nil {
			t.Fatal(e)
		}
		if c := color.RGBAModel.Convert(im.At(10, 10)); c != (color.RGBA{255, 255, 255, 255}) {
			t.Fatalf("椭圆以外错误绘制: %v", c)
		}
		return b, color.RGBAModel.Convert(im.At(50, 50)).(color.RGBA)
	}
	_, before := pixels(doc)
	if before.R < 200 || before.G > 35 || before.B > 40 {
		t.Fatalf("真实图像中心失去红色: %v", before)
	}
	opacity := float32(.5)
	if err := doc.SetGeometry(ctx, mask, figcodec.GeometryChange{Opacity: &opacity}); err != nil {
		t.Fatal(err)
	}
	edited, after := pixels(doc)
	for i, component := range []uint8{after.R, after.G, after.B} {
		old := []uint8{before.R, before.G, before.B}[i]
		mid := (int(old) + 255) / 2
		if int(component) < mid-1 || int(component) > mid+1 {
			t.Fatalf("半透明蒙版混合错误: %v -> %v", before, after)
		}
	}
	var save bytes.Buffer
	if err := doc.Write(ctx, &save); err != nil {
		t.Fatal(err)
	}
	archive, err := figcodec.OpenArchive(bytes.NewReader(save.Bytes()), int64(save.Len()))
	if err != nil {
		t.Fatal(err)
	}
	reopened, err := figcodec.OpenDocument(ctx, archive)
	if err != nil {
		t.Fatal(err)
	}
	n, _ = reopened.Node(mask)
	if !n.IsMask || n.Opacity != opacity {
		t.Fatal("重开后丢失蒙版或透明度")
	}
	out, _ := pixels(reopened)
	if !bytes.Equal(edited, out) {
		t.Fatal("重开后蒙版像素改变")
	}
}
