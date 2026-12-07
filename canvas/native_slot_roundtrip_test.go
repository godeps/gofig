//go:build gofig_native && cgo

package canvas

import (
	"bytes"
	"encoding/base64"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	figrender "github.com/godeps/gofig/render"
)

// 用一个有替换、清空、重排和嵌套实例的真实 FIG 验证原生编辑与存档，不配置 TS 回退。
func TestNativeSlotsEditReviewAndReopen(t *testing.T) {
	font, err := filepath.Abs("../testdata/fonts/InterVariable.ttf")
	if err != nil {
		t.Fatal(err)
	}
	renderer, err := figrender.NewRenderer([]string{font})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(renderer.Close)
	source, err := filepath.Abs("../testdata/fixtures/slots.fig")
	if err != nil {
		t.Fatal(err)
	}
	backend := Native{Renderer: renderer, Font: "Inter"}
	const selected = "14:51"
	open := func(b Backend, path string) (Session, string) {
		t.Helper()
		dir := t.TempDir()
		s, _, err := b.Open(t.Context(), Spec{RunID: "slot-roundtrip", InputPath: path, OutputDir: dir, SelectionIDs: []string{selected}, MaxSteps: 12})
		if err != nil {
			t.Fatalf("打开 %T: %v", b, err)
		}
		t.Cleanup(s.Close)
		return s, dir
	}
	export := func(s Session, id string) image.Image {
		t.Helper()
		args, _ := json.Marshal(map[string]any{"ids": []string{id}, "format": "PNG"})
		r := nativeCall(t, s, Command{Action: "tool", Name: "export_image", Args: args})
		raw, err := base64.StdEncoding.DecodeString(r.Image.Base64)
		if err != nil {
			t.Fatal(err)
		}
		img, err := png.Decode(bytes.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		return img
	}
	s, dir := open(backend, source)
	if exe := os.Getenv("GOFIG_TEST_TS_WORKER"); exe != "" {
		ref, _ := open(Local{Executable: exe}, source)
		for _, id := range []string{"14:35", "14:38", "14:51", "14:62", "14:69", "14:92", "14:110", "14:116", "14:125"} {
			structure := func(session Session) []string {
				t.Helper()
				args, _ := json.Marshal(map[string]string{"id": id})
				response := nativeCall(t, session, Command{Action: "tool", Name: "get_jsx", Args: args})
				var result nativeJSXReply
				if err := json.Unmarshal([]byte(response.Text), &result); err != nil {
					t.Fatal(err)
				}
				tree, err := parseDesignJSX(result.JSX)
				if err != nil {
					t.Fatalf("%s JSX %s: %v", id, result.JSX, err)
				}
				var rows []string
				var visit func(designElement, string)
				visit = func(el designElement, parent string) {
					name, _ := el.props["name"].(string)
					path := parent + "/" + el.tag + ":" + name
					rows = append(rows, path+"="+strings.TrimSpace(el.text))
					for _, child := range el.children {
						visit(child, path)
					}
				}
				visit(tree, "")
				return rows
			}
			if got, want := structure(s), structure(ref); !reflect.DeepEqual(got, want) {
				t.Errorf("%s 导出的实例插槽子树差异: Go %q TS %q", id, got, want)
			}
			goImage, tsImage := export(s, id), export(ref, id)
			if goImage.Bounds() != tsImage.Bounds() {
				t.Errorf("%s 导出大小 Go %s TS %s", id, goImage.Bounds(), tsImage.Bounds())
				continue
			}
			mean, fraction := imageChannelDifference(goImage, tsImage)
			t.Logf("%s %v 平均通道误差 %.3f/255，像素差>16 的占比 %.3f%%", id, goImage.Bounds().Size(), mean, 100*fraction)
			if dir := os.Getenv("PEEK_FIG_PARITY_DIAGNOSTICS"); dir != "" {
				for name, img := range map[string]image.Image{"go": goImage, "ts": tsImage} {
					file, err := os.Create(filepath.Join(dir, name+"-"+id+".png"))
					if err != nil {
						t.Fatal(err)
					}
					err = png.Encode(file, img)
					file.Close()
					if err != nil {
						t.Fatal(err)
					}
				}
			}
			if mean > 0.1 || fraction > 0.001 {
				t.Errorf("%s 插槽内容与基准图不一致", id)
			}
		}
	}
	before := export(s, selected)
	nativeCall(t, s, Command{Action: "tool", Name: "update_node", Args: jsontext.Value(`{"id":"14:51","opacity":0.8}`)})
	after := nativeCall(t, s, Command{Action: "preview"})
	afterLayer := export(s, selected)
	if reflect.DeepEqual(before, afterLayer) {
		t.Fatal("插槽实例编辑没有体现在选区导出中")
	}
	final := nativeCall(t, s, Command{Action: "finalize"})
	restored, _ := open(backend, filepath.Join(dir, final.Output.Path))
	review := nativeCall(t, restored, Command{Action: "preview"})
	if review.Image.Base64 != after.Image.Base64 || !reflect.DeepEqual(afterLayer, export(restored, selected)) {
		t.Fatal("含插槽实例的文件重开后预览像素变化")
	}
}

// 在预乘 RGBA 下比较等大画面，返回平均通道误差和任一通道相差超过 16 的像素比例。
func imageChannelDifference(first, second image.Image) (float64, float64) {
	var above int
	var absolute float64
	for y := 0; y < first.Bounds().Dy(); y++ {
		for x := 0; x < first.Bounds().Dx(); x++ {
			r, g, b, a := first.At(x, y).RGBA()
			tr, tg, tb, ta := second.At(x, y).RGBA()
			highest := 0
			for _, v := range [4]int{int(r) - int(tr), int(g) - int(tg), int(b) - int(tb), int(a) - int(ta)} {
				if v < 0 {
					v = -v
				}
				highest = max(highest, v)
				absolute += float64(v) / 257
			}
			if highest > 16*257 {
				above++
			}
		}
	}
	total := first.Bounds().Dx() * first.Bounds().Dy()
	return absolute / float64(total*4), float64(above) / float64(total)
}
