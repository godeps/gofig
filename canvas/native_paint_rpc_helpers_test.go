//go:build gofig_native && cgo

package canvas

import (
	"bytes"
	"encoding/base64"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	figrender "github.com/godeps/gofig/render"
)

type publishedPaintRPC struct {
	t          *testing.T
	ts, native Backend
	dir        string
}

func newPublishedPaintRPC(t *testing.T) publishedPaintRPC {
	t.Helper()
	worker := os.Getenv("GOFIG_TEST_TS_WORKER")
	if worker == "" {
		t.Skip("需要已发布的 TS 画布与匹配字体")
	}
	fonts, font, err := figrender.LoadFontManifest(os.Getenv("GOFIG_TEST_FONT_MANIFEST"), "Noto Sans SC")
	if err != nil {
		t.Fatal(err)
	}
	renderer, err := figrender.NewRenderer(fonts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(renderer.Close)
	return publishedPaintRPC{t, Local{Executable: worker}, Native{Renderer: renderer, Font: font}, t.ArtifactDir()}
}

func (h publishedPaintRPC) open(b Backend, output, input string, selection ...string) Session {
	t := h.t
	t.Helper()
	if err := os.MkdirAll(output, 0700); err != nil {
		t.Fatal(err)
	}
	s, _, err := b.Open(t.Context(), Spec{RunID: "paint-review", InputPath: input, OutputDir: output,
		SelectionIDs: selection, MaxSteps: 36})
	if err != nil {
		t.Fatalf("打开 %T %s: %v", b, filepath.Base(input), err)
	}
	return s
}

func (h publishedPaintRPC) call(s Session, name string, params map[string]any) Reply {
	t := h.t
	t.Helper()
	data, err := json.Marshal(params)
	if err != nil {
		t.Fatal(err)
	}
	reply, err := s.Do(Command{Action: "tool", Name: name, Args: jsontext.Value(data)})
	if err != nil || reply.Error != "" {
		t.Fatalf("%s: %v %s", name, err, reply.Error)
	}
	if reply.Image == nil {
		var result map[string]any
		if json.Unmarshal([]byte(reply.Text), &result) == nil && result["error"] != nil {
			t.Fatalf("%s: %v", name, result["error"])
		}
	}
	return reply
}

func (h publishedPaintRPC) find(s Session, name string) string {
	t := h.t
	t.Helper()
	result := h.call(s, "find_nodes", map[string]any{"name": name})
	var found struct{ Nodes []struct{ ID, Name string } }
	if err := json.Unmarshal([]byte(result.Text), &found, json.MatchCaseInsensitiveNames(true)); err == nil {
		for _, n := range found.Nodes {
			if n.Name == name {
				return n.ID
			}
		}
	}
	t.Fatalf("没有图层 %s: %s", name, result.Text)
	return ""
}

func (h publishedPaintRPC) export(s Session, id, label string) image.Image {
	t := h.t
	t.Helper()
	reply := h.call(s, "export_image", map[string]any{"ids": []string{id}, "format": "PNG", "scale": 1})
	if reply.Image == nil {
		t.Fatalf("%s 没有实际画布导出", label)
	}
	data, err := base64.StdEncoding.DecodeString(reply.Image.Base64)
	if err != nil {
		t.Fatal(err)
	}
	im, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(h.dir, label+".png"), data, 0600); err != nil {
		t.Fatal(err)
	}
	return im
}

func comparePaintSamples(t *testing.T, want, got image.Image, label string) {
	t.Helper()
	if want.Bounds() != got.Bounds() {
		t.Errorf("%s 边界不同：%v / %v", label, want.Bounds(), got.Bounds())
		return
	}
	var diff, colored, off int64
	for y := want.Bounds().Min.Y; y < want.Bounds().Max.Y; y++ {
		for x := want.Bounds().Min.X; x < want.Bounds().Max.X; x++ {
			// 用预乘通道比较可见颜色。透明边缘的未乘 RGB 在 alpha=1 时可相差
			// 255，却在任意底色上只贡献一个量化单位。独立计入 alpha 以核对覆盖率。
			a := color.RGBAModel.Convert(want.At(x, y)).(color.RGBA)
			b := color.RGBAModel.Convert(got.At(x, y)).(color.RGBA)
			if a == b && (a.A == 0 || a == (color.RGBA{255, 255, 255, 255})) {
				continue
			}
			if a.A == 0 && b.A == 0 {
				continue
			}
			colored++
			d := max(absPaintChannel(a.R, b.R), absPaintChannel(a.G, b.G), absPaintChannel(a.B, b.B), absPaintChannel(a.A, b.A))
			diff += int64(d)
			if d > 32 {
				off++
			}
		}
	}
	if colored == 0 {
		t.Fatal("未渲染文字")
	}
	t.Logf("%s 非背景样本 %d，通道最大差值均值 %.3f，差值 >32 的点 %d", label, colored, float64(diff)/float64(colored), off)
	if diff > colored*4 || off*100 > colored*3 {
		t.Errorf("%s 颜色或字形遮盖有差异", label)
	}
}

func absPaintChannel(a, b uint8) int {
	if a > b {
		return int(a - b)
	}
	return int(b - a)
}
