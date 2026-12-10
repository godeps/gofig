package main

import (
	"bytes"
	"encoding/json/v2"
	"image"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/godeps/gofig/design"
)

func TestNativeAgentWorkflow(t *testing.T) {
	dir := t.TempDir()
	ctx := t.Context()
	var out bytes.Buffer
	invoke := func(args ...string) error { out.Reset(); return run(ctx, args, &out, io.Discard) }
	src := filepath.Join(dir, "base.gofig")
	if e := invoke("create", "--output", src); e != nil {
		t.Fatal(e)
	}
	if e := invoke("inspect", "--input", src); e != nil {
		t.Fatal(e)
	}
	imageFile := filepath.Join(dir, "asset.png")
	f, e := os.Create(imageFile)
	if e != nil {
		t.Fatal(e)
	}
	if e = png.Encode(f, image.NewRGBA(image.Rect(0, 0, 8, 8))); e != nil {
		t.Fatal(e)
	}
	f.Close()
	ops := filepath.Join(dir, "ops.json")
	var batch = map[string]any{"schemaVersion": 1, "operations": []map[string]any{
		{"op": "add", "ref": "frame", "parent": "$page", "type": "FRAME", "name": "Poster", "width": 320, "height": 240},
		{"op": "add", "ref": "image", "parent": "$frame", "type": "RECTANGLE", "width": 320, "height": 240, "image": imageFile},
		{"op": "add", "ref": "title", "parent": "$frame", "type": "TEXT", "text": "Editable", "font": "Noto Sans SC", "fontStyle": "Regular", "fontSize": 20, "width": 300, "height": 40, "color": map[string]float32{"r": 1, "g": 1, "b": 1, "a": 1}},
		{"op": "set-text", "id": "$title", "text": "Updated"},
	}}
	raw, e := json.Marshal(batch)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(ops, raw, 0600); e != nil {
		t.Fatal(e)
	}
	result := filepath.Join(dir, "result.gofig")
	if e = invoke("apply", "--input", src, "--ops", ops, "--output", result, "--directory"); e != nil {
		t.Fatalf("%v: %s", e, out.String())
	}
	d, e := design.OpenDirectory(ctx, result)
	if e != nil || d.NodeCount() != 4 {
		t.Fatalf("native file: %v", e)
	}
	if e = invoke("query", "--input", result, "--type", "TEXT"); e != nil || !strings.Contains(out.String(), "Updated") {
		t.Fatalf("query: %v %s", e, out.String())
	}
	pack := filepath.Join(dir, "packed.gofig")
	if e = invoke("pack", "--input", result, "--output", pack); e != nil {
		t.Fatal(e)
	}
	unpack := filepath.Join(dir, "unpacked.gofig")
	if e = invoke("unpack", "--input", pack, "--output", unpack); e != nil {
		t.Fatal(e)
	}
	exported := filepath.Join(dir, "export.fig")
	if e = invoke("export", "--input", pack, "--output", exported); e != nil {
		t.Fatalf("export %v %s", e, out.String())
	}
	if e = invoke("query", "--input", exported, "--type", "TEXT"); e != nil || !strings.Contains(out.String(), "Updated") {
		t.Fatalf("FIG editable text: %v %s", e, out.String())
	}
	imported := filepath.Join(dir, "imported.gofig")
	if e = invoke("import", "--input", exported, "--output", imported); e != nil {
		t.Fatalf("strict subset import %v %s", e, out.String())
	}
	if e = invoke("query", "--input", imported, "--type", "TEXT"); e != nil || !strings.Contains(out.String(), "Updated") {
		t.Fatalf("round-trip editable text: %v %s", e, out.String())
	}
	if e = invoke("diff", "--base", src, "--target", pack); e != nil || !strings.Contains(out.String(), "\"kind\":\"add\"") {
		t.Fatalf("diff: %v %s", e, out.String())
	}
}
func TestNativeRejectLossAndUnknownFormat(t *testing.T) {
	var out bytes.Buffer
	dest := filepath.Join(t.TempDir(), "import.gofig")
	err := run(t.Context(), []string{"import", "--input", "../../testdata/fixtures/gold-preview.fig", "--output", dest, "--strict-native"}, &out, io.Discard)
	if err == nil || !strings.Contains(out.String(), "conversion_failed") {
		t.Fatalf("expected explicit unsupported conversion, got %v %s", err, out.String())
	}
	if _, e := os.Stat(dest); !os.IsNotExist(e) {
		t.Fatal("lossy file published")
	}
}
