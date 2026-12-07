//go:build gofig_native && cgo

package canvas

import (
	"encoding/json/v2"
	"image"
	"os"
	"path/filepath"
	"testing"

	"github.com/godeps/gofig/render"
)

// 发布版按普通文字框边缘绘制描边；路径文字继续使用其存档轮廓。
func TestCanvasTextFrameStroke(t *testing.T) {
	font, err := filepath.Abs("../testdata/fonts/InterVariable.ttf")
	if err != nil {
		t.Fatal(err)
	}
	rr, err := render.NewRenderer([]string{font})
	if err != nil {
		t.Fatal(err)
	}
	defer rr.Close()
	const jsx = `<Frame w={220} h={120} bg="#fff"><Text x={15} y={14} w={140} h={64} textAutoResize="none" font="Inter" size={18} color="#000" stroke="#cf1450" strokeWidth={4} strokeAlign="outside">Hello <Span weight="bold">box</Span></Text></Frame>`
	snapshot := func(b Backend, file string) (image.Image, string) {
		t.Helper()
		dir := t.TempDir()
		s, _, err := b.Open(t.Context(), Spec{RunID: "text-frame-outline", InputPath: file, OutputDir: dir, MaxSteps: 8})
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		if file == "" {
			raw, _ := json.Marshal(map[string]string{"jsx": jsx})
			nativeCall(t, s, Command{Action: "tool", Name: "render", Args: raw})
		}
		img := decodeOccurrenceExport(t, nativeCall(t, s, Command{Action: "preview"}), "PNG")
		if img.Bounds() != image.Rect(0, 0, 220, 120) {
			t.Fatal(img.Bounds())
		}
		var colored int
		for y := 0; y < 120; y++ {
			for x := 0; x < 220; x++ {
				red, green, blue, _ := img.At(x, y).RGBA()
				if int(red>>8)-int(green>>8) > 65 && int(red>>8)-int(blue>>8) > 45 {
					colored++
				}
			}
		}
		if colored != 1696 {
			t.Fatalf("文字框描边共有 %d 像素，预期 1696", colored)
		}
		if file == "" {
			file = filepath.Join(dir, nativeCall(t, s, Command{Action: "finalize"}).Output.Path)
		}
		return img, file
	}
	goBackend := Native{Renderer: rr, Font: "Inter"}
	goPic, goFile := snapshot(goBackend, "")
	snapshot(goBackend, goFile)
	if exe := os.Getenv("GOFIG_TEST_TS_WORKER"); exe != "" {
		ts := Local{Executable: exe}
		tsPic, tsFile := snapshot(ts, "")
		snapshot(ts, goFile)
		snapshot(goBackend, tsFile)
		if mean, _ := imageChannelDifference(goPic, tsPic); mean > .25 {
			t.Fatalf("文字框预览平均色差 %.3f", mean)
		}
	}
}
