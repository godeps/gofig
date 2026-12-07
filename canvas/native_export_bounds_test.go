//go:build gofig_native && cgo

package canvas

import (
	"bytes"
	"encoding/base64"
	"encoding/json/v2"
	"image/png"
	"path/filepath"
	"testing"

	figcodec "github.com/godeps/gofig/codec"
	figrender "github.com/godeps/gofig/render"
)

// 透明的容器仍有几何边界，超出容器的子层只在关闭裁切时扩大导出。
func TestNativeLayerExportBoundsAndAlpha(t *testing.T) {
	font, err := filepath.Abs("../testdata/fonts/InterVariable.ttf")
	if err != nil {
		t.Fatal(err)
	}
	renderer, err := figrender.NewRenderer([]string{font})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(renderer.Close)
	for _, sample := range []struct {
		name  string
		clip  bool
		width int
	}{{"溢出", false, 34}, {"裁切", true, 21}} {
		t.Run(sample.name, func(t *testing.T) {
			ctx := t.Context()
			doc, err := figcodec.NewDocument(ctx, "Page")
			if err != nil {
				t.Fatal(err)
			}
			page := doc.Pages()[0]
			parent, err := doc.AddLayer(ctx, figcodec.LayerSpec{Parent: page, Kind: "FRAME", Name: "Container", Bounds: figcodec.Bounds{X: 13, Y: 12, Width: 20.25, Height: 12.5}, Clips: sample.clip})
			if err != nil {
				t.Fatal(err)
			}
			_, err = doc.AddLayer(ctx, figcodec.LayerSpec{Parent: parent, Kind: "RECTANGLE", Name: "Mark", Bounds: figcodec.Bounds{X: 17, Y: 2, Width: 16.5, Height: 4}, Solid: &figcodec.Color{R: 1, A: 1}})
			if err != nil {
				t.Fatal(err)
			}
			s := nativeSession{ctx: ctx, doc: doc, page: page, backend: Native{Renderer: renderer, Font: "Inter"}}
			data, _ := json.Marshal(map[string]any{"ids": []string{parent.String()}, "scale": "1", "path": ""})
			reply, err := s.exportImage(data)
			if err != nil {
				t.Fatal(err)
			}
			raw, err := base64.StdEncoding.DecodeString(reply.Image.Base64)
			if err != nil {
				t.Fatal(err)
			}
			img, err := png.Decode(bytes.NewReader(raw))
			if err != nil {
				t.Fatal(err)
			}
			if img.Bounds().Dx() != sample.width || img.Bounds().Dy() != 13 {
				t.Fatalf("导出尺寸 %v，期望 %d×13", img.Bounds(), sample.width)
			}
			_, _, _, a := img.At(1, 1).RGBA()
			r, g, b, ink := img.At(18, 3).RGBA()
			if a != 0 || r != 65535 || g != 0 || b != 0 || ink != 65535 {
				t.Fatalf("背景和图层像素错误: %d / %d,%d,%d,%d", a, r, g, b, ink)
			}
		})
	}
}
