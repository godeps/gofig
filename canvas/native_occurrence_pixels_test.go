//go:build gofig_native && cgo

package canvas

import (
	"os"
	"testing"

	figrender "github.com/godeps/gofig/render"
)

func TestNativeSelectedOccurrencePixels(t *testing.T) {
	font := os.Getenv("GOFIG_TEST_FONT")
	if font == "" {
		t.Skip("设置 GOFIG_TEST_FONT 以验证原生画布")
	}
	renderer, err := figrender.NewRenderer([]string{font})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(renderer.Close)
	testNativeSelectedOccurrenceRoundTrip(t, Native{Renderer: renderer, Font: "DejaVu Sans"})
}
