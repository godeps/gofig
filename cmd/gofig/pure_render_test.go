package main

import (
	"bytes"
	"encoding/json/v2"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPureCLIAndAnalyze(t *testing.T) {
	dir := t.TempDir()
	var out bytes.Buffer
	call := func(args ...string) error { out.Reset(); return run(t.Context(), args, &out, io.Discard) }
	ops := filepath.Join(dir, "ops.json")
	if err := os.WriteFile(ops, []byte(`{"schemaVersion":1,"operations":[{"op":"add","ref":"frame","parent":"$page","type":"FRAME","width":100,"height":100},{"op":"add","ref":"shape","parent":"$frame","type":"RECTANGLE","x":10,"y":10,"width":20,"height":20,"color":{"r":1,"g":0,"b":0,"a":1}}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	for _, ext := range []string{".fig", ".gofig"} {
		base := filepath.Join(dir, "base"+ext)
		result := filepath.Join(dir, "result"+ext)
		if err := call("create", "--output", base); err != nil {
			t.Fatal(err)
		}
		if err := call("apply", "--input", base, "--ops", ops, "--output", result); err != nil {
			t.Fatal(err, out.String())
		}
		var reply struct {
			Refs map[string]string `json:"refs"`
		}
		if err := json.Unmarshal(out.Bytes(), &reply); err != nil {
			t.Fatal(err)
		}
		picture := filepath.Join(dir, "out"+ext+".png")
		if err := call("render", "--backend", "pure", "--input", result, "--id", reply.Refs["shape"], "--output", picture, "--width", "100", "--height", "100", "--pixels-width", "100", "--pixels-height", "100"); err != nil {
			t.Fatal(err, out.String())
		}
		raw, err := os.ReadFile(picture)
		if err != nil {
			t.Fatal(err)
		}
		canonical := filepath.Join(dir, "raster"+ext+".png")
		if err := call("render", "--backend", "raster", "--input", result, "--id", reply.Refs["shape"], "--output", canonical, "--width", "100", "--height", "100", "--pixels-width", "100", "--pixels-height", "100"); err != nil {
			t.Fatal(err, out.String())
		}
		newPNG, err := os.ReadFile(canonical)
		if err != nil || !bytes.Equal(newPNG, raw) {
			t.Fatal("backend alias changed output", err)
		}
		im, err := png.Decode(bytes.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		r, g, b, a := im.At(20, 20).RGBA()
		if r != 65535 || g != 0 || b != 0 || a != 65535 {
			t.Fatal("unexpected red pixel", ext, r, g, b, a)
		}
		if ext == ".gofig" {
			for _, format := range []string{"svg", "html", "pdf"} {
				dest := filepath.Join(dir, "export."+format)
				if err := call("export", "--format", format, "--input", result, "--id", reply.Refs["shape"], "--output", dest, "--width", "100", "--height", "100", "--pixels-width", "100", "--pixels-height", "100"); err != nil {
					t.Fatal(err, out.String())
				}
				raw, err := os.ReadFile(dest)
				if err != nil || len(raw) == 0 {
					t.Fatal(format, err)
				}
				if format == "pdf" && !bytes.HasPrefix(raw, []byte("%PDF-1.4")) {
					t.Fatal("invalid PDF")
				}
				if format == "svg" && !bytes.HasPrefix(raw, []byte("<svg ")) {
					t.Fatal("invalid SVG")
				}
				if format == "html" && !bytes.HasPrefix(raw, []byte("<!doctype html>")) {
					t.Fatal("invalid HTML")
				}
				before := append([]byte(nil), raw...)
				if err := call("export", "--format", format, "--input", result, "--id", reply.Refs["shape"], "--output", dest, "--width", "100", "--height", "100"); err == nil {
					t.Fatal("overwrite existing export")
				}
				after, err := os.ReadFile(dest)
				if err != nil || !bytes.Equal(before, after) {
					t.Fatal("overwrote source artifact", err)
				}
			}
			if err := call("analyze", "--input", result); err != nil {
				t.Fatal(err, out.String())
			}
			if !strings.Contains(out.String(), `"checkedNodes":2`) {
				t.Fatal(out.String())
			}
		}
	}
}
