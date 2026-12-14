package main

import (
	"bytes"
	"encoding/json/v2"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/godeps/gofig/bundle"
)

func TestAgentValidationAndPreparedProfiles(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	source := filepath.Join(dir, "source.fig")
	var out bytes.Buffer
	call := func(args ...string) error { out.Reset(); return run(ctx, args, &out, io.Discard) }
	if err := call("create", "--output", source); err != nil {
		t.Fatal(err)
	}
	for _, large := range []bool{false, true} {
		args := []string{"validate", "--input", source}
		want := "static"
		if large {
			args = append(args, "--large")
			want = "large-static"
		}
		if err := call(args...); err != nil {
			t.Fatal(err, out.String())
		}
		var result map[string]any
		if err := json.Unmarshal(out.Bytes(), &result); err != nil || result["validationProfile"] != want {
			t.Fatal(result, err)
		}
	}
	if err := call("validate", "--input", source, "--id", "999:999"); err == nil {
		t.Fatal("missing root accepted")
	}
	if !nativeBuild {
		if err := call("validate", "--input", source, "--font", "missing.ttf"); err == nil {
			t.Fatal("pure build accepted native font validation")
		}
	}
	for _, profile := range []string{"ordinary", "large", "compact"} {
		dest := filepath.Join(dir, profile)
		args := []string{"prepare", "--input", source, "--output", dest}
		want := bundle.GoParserVersion
		switch profile {
		case "large":
			args = append(args, "--large")
			want = bundle.LargeGoParserVersion
		case "compact":
			args = append(args, "--compact")
			want = bundle.CompactGoParserVersion
		}
		if err := call(args...); err != nil {
			t.Fatal(profile, err, out.String())
		}
		var result map[string]any
		if err := json.Unmarshal(out.Bytes(), &result); err != nil || result["parserVersion"] != want || result["reviewOnly"] != true {
			t.Fatal(result, err)
		}
		if err := call(args...); err == nil {
			t.Fatal("nonempty destination overwritten")
		}
		// Existing manifest remains untouched.
		raw, err := os.ReadFile(filepath.Join(dest, "manifest.json"))
		if err != nil || len(raw) == 0 {
			t.Fatal("manifest missing", err)
		}
	}
	if err := call("prepare", "--input", source, "--output", filepath.Join(dir, "invalid"), "--large", "--compact"); err == nil {
		t.Fatal("ambiguous profile accepted")
	}
}
