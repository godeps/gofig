//go:build gofig_native && cgo

package canvas

import (
	"bytes"
	"encoding/base64"
	"encoding/json/jsontext"
	"os"
	"path/filepath"
	"testing"

	figcodec "github.com/godeps/gofig/codec"
	figrender "github.com/godeps/gofig/render"
)

func TestNativeGoldPublicRootVariableEditPixels(t *testing.T) {
	font := os.Getenv("GOFIG_TEST_FONT")
	if font == "" {
		t.Skip("设置 GOFIG_TEST_FONT 以验证原生实例像素")
	}
	r, err := figrender.NewRenderer([]string{font})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.Close)
	ctx := t.Context()
	dir := t.TempDir()
	backend := Native{Renderer: r, Font: "DejaVu Sans"}
	open := func(path string) *nativeSession {
		t.Helper()
		session, _, err := backend.Open(ctx, Spec{InputPath: path, OutputDir: dir, SelectionIDs: []string{"1:3471"}, MaxSteps: 4})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(session.Close)
		return session.(*nativeSession)
	}
	call := func(s *nativeSession, tool, args string) Reply {
		t.Helper()
		reply, err := s.Do(Command{Action: "tool", Name: tool, Args: jsontext.Value(args)})
		if err != nil || reply.Error != "" {
			t.Fatalf("原生 %s: %s / %v", tool, reply.Error, err)
		}
		return reply
	}
	original := filepath.Join("..", "testdata", "fixtures", "gold-preview.fig")
	s := open(original)
	target := figcodec.ID{Session: 1, Local: 3471}
	export := func(s *nativeSession) []byte {
		t.Helper()
		reply := call(s, "export_image", `{"ids":["1:3471"],"format":"PNG","scale":1}`)
		if reply.Image == nil {
			t.Fatal("原生导出没有返回 PNG")
		}
		raw, err := base64.StdEncoding.DecodeString(reply.Image.Base64)
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	before := export(s)
	call(s, "set_variable_mode", `{"id":"1:3471","collection_id":"1:8","mode_id":"38465:4"}`)
	call(s, "update_node", `{"id":"1:3471","x":63,"opacity":0.5}`)
	edited := export(s)
	if bytes.Equal(before, edited) {
		t.Fatal("原生导出未反映实例编辑")
	}
	const outputName = "variable.fig"
	file, err := os.Create(filepath.Join(dir, outputName))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.doc.Write(ctx, file); err != nil {
		_ = file.Close()
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	saved := open(filepath.Join(dir, outputName))
	node, err := saved.currentLayout().Node(ctx, target)
	if err != nil || node.Transform[2] != 63 {
		t.Fatalf("重开后未保留实例位置: %g / %v", node.Transform[2], err)
	}
	resources, err := saved.doc.VariableResources(ctx)
	if err != nil {
		t.Fatal(err)
	}
	index, err := figcodec.IndexVariables(resources)
	if err != nil {
		t.Fatal(err)
	}
	modes, err := saved.doc.VariableModes(ctx, target, index)
	if err != nil || modes[figcodec.ID{Session: 1, Local: 8}] != (figcodec.ID{Session: 38465, Local: 4}) {
		t.Fatalf("原生工具模式未写回: %v / %v", modes, err)
	}
	if !bytes.Equal(edited, export(saved)) {
		t.Fatal("重开后实例的实际 PNG 不同")
	}
	call(saved, "update_node", `{"id":"1:3471","visible":false}`)
	reply, err := saved.Do(Command{Action: "tool", Name: "export_image", Args: jsontext.Value(`{"ids":["1:3471"]}`)})
	if err != nil || reply.Error != "There are no visible layers to export." {
		t.Fatalf("隐藏后导出未遵守可见性: %s / %v", reply.Error, err)
	}
}
