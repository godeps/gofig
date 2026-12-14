//go:build gofig_native && cgo

package main

import (
	"bytes"
	"encoding/json/v2"
	"io"
	"path/filepath"
	"testing"
)

func TestGoldNativeValidationProfile(t *testing.T) {
	source := filepath.Join("..", "..", "testdata", "fixtures", "gold-preview.fig")
	fontDir := filepath.Join("..", "..", "testdata", "fonts")
	fonts, err := filepath.Glob(filepath.Join(fontDir, "*.ttf"))
	if err != nil || len(fonts) == 0 {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err = run(t.Context(), []string{"validate", "--input", source}, &out, io.Discard); err == nil {
		t.Fatal("static check incorrectly admitted placement")
	}
	for _, large := range []bool{false, true} {
		args := []string{"validate", "--input", source}
		for _, font := range fonts {
			args = append(args, "--font", font)
		}
		want := "native-drawing"
		if large {
			args = append(args, "--large")
			want = "large-native-drawing"
		}
		out.Reset()
		if err = run(t.Context(), args, &out, io.Discard); err != nil {
			t.Fatal(err, out.String())
		}
		var result map[string]any
		if err = json.Unmarshal(out.Bytes(), &result); err != nil || result["validationProfile"] != want {
			t.Fatal(result, err)
		}
	}
}
