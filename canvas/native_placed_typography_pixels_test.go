//go:build gofig_native && cgo

package canvas

import (
	"os"
	"testing"

	figrender "github.com/godeps/gofig/render"
)

func TestNativePlacedTypographyPNG(t *testing.T) {
	font := os.Getenv("GOFIG_TEST_FONT")
	if font == "" {
		t.Skip("设置 GOFIG_TEST_FONT 以验证原生 PNG")
	}
	renderer, err := figrender.NewRenderer([]string{font})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(renderer.Close)
	testNativePlacedTypographyEditRoundTrip(t, Native{Renderer: renderer, Font: "DejaVu Sans"})
}
