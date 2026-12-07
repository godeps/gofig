//go:build gofig_native && cgo

package canvas

import (
	"github.com/godeps/gofig/internal/testfixture"

	"bytes"
	"encoding/json/jsontext"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	figcodec "github.com/godeps/gofig/codec"
	figpreview "github.com/godeps/gofig/preview"
	figrender "github.com/godeps/gofig/render"
)

func TestNativeSnackbarTwoPublishedEditsKeepNestedText(t *testing.T) {
	font := os.Getenv("GOFIG_TEST_FONT")
	if font == "" {
		t.Skip("设置 GOFIG_TEST_FONT 以验证实际 Skia 输出")
	}
	renderer, err := figrender.NewRenderer([]string{font})
	if err != nil {
		t.Fatal(err)
	}
	defer renderer.Close()
	const instance = "53977:34280"
	const text = "53977:33618"
	backend := Native{Renderer: renderer, Font: "Roboto"}
	open := func(path string) *nativeSession {
		t.Helper()
		session, _, err := backend.Open(t.Context(), Spec{InputPath: path, OutputDir: t.TempDir(), SelectionIDs: []string{instance}, MaxSteps: 4})
		if err != nil {
			t.Fatal(err)
		}
		return session.(*nativeSession)
	}
	command := func(s *nativeSession, cmd Command) Reply {
		t.Helper()
		reply, err := s.Do(cmd)
		if err != nil || reply.Error != "" {
			t.Fatalf("%s %s: %v / %s", cmd.Action, cmd.Name, err, reply.Error)
		}
		return reply
	}
	preview := func(s *nativeSession) string {
		t.Helper()
		r := command(s, Command{Action: "preview"})
		if r.Image == nil || r.Image.MIME != "image/png" || r.Image.Base64 == "" {
			t.Fatal("整页预览缺少 PNG")
		}
		return r.Image.Base64
	}
	source, _ := figcodec.ParseID(instance)
	s := open(testfixture.Require(t, filepath.Join("..", "testdata", "fixtures", "material3.fig")))
	defer func() { s.Close() }()
	unchangedText := componentRecordFields(t, s.doc, text)
	original := componentRecordFields(t, s.doc, instance)
	delete(original, "opacity")
	delete(original, "transform")
	bounds, found, err := s.exportBounds([]figcodec.ID{source})
	if err != nil || !found || bounds.Width <= 0 || bounds.Height <= 0 {
		t.Fatalf("原稿没有选区范围: %v", err)
	}
	bounds.X -= 16
	bounds.Width += 64
	view := figpreview.Viewport{Bounds: bounds, Width: int(bounds.Width), Height: int(bounds.Height)}
	render := func(s *nativeSession) []byte {
		t.Helper()
		frame, err := s.currentLayout().SelectionFrame(t.Context(), []figcodec.ID{source}, view)
		if err != nil {
			t.Fatal(err)
		}
		png, err := renderer.PNG(t.Context(), frame)
		if err != nil {
			t.Fatal(err)
		}
		return png
	}
	_, pageView, err := s.buildFrame(1024)
	if err != nil || pageView.Width != 928 || pageView.Height != 1246 {
		t.Fatalf("Snackbar 整页未覆盖真实 SECTION 边界: %+v / %v", pageView, err)
	}
	beforePage := preview(s)
	before := render(s)
	for _, stage := range []struct {
		args string
		x    float32
	}{
		{fmt.Sprintf(`{"id":%q,"opacity":0.5}`, instance), 364},
		{fmt.Sprintf(`{"id":%q,"x":392}`, instance), 392},
	} {
		command(s, Command{Action: "tool", Name: "update_node", Args: jsontext.Value(stage.args)})
		afterPage := preview(s)
		after := render(s)
		if beforePage == afterPage || bytes.Equal(before, after) {
			t.Fatalf("原稿修改未改变整页或固定选区像素: %s", stage.args)
		}
		saved := command(s, Command{Action: "finalize"})
		if saved.Output.Size <= 0 || saved.Preview.Size <= 0 {
			t.Fatal("交付缺少 FIG 或 PNG")
		}
		filename := filepath.Join(s.spec.OutputDir, saved.Output.Path)
		s.Close()
		s = open(filename)
		if preview(s) != afterPage || !bytes.Equal(render(s), after) {
			t.Fatalf("独立重开后的整页或选区 PNG 不同: %s", stage.args)
		}
		n, ok := s.doc.Node(source)
		if !ok || n.Transform[2] != stage.x || n.Opacity != .5 {
			t.Fatalf("重新打开后丢失已保存的修改: x=%g opacity=%g", n.Transform[2], n.Opacity)
		}
		fields := componentRecordFields(t, s.doc, instance)
		delete(fields, "opacity")
		delete(fields, "transform")
		if !reflect.DeepEqual(original, fields) || !reflect.DeepEqual(unchangedText, componentRecordFields(t, s.doc, text)) {
			t.Fatal("编辑改写了实例派生数据、原始赋值或源字形字段")
		}
		var archived bool
		err := s.doc.WalkInstance(t.Context(), source, func(o figcodec.InstanceOccurrence, children func() error) error {
			if o.Path == instance+"/53977:33580/"+text && o.Layer.Text == "Longer Action" {
				for _, edit := range o.Edits {
					glyphs, _ := edit.TextMetrics["glyphs"].([]any)
					archived = archived || len(glyphs) == 13
				}
			}
			return children()
		})
		if err != nil || !archived {
			t.Fatalf("重新打开后缺少嵌套标签的 13 个源字形: %v", err)
		}
		beforePage = afterPage
		before = after
	}
}
