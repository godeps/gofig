//go:build gofig_native && cgo

package canvas

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	figcodec "github.com/godeps/gofig/codec"
	figrender "github.com/godeps/gofig/render"
)

func TestNativeSetTextMarkdownReflowsAndFinalizes(t *testing.T) {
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
	s.spec.MaxSteps = 3
	id, err := s.doc.AddLayer(t.Context(), figcodec.LayerSpec{
		Parent: s.page, Kind: "TEXT", Text: "old", FontFamily: "DejaVu Sans", FontStyle: "Regular",
		FontSize: 16, Bounds: figcodec.Bounds{Width: 32, Height: 16}, TextAutoResize: "WIDTH_AND_HEIGHT",
	})
	if err != nil {
		t.Fatal(err)
	}
	runMarkdownCommand(t, s, markdownCommand(t, id, "# Longer heading\n*italic* ~~strike~~ [link](https://example.org)", true))
	preview := nativeCall(t, s, Command{Action: "preview"})
	if preview.Image == nil {
		t.Fatal("Markdown 编辑缺少原生预览")
	}
	final := nativeCall(t, s, Command{Action: "finalize"})
	if final.Output.Path == "" {
		t.Fatal("未生成 Markdown FIG")
	}
	raw, err := os.ReadFile(filepath.Join(s.spec.OutputDir, final.Output.Path))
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
	source, _, err := doc.TextData(t.Context(), id)
	if err != nil || node.Text != "Longer heading\nitalic strike link" || len(figcodec.TextStyleTable(source)) != 4 ||
		node.Width <= 32 || node.Height <= 40 {
		t.Fatalf("生成并重开的 FIG 未保留 Markdown 样式或新尺寸: %q, %g×%g, %v / %v",
			node.Text, node.Width, node.Height, source, err)
	}
}

func TestNativeListAuthoringMeasuresAndSavesBothSizingModes(t *testing.T) {
	font := os.Getenv("GOFIG_TEST_FONT")
	if font == "" {
		t.Skip("设置 GOFIG_TEST_FONT 以验证原生列表")
	}
	renderer, err := figrender.NewRenderer([]string{font})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(renderer.Close)
	for _, sizing := range []string{"WIDTH_AND_HEIGHT", "HEIGHT"} {
		t.Run(sizing, func(t *testing.T) {
			s := inlineTestSession(t)
			s.backend.Renderer, s.spec.MaxSteps = renderer, 8
			const family = "DejaVu Sans"
			const markdown = "1. First item with wrapping\n   1. Nested item\n2. Last item"
			const text = "First item with wrapping\nNested item\nLast item"
			width := ""
			if sizing == "HEIGHT" {
				width = " w={90}"
			}
			jsx := fmt.Sprintf(`<Text font="%s" size={20} color="#111111" textAutoResize="%s"%s><Paragraph list="ordered" level={1}>First item with wrapping</Paragraph><Paragraph list="ordered" level={2}>Nested item</Paragraph><Paragraph list="ordered" level={1}>Last item</Paragraph></Text>`, family, sizing, width)
			created := renderInlineTest(t, s, map[string]string{"jsx": jsx})
			id, err := s.doc.AddLayer(t.Context(), figcodec.LayerSpec{
				Parent: s.page, Kind: "TEXT", Text: "x", FontFamily: family, FontStyle: "Regular",
				FontSize: 20, Bounds: figcodec.Bounds{Width: 90, Height: 8}, TextAutoResize: sizing,
			})
			if err != nil {
				t.Fatal(err)
			}
			runMarkdownCommand(t, s, markdownCommand(t, id, markdown, true))
			doc := reopenInlineTest(t, s.doc)
			node, _ := doc.Node(created)
			edited, _ := doc.Node(id)
			t.Logf("JSX / Markdown: %g×%g / %g×%g", node.Width, node.Height, edited.Width, edited.Height)
			if node.Text != text || edited.Text != text || node.Height < 60 || edited.Height != node.Height || edited.Width != node.Width ||
				sizing == "HEIGHT" && edited.Width != 90 || sizing == "WIDTH_AND_HEIGHT" && edited.Width <= 90 {
				t.Fatalf("重开后 JSX/Markdown 多级列表的可编辑文字或自动尺寸不符: %q %gx%g / %q %gx%g", node.Text, node.Width, node.Height, edited.Text, edited.Width, edited.Height)
			}
		})
	}
}
