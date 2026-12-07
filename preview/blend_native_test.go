//go:build gofig_native && cgo

package preview

import (
	"github.com/godeps/gofig/internal/testfixture"

	"bytes"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"testing"

	figcodec "github.com/godeps/gofig/codec"
	figrender "github.com/godeps/gofig/render"
)

// Material 原稿用 DIFFERENCE 填充覆盖真实图片，按未混色图片的颜色独立计算目标像素。
func TestMaterialDifferenceFillSurvivesEdit(t *testing.T) {
	font := os.Getenv("GOFIG_TEST_FONT")
	if font == "" {
		t.Skip("设置 GOFIG_TEST_FONT 以绘制真实图片")
	}
	r, err := figrender.NewRenderer([]string{font})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	ctx := t.Context()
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
	d, err := figcodec.OpenDocument(ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	id := figcodec.ID{Session: 54727, Local: 23625}
	render := func(fr figrender.Frame) ([]byte, color.RGBA) {
		t.Helper()
		out, e := r.PNG(ctx, fr)
		if e != nil {
			t.Fatal(e)
		}
		img, e := png.Decode(bytes.NewReader(out))
		if e != nil {
			t.Fatal(e)
		}
		return out, color.RGBAModel.Convert(img.At(64, 24)).(color.RGBA)
	}
	check := func(doc *figcodec.Document) []byte {
		t.Helper()
		n, found := doc.Node(id)
		if !found {
			t.Fatal("缺少真实差值混合图层")
		}
		paints, e := figcodec.NewStyleResolver(doc).Paints(ctx, id, false)
		if e != nil || len(paints) != 2 || paints[1].BlendMode != "DIFFERENCE" {
			t.Fatalf("源颜料不符: %+v %v", paints, e)
		}
		tr, _ := doc.WorldTransform(id)
		fr, e := Frame(ctx, doc, id, Viewport{Bounds: figcodec.Bounds{X: tr[2], Y: tr[5], Width: n.Width, Height: n.Height}, Width: 128, Height: 48})
		if e != nil {
			t.Fatal(e)
		}
		imageFrame := fr
		imageFrame.Draws = nil
		for _, draw := range fr.Draws {
			if draw.Op == figrender.Image {
				imageFrame.Draws = append(imageFrame.Draws, draw)
			}
		}
		if len(imageFrame.Draws) != 1 {
			t.Fatalf("需要一层真实图片，得到 %d", len(imageFrame.Draws))
		}
		_, bg := render(imageFrame)
		out, got := render(fr)
		source := paints[1].Color
		for _, sample := range []struct {
			back, actual uint8
			front        float32
		}{{bg.R, got.R, source.R}, {bg.G, got.G, source.G}, {bg.B, got.B, source.B}} {
			difference := math.Abs(float64(sample.back) - math.Round(float64(sample.front)*255))
			want := math.Round(difference*float64(n.Opacity) + 255*(1-float64(n.Opacity)))
			if math.Abs(float64(sample.actual)-want) > 2 {
				t.Fatalf("源图像 %v，差值混合像素 %v，通道应为 %.0f", bg, got, want)
			}
		}
		return out
	}
	before := check(d)
	opacity := float32(.5)
	if err = d.SetGeometry(ctx, id, figcodec.GeometryChange{Opacity: &opacity}); err != nil {
		t.Fatal(err)
	}
	edited := check(d)
	if bytes.Equal(before, edited) {
		t.Fatal("透明度修改未影响实际混色图层")
	}
	var saved bytes.Buffer
	if err = d.Write(ctx, &saved); err != nil {
		t.Fatal(err)
	}
	archive, err := figcodec.OpenArchive(bytes.NewReader(saved.Bytes()), int64(saved.Len()))
	if err != nil {
		t.Fatal(err)
	}
	reopened, err := figcodec.OpenDocument(ctx, archive)
	if err != nil {
		t.Fatal(err)
	}
	if again := check(reopened); !bytes.Equal(again, edited) {
		t.Fatal("写回重开后混色像素变化")
	}
}
