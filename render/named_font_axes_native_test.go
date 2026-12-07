//go:build gofig_native && cgo

package render

import (
	"bytes"
	"os"
	"testing"
)

func TestDetachedDMSansUsesTheNamedMediumFace(t *testing.T) {
	manifest := os.Getenv("GOFIG_TEST_FONT_MANIFEST")
	if manifest == "" {
		t.Skip("设置 GOFIG_TEST_FONT_MANIFEST 验证真实 DM Sans")
	}
	files, _, err := LoadFontManifest(manifest, "DM Sans")
	if err != nil {
		t.Fatal(err)
	}
	r, err := NewRenderer(files)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	d := Draw{Op: Text, Transform: [6]float32{1, 0, 0, 0, 1, 0}, Width: 510, Height: 80, Characters: "Badge Guides 123", FontFamily: "DM Sans", FontSize: 40, FontWeight: 500, ARGB: 0xff202020}
	raster := func(d Draw) []byte {
		b, err := r.PNG(t.Context(), Frame{Width: 510, Height: 80, BackgroundARGB: 0xffffffff, Draws: []Draw{d}})
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	defaultPixels := raster(d)
	defaultWidth, _, ok := r.MeasureText(t.Context(), d)
	if !ok {
		t.Fatal("无法测量 DM Sans 默认坐标")
	}
	d.NamedPostScript = "DMSans-Medium"
	namedPixels := raster(d)
	width, _, ok := r.MeasureText(t.Context(), d)
	if !ok || width == defaultWidth || bytes.Equal(defaultPixels, namedPixels) {
		t.Fatalf("DM Sans 的命名坐标与默认轴未区分: widths %g/%g", defaultWidth, width)
	}
	if !bytes.Equal(namedPixels, raster(d)) {
		t.Fatal("复用命名坐标后像素改变")
	}
	d.NamedPostScript = "DMSans-Medium-Missing"
	if _, _, ok := r.MeasureText(t.Context(), d); ok {
		t.Fatal("接受了不存在的 PostScript 字体实例")
	}
	t.Logf("DM Sans width at default vs named axes: %g / %g", defaultWidth, width)
}
