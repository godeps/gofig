//go:build gofig_native && cgo

package canvas

import (
	"bytes"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	figcodec "github.com/godeps/gofig/codec"
	figpreview "github.com/godeps/gofig/preview"
	figrender "github.com/godeps/gofig/render"
)

func TestCanvasRenderInlineTextMeasuresAndDrawsRuns(t *testing.T) {
	font := os.Getenv("GOFIG_TEST_FONT")
	if font == "" {
		t.Skip("设置 GOFIG_TEST_FONT 以验证原生文字")
	}
	renderer, err := figrender.NewRenderer([]string{font})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(renderer.Close)
	s := inlineTestSession(t)
	s.backend.Renderer = renderer
	s.spec.OutputDir = t.TempDir()
	plain := renderInlineTest(t, s, map[string]string{"jsx": `<Text font="DejaVu Sans" size={12}>small LARGE end</Text>`})
	id := renderInlineTest(t, s, map[string]string{
		"jsx": `<Text font="DejaVu Sans" size={12}>small ` +
			`<Span color="#ff0000" size={44}>LAR</Span><Span color="#0000ff" size={44}>GE</Span> end</Text>`,
	})
	if _, err := s.preview(""); err != nil {
		t.Fatal(err)
	}
	candidate, err := s.finalize()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(s.spec.OutputDir, candidate.Output.Path))
	if err != nil {
		t.Fatal(err)
	}
	archive, err := figcodec.OpenArchive(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		t.Fatal(err)
	}
	doc, err := figcodec.OpenDocument(t.Context(), archive)
	if err != nil {
		t.Fatal(err)
	}
	node, _ := doc.Node(id)
	control, _ := doc.Node(plain)
	if node.TextFormat.AutoResize != "WIDTH_AND_HEIGHT" || node.Height <= control.Height || node.Width <= control.Width {
		t.Fatalf("原生自动尺寸没有应用字符字号: 富文本 %g×%g，普通文字 %g×%g", node.Width, node.Height, control.Width, control.Height)
	}
	view := figpreview.NewLayoutView(doc, renderer)
	width, height := int(node.Width)+2, int(node.Height)+2
	frame, err := view.SelectionFrame(t.Context(), []figcodec.ID{id}, figpreview.Viewport{
		Bounds: figcodec.Bounds{Width: float32(width), Height: float32(height)}, Width: width, Height: height,
	})
	if err != nil {
		t.Fatal(err)
	}
	data, err := renderer.PNG(t.Context(), frame)
	if err != nil {
		t.Fatal(err)
	}
	result, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	var red, blue int
	bounds := result.Bounds()
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			pixel := color.NRGBAModel.Convert(result.At(x, y)).(color.NRGBA)
			switch pixel {
			case color.NRGBA{R: 255, A: 255}:
				red++
			case color.NRGBA{B: 255, A: 255}:
				blue++
			}
		}
	}
	if red < 10 || blue < 10 {
		t.Fatalf("重开并渲染后缺少字符颜料: 红像素 %d，蓝像素 %d", red, blue)
	}
}

func TestCanvasRenderMarkdownTextMeasuresStackAfterReopen(t *testing.T) {
	s := newDesignPixelSession(t)
	roots := renderDesignTest(t, s, `<Frame w={180} flex="col" p={10} gap={5}>
		<Text markdown w="fill" font="DejaVu Sans" size={20} text={"# Café 😀\n\nnotes"}/>
		<Rectangle w={24} h={8} bg="red"/>
	</Frame>
	<Text x={200} w={160} font="DejaVu Sans" size={20} text={"Café 😀\nnotes"}/> `)
	doc := reopenDesignTest(t, s.doc)
	frame, _ := doc.Node(roots[0])
	heading, _ := doc.Node(frame.Children[0])
	under, _ := doc.Node(frame.Children[1])
	plain, _ := doc.Node(roots[1])
	if heading.Text != "Café 😀\nnotes" || heading.Height <= plain.Height || heading.Width != 160 ||
		heading.Transform[5] != 10 || under.Transform[5] != 15+heading.Height || frame.Height != under.Transform[5]+18 {
		t.Fatalf("重开后 Markdown 栈布局 = %g / %g @ %g / %g，普通文字高度 %g",
			frame.Height, heading.Height, heading.Transform[5], under.Transform[5], plain.Height)
	}
	original, _ := renderDesignTestPNG(t, s, s.doc, 380, 200)
	saved, _ := renderDesignTestPNG(t, s, doc, 380, 200)
	if !bytes.Equal(original, saved) {
		t.Fatal("重开 FIG 后 Markdown 栈布局的渲染发生变化")
	}
}
