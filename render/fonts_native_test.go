//go:build gofig_native && cgo

package render

import (
	"bytes"
	"crypto/sha256"
	"image/png"
	"os"
	"testing"
)

func TestNativeRobotoVariableFaces(t *testing.T) {
	manifest := os.Getenv("GOFIG_TEST_FONT_MANIFEST")
	if manifest == "" {
		t.Skip("设置 GOFIG_TEST_FONT_MANIFEST 以验证真实 Roboto 可变字重")
	}
	files, _, err := LoadFontManifest(manifest, "Noto Sans SC")
	if err != nil {
		t.Fatal(err)
	}
	r, err := NewRenderer(files)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	seen := make(map[[32]byte]bool)
	for _, italic := range []bool{false, true} {
		var previous uint64
		for _, weight := range []uint16{400, 500, 600} {
			draw := Draw{Op: Text, Transform: [6]float32{1, 0, 0, 0, 1, 0}, Width: 600, Height: 96, ARGB: 0xff000000, Characters: "Roboto Hamburg 012345", FontFamily: "Roboto", FontSize: 44, FontWeight: weight, FontItalic: italic}
			frame := Frame{Width: 600, Height: 96, BackgroundARGB: 0xffffffff, Draws: []Draw{draw}}
			raster, err := r.PNG(t.Context(), frame)
			if err != nil {
				t.Fatal(err)
			}
			img, err := png.Decode(bytes.NewReader(raster))
			if err != nil {
				t.Fatal(err)
			}
			var ink uint64
			for y := 0; y < img.Bounds().Dy(); y++ {
				for x := 0; x < img.Bounds().Dx(); x++ {
					value, _, _, _ := img.At(x, y).RGBA()
					ink += uint64(65535 - value)
				}
			}
			hash := sha256.Sum256(raster)
			t.Logf("Roboto weight=%d italic=%t ink=%d sha256=%x", weight, italic, ink, hash)
			if seen[hash] || ink <= previous {
				t.Fatalf("Roboto 没有绘制独立字重/斜体：weight=%d italic=%t ink=%d previous=%d", weight, italic, ink, previous)
			}
			seen[hash] = true
			previous = ink
		}
	}
}
