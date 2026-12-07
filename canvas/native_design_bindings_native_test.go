//go:build gofig_native && cgo

package canvas

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	figrender "github.com/godeps/gofig/render"
)

func TestCanvasRenderLiteralBindingsFinalizeAndReopen(t *testing.T) {
	font := os.Getenv("GOFIG_TEST_FONT")
	if font == "" {
		t.Skip("设置 GOFIG_TEST_FONT 以验证原生画布保存")
	}
	renderer, err := figrender.NewRenderer([]string{font})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(renderer.Close)
	s := bindingFixtureSession(t, "gold-preview.fig")
	s.backend.Renderer = renderer
	s.spec.OutputDir = t.ArtifactDir()
	// 保留资源和已知变量，仅在此次候选预览中隐藏 fixture 的演示图层。
	hide, err := s.Do(Command{Action: "tool", Name: "update_node", Args: []byte(`{"id":"1:3461","visible":false}`)})
	if err != nil || hide.Error != "" {
		t.Fatalf("隐藏 fixture 演示图层: %v / %s", err, hide.Error)
	}
	jsx := strings.ReplaceAll(designBindingFixtureJSX, "<Text ", `<Text font="DejaVu Sans" `)
	root := renderDesignTest(t, s, jsx)[0]
	for _, action := range []string{"preview", "finalize"} {
		reply, err := s.Do(Command{Action: action})
		if err != nil || reply.Error != "" {
			t.Fatalf("%s: %v / %s", action, err, reply.Error)
		}
		if action == "finalize" {
			doc := openBoundDesignArtifact(t, filepath.Join(s.spec.OutputDir, reply.Output.Path))
			assertReopenedDesignBindings(t, doc, root)
		}
	}
}
