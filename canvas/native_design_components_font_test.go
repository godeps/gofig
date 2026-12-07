//go:build gofig_native && cgo

package canvas

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	figcodec "github.com/godeps/gofig/codec"
	figrender "github.com/godeps/gofig/render"
	"os"
	"testing"
)

func TestCanvasTSDefaultInterAndTextHeight(t *testing.T) {
	manifest := os.Getenv("GOFIG_TEST_FONT_MANIFEST")
	if manifest == "" {
		t.Skip("需要正式四字体清单")
	}
	files, family, err := figrender.LoadFontManifest(manifest, "Noto Sans SC")
	if err != nil {
		t.Fatal(err)
	}
	renderer, err := figrender.NewRenderer(files)
	if err != nil {
		t.Fatal(err)
	}
	defer renderer.Close()
	ctx := t.Context()
	doc, err := figcodec.NewDocument(ctx, "Parity")
	if err != nil {
		t.Fatal(err)
	}
	page := doc.Pages()[0]
	s := nativeSession{ctx: ctx, doc: doc, page: page, backend: Native{Renderer: renderer, Font: family}}
	call := func(name string, arg map[string]any) {
		t.Helper()
		data, _ := json.Marshal(arg)
		if _, err := s.tool(name, jsontext.Value(data)); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	call("render", map[string]any{"jsx": `<Frame name="Root" w={180} h={96}><Rectangle name="Swatch" w={24} h={16}/><Text name="Label" w={100} h={24} size={14}>Before</Text></Frame>`})
	pg, _ := doc.Node(page)
	root, _ := doc.Node(pg.Children[0])
	label, _ := doc.Node(root.Children[1])
	call("set_text", map[string]any{"id": label.ID.String(), "text": "After"})
	call("set_text_properties", map[string]any{"id": label.ID.String(), "auto_resize": "NONE"})
	call("set_layout", map[string]any{"id": root.ID.String(), "direction": "HORIZONTAL", "spacing": 8, "padding": 4, "align": "CENTER", "counter_align": "CENTER"})
	root, _ = doc.Node(root.ID)
	label, _ = doc.Node(label.ID)
	box, _ := doc.Node(root.Children[0])
	if label.FontFamily != "Inter" || label.Height != 17 || root.Height != 25 || box.Transform[5] != 4.5 {
		t.Fatalf("family=%s, label.height=%g, root.height=%g, box.y=%g", label.FontFamily, label.Height, root.Height, box.Transform[5])
	}
}
