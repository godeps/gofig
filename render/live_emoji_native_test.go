//go:build gofig_native && cgo

package render

import (
	"bytes"
	"image/png"
	"math"
	"os"
	"testing"
)

// The offline deployment manifest contains the licensed color face alongside the
// editor's own metrics font. Keep these claims tied to those actual byte streams.
func TestReleasedLiveEmojiUsesOneEmAndIgnoresTextFill(t *testing.T) {
	manifest := os.Getenv("GOFIG_TEST_FONT_MANIFEST")
	if manifest == "" {
		t.Skip("set GOFIG_TEST_FONT_MANIFEST to the staged native font manifest")
	}
	fonts, _, err := LoadFontManifest(manifest, "Inter")
	if err != nil {
		t.Fatal(err)
	}
	r, err := NewRenderer(fonts)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	for _, family := range []string{"Noto Color Emoji", "OpenPencil Emoji Metrics"} {
		if !r.HasFontFamily(family) {
			t.Fatalf("staged manifest lacks %s", family)
		}
	}
	ctx := t.Context()
	d := Draw{Op: Text, Transform: [6]float32{1, 0, 12, 0, 1, 8}, Width: 72, Height: 64, Characters: "😀", FontFamily: "Inter", FontSize: 40, FontWeight: 400}
	w, _, ok := r.MeasureText(ctx, d)
	if !ok || math.Abs(float64(w-40)) > .2 {
		t.Fatalf("emoji width %g, shaped=%t", w, ok)
	}
	out, err := r.ReviewPNG(ctx, Frame{Width: 88, Height: 80, Draws: []Draw{d}})
	if err != nil {
		t.Fatal(err)
	}
	im, err := png.Decode(bytes.NewReader(out))
	if err != nil {
		t.Fatal(err)
	}
	var color int
	for y := 0; y < 80; y++ {
		for x := 0; x < 88; x++ {
			rr, g, b, a := im.At(x, y).RGBA()
			if a > 0xe000 && max(rr, g, b)-min(rr, g, b) > 0x3333 {
				color++
			}
		}
	}
	if color < 200 {
		t.Fatalf("transparent text fill suppressed emoji: only %d colored pixels", color)
	}
}
