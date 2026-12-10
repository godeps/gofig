//go:build gofig_native && cgo

package main

import (
	"bytes"
	"encoding/json/v2"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func TestNativeCLIRender(t *testing.T) {
	font := os.Getenv("GOFIG_TEST_FONT")
	if font == "" {
		t.Skip("set GOFIG_TEST_FONT to an authorized local font")
	}
	dir := t.TempDir()
	var output bytes.Buffer
	ctx := t.Context()
	call := func(args ...string) error { output.Reset(); return run(ctx, args, &output, io.Discard) }
	base := filepath.Join(dir, "base.gofig")
	if e := call("create", "--output", base); e != nil {
		t.Fatal(e)
	}
	ops := filepath.Join(dir, "ops.json")
	if e := os.WriteFile(ops, []byte(`{"schemaVersion":1,"operations":[{"op":"add","ref":"shape","parent":"$page","type":"RECTANGLE","width":100,"height":100,"color":{"r":1,"g":0,"b":0,"a":1}}]}`), 0600); e != nil {
		t.Fatal(e)
	}
	design := filepath.Join(dir, "result.gofig")
	if e := call("apply", "--input", base, "--ops", ops, "--output", design); e != nil {
		t.Fatal(e, output.String())
	}
	var reply struct {
		Refs map[string]string `json:"refs"`
	}
	if e := json.Unmarshal(output.Bytes(), &reply); e != nil {
		t.Fatal(e)
	}
	image := filepath.Join(dir, "render.png")
	if e := call("render", "--input", design, "--id", reply.Refs["shape"], "--output", image, "--width", "100", "--height", "100", "--pixels-width", "100", "--pixels-height", "100", "--font", font); e != nil {
		t.Fatal(e, output.String())
	}
	f, e := os.Open(image)
	if e != nil {
		t.Fatal(e)
	}
	defer f.Close()
	img, e := png.Decode(f)
	if e != nil {
		t.Fatal(e)
	}
	r, g, b, a := img.At(50, 50).RGBA()
	if r < 60000 || g > 1000 || b > 1000 || a < 60000 {
		t.Fatalf("unexpected center pixel: %d %d %d %d", r, g, b, a)
	}
}
