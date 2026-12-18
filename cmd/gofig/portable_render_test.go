//go:build !gofig_native || !cgo

package main

import (
	"bytes"
	"encoding/json"
	"image/png"
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

func TestAutomaticPortablePreview(t *testing.T) {
	for _, tc := range []struct {
		name, id string
		w, h     int
	}{
		{"circle-text", "0:1", 607, 607}, {"slots", "13:14", 1000, 1200}, {"gold-preview", "0:1", 1270, 760},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			dest := filepath.Join(t.TempDir(), "output.png")
			w, h := strconv.Itoa(tc.w), strconv.Itoa(tc.h)
			args := []string{"render", "--input", filepath.Join("..", "..", "testdata", "fixtures", tc.name+".fig"), "--id", tc.id, "--width", w, "--height", h, "--pixels-width", w, "--pixels-height", h, "--output", dest}
			if e := run(t.Context(), args, &buf, &buf); e != nil {
				t.Fatal(e, buf.String())
			}
			var result struct{ Backend string }
			if e := json.Unmarshal(buf.Bytes(), &result); e != nil || result.Backend != "raster" {
				t.Fatal(buf.String())
			}
			file, e := os.Open(dest)
			if e != nil {
				t.Fatal(e)
			}
			defer file.Close()
			im, e := png.Decode(file)
			if e != nil || im.Bounds().Dx() != tc.w || im.Bounds().Dy() != tc.h {
				t.Fatal("dimensions", e)
			}
			dark, light := 0, 0
			for y := 0; y < tc.h; y++ {
				for x := 0; x < tc.w; x++ {
					r, g, b, a := im.At(x, y).RGBA()
					if a > 60000 {
						if r+g+b < 140000 {
							dark++
						}
						if r+g+b > 180000 {
							light++
						}
					}
				}
			}
			if dark < 500 || light < 10000 {
				t.Fatalf("unexpected coverage dark=%d light=%d", dark, light)
			}
			if e := run(t.Context(), append(args, "--backend", "skia"), &buf, &buf); e == nil {
				t.Fatal("unavailable backend selected")
			}
		})
	}
}
