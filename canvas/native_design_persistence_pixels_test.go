//go:build gofig_native && cgo

package canvas

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"testing"

	figcodec "github.com/godeps/gofig/codec"
	figpreview "github.com/godeps/gofig/preview"
	figrender "github.com/godeps/gofig/render"
)

func newDesignPixelSession(t *testing.T) *nativeSession {
	t.Helper()
	font := os.Getenv("GOFIG_TEST_FONT")
	if font == "" {
		t.Skip("设置 GOFIG_TEST_FONT 以运行静态 JSX 像素验收")
	}
	renderer, err := figrender.NewRenderer([]string{font})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(renderer.Close)
	return newDesignTestSession(t, Native{Renderer: renderer, Font: "DejaVu Sans"})
}

func renderDesignTestPNG(t *testing.T, s *nativeSession, doc *figcodec.Document, width, height int) ([]byte, image.Image) {
	t.Helper()
	ctx := t.Context()
	view := figpreview.NewLayoutView(doc, s.backend.Renderer)
	frame, err := view.SelectionFrame(ctx, []figcodec.ID{s.page}, figpreview.Viewport{
		Bounds: figcodec.Bounds{Width: float32(width), Height: float32(height)}, Width: width, Height: height,
	})
	if err != nil {
		t.Fatal(err)
	}
	data, err := s.backend.Renderer.PNG(ctx, frame)
	if err != nil {
		t.Fatal(err)
	}
	result, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	return data, result
}

func TestRenderStaticJSXShapePixelsAfterReopen(t *testing.T) {
	s := newDesignPixelSession(t)
	ids := renderDesignTest(t, s, `<Line x={10} y={16} w={32} h={0} stroke="#0000ff" strokeWidth={6}/>
	<Star x={10} y={25} w={50} h={48} pointCount={5} innerRadius={.5} bg="#d40000"/>
	<Polygon x={66} y={25} w={50} h={48} points={3} bg="#008000"/>
	<Vector x={124} y={24} d="M0 0 H48 V48 H0 Z M12 12 H36 V36 H12 Z"
	  fillRule="evenodd" stroke="purple" strokeAlign="inside" strokeWidth={4} bg="#ffaa00"/>
	<Vector x={10} y={84} d="M0 4 H30 M42 4 H72" stroke="black" strokeWidth={4}/>`)
	reopened := reopenDesignTest(t, s.doc)
	for _, id := range ids[3:] {
		strokes, err := reopened.Geometry(t.Context(), id, true)
		if err != nil || len(strokes) == 0 || len(strokes[0].Commands) == 0 {
			t.Fatalf("矢量 %s 缺少保存的描边轮廓: %+v %v", id, strokes, err)
		}
	}
	original, _ := renderDesignTestPNG(t, s, s.doc, 180, 100)
	saved, pixels := renderDesignTestPNG(t, s, reopened, 180, 100)
	if !bytes.Equal(original, saved) {
		t.Fatal("FIG 重新打开后形状像素发生变化")
	}
	for _, sample := range []struct {
		x, y int
		want color.NRGBA
	}{
		{24, 12, color.NRGBA{0, 0, 255, 255}},
		{35, 49, color.NRGBA{212, 0, 0, 255}},
		{91, 49, color.NRGBA{0, 128, 0, 255}},
		{125, 31, color.NRGBA{128, 0, 128, 255}},
		{130, 31, color.NRGBA{255, 170, 0, 255}},
		{148, 48, color.NRGBA{255, 255, 255, 255}},
		{18, 86, color.NRGBA{0, 0, 0, 255}},
		{46, 86, color.NRGBA{255, 255, 255, 255}},
		{62, 86, color.NRGBA{0, 0, 0, 255}},
	} {
		got := color.NRGBAModel.Convert(pixels.At(sample.x, sample.y))
		if got != sample.want {
			t.Errorf("像素 (%d, %d) = %v，期望 %v", sample.x, sample.y, got, sample.want)
		}
	}
}

func TestRenderStaticJSXWrapFillAndTextGeometry(t *testing.T) {
	s := newDesignPixelSession(t)
	roots := renderDesignTest(t, s, `<Frame name="Wrapping" w={125} flex="row" wrap gap={6} rowGap={9} p={5}>
	  <Rectangle w={50} h={20} bg="red"/><Rectangle w={50} h={20} bg="green"/><Rectangle w={50} h={20} bg="blue"/>
	  <Rectangle x={5} y={0} w={3} h={2} bg="black"/>
	</Frame>
	<Frame name="Typesetting" x={140} width={155} flex="col" padding={10} gap={5}>
	  <Text width="fill" font="DejaVu Sans" size={16} lineHeight={20}>A series of words that wraps into three or more lines at this width</Text>
	  <Rectangle w="fill" h={8} bg="black"/>
	</Frame>
	<Frame x={310} w={90} h={40} flex="row" p={5} items="stretch">
	  <Rectangle w={16} h={11} bg="red"/><Rectangle x={25} w={16} h={6} bg="green"/>
	</Frame>`)
	doc := reopenDesignTest(t, s.doc)
	wrap, _ := doc.Node(roots[0])
	if wrap.Width != 125 || wrap.Height != 59 {
		t.Fatalf("换行容器尺寸为 %g × %g，期望 125 × 59", wrap.Width, wrap.Height)
	}
	for i, expected := range [][2]float32{{5, 5}, {61, 5}, {5, 34}, {5, 0}} {
		child, _ := doc.Node(wrap.Children[i])
		if child.Transform[2] != expected[0] || child.Transform[5] != expected[1] {
			t.Fatalf("换行项 %d 的保存坐标为 %v，期望 %v", i, child.Transform, expected)
		}
	}
	typeset, _ := doc.Node(roots[1])
	text, _ := doc.Node(typeset.Children[0])
	under, _ := doc.Node(typeset.Children[1])
	if text.Width != 135 || text.Height < 60 || text.TextFormat.AutoResize != "HEIGHT" ||
		under.Transform[5] != 15+text.Height || under.Width != 135 || typeset.Height != 33+text.Height {
		t.Fatalf("填充宽度或换行高度未正确写入: 文字 %g × %g，底栏 %g @ %g，容器高度 %g",
			text.Width, text.Height, under.Width, under.Transform[5], typeset.Height)
	}
	stretch, _ := doc.Node(roots[2])
	flow, _ := doc.Node(stretch.Children[0])
	absolute, _ := doc.Node(stretch.Children[1])
	if flow.LayoutAlign != "STRETCH" || flow.Height != 30 || flow.Transform[5] != 5 ||
		!absolute.LayoutAbsolute || absolute.Height != 6 || absolute.Transform[2] != 25 {
		t.Fatalf("交叉轴伸展未保存为流内子项的原生对齐: %+v %+v", flow, absolute)
	}
}
