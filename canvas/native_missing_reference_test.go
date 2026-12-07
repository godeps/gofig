//go:build gofig_native && cgo

package canvas

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/godeps/gofig/codec"
	"github.com/godeps/gofig/render"
)

func TestReleasedMissingComponentReferences(t *testing.T) {
	release, manifest := os.Getenv("GOFIG_TEST_TS_WORKER"), os.Getenv("GOFIG_TEST_FONT_MANIFEST")
	if release == "" || manifest == "" {
		t.Skip("设置发布版 worker 和原生字体清单以运行跨进程归档测试")
	}
	fonts, family, err := render.LoadFontManifest(manifest, "Inter")
	if err != nil {
		t.Fatal(err)
	}
	renderer, err := render.NewRenderer(fonts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(renderer.Close)
	native, _, _, _ := startCanvasFixture(t, Native{Renderer: renderer, Font: family}, 2)
	reference, _, _, _ := startCanvasFixture(t, Local{Executable: release}, 2)
	workers := []struct {
		name string
		api  Backend
	}{{"reference", reference}, {"native", native}}
	parity := jamParentParity{evidence: os.Getenv("GOFIG_TEST_DANGLING_ARTIFACTS")}
	fixture := func(name string) string { return filepath.Join("..", "prepare", "testdata", name+".fig") }
	t.Run("published Material component", func(t *testing.T) {
		const id = "51744:5053"
		source := fixture("material-missing-public")
		check := func(t *testing.T, s Session) string {
			t.Helper()
			n := jamParentNode(t, s, id)
			if n.Kind != "INSTANCE" || n.X != 16 || n.Y != 24 || n.Width != 0 || n.Height != 0 || len(n.Children) != 0 {
				t.Fatalf("紧凑按钮的有效布局不符: %+v", n)
			}
			_, jsx := jamParentTool(t, s, "get_jsx", map[string]any{"id": id})
			if !strings.HasPrefix(jsx["jsx"], "<Frame ") || !strings.Contains(jsx["jsx"], n.Name) {
				t.Fatal(jsx)
			}
			jamParentReject(t, s, "export_image", map[string]any{"ids": []string{id}, "format": "PNG"})
			return n.Name
		}
		before := jamParentRecords(t, jamParentReadFIG(t, source))
		for _, w := range workers {
			t.Run(w.name, func(t *testing.T) {
				s, dir := parity.open(t, w.api, w.name+"-material", source, id)
				if got := check(t, s); got != "Inverse-button" {
					t.Fatal(got)
				}
				jamParentTool(t, s, "update_node", map[string]any{"id": id, "name": "Reviewed missing component"})
				out := jamParentSave(t, s, dir)
				s.Close()
				saved := jamParentRecords(t, jamParentReadFIG(t, out))
				jamParentAssertRecords(t, before, saved, id)
				raw, err := os.ReadFile(filepath.Join(dir, "preview.png"))
				if err != nil {
					t.Fatal(err)
				}
				pic, err := png.DecodeConfig(bytes.NewReader(raw))
				if err != nil || pic.Width != 770 || pic.Height != 486 {
					t.Fatalf("已复核页面的几何不符: %+v / %v", pic, err)
				}
				var names []string
				for _, r := range workers {
					cold, _ := parity.open(t, r.api, w.name+"-read-"+r.name, out, id)
					names = append(names, check(t, cold))
					cold.Close()
				}
				if names[0] != names[1] || w.name == "reference" && names[0] != "Inverse-button" {
					t.Fatalf("两端读回的有效根名称不符: %q", names)
				}
			})
		}
	})
	t.Run("standalone mask", func(t *testing.T) {
		const frameID = "1:6"
		check := func(t *testing.T, s Session) {
			t.Helper()
			_, img := maskTestExport(t, s, codec.ID{Session: 1, Local: 6})
			if img.Bounds() != image.Rect(0, 0, 125, 90) {
				t.Fatalf("蒙版画框尺寸为 %v", img.Bounds())
			}
			for y := 0; y < 90; y++ {
				for x := 0; x < 125; x++ {
					want := color.NRGBA{}
					if x < 100 && y < 70 {
						want = color.NRGBA{B: 255, A: 255}
					}
					if got := color.NRGBAModel.Convert(img.At(x, y)); got != want {
						t.Fatalf("蒙版像素 (%d, %d) = %v，期望 %v", x, y, got, want)
					}
				}
			}
		}
		for _, w := range workers {
			t.Run(w.name, func(t *testing.T) {
				s, dir := parity.open(t, w.api, w.name+"-dangling-mask", fixture("dangling-layout-mask"), frameID)
				check(t, s)
				jamParentTool(t, s, "update_node", map[string]any{"id": frameID, "name": "Reviewed mask"})
				out := jamParentSave(t, s, dir)
				s.Close()
				for _, r := range workers {
					cold, _ := parity.open(t, r.api, w.name+"-mask-read-"+r.name, out, frameID)
					check(t, cold)
					cold.Close()
				}
			})
		}
	})
	t.Run("nested swaps", func(t *testing.T) {
		cases := []struct {
			id, name    string
			blue, green int
		}{
			{"4:102", "missing-in-master", 0, 0}, {"4:105", "existing-in-master", 100, 0},
			{"4:108", "missing-to-existing-outer", 0, 120}, {"4:111", "existing-to-missing-outer", 0, 0},
			{"4:114", "missing-to-existing-own", 0, 120}, {"4:117", "existing-to-missing-own", 0, 0},
			{"4:120", "outer-wins-present", 0, 120}, {"4:123", "outer-wins-missing", 0, 0}, {"4:126", "missing-to-missing", 0, 0},
		}
		check := func(t *testing.T, s Session) {
			t.Helper()
			for _, tc := range cases {
				n := jamParentNode(t, s, tc.id)
				if n.Kind != "INSTANCE" || len(n.Children) != 1 {
					t.Fatalf("%s 未得到一个嵌套放置: %+v", tc.name, n)
				}
				inner := n.Children[0]
				wantName, wantLeaf := "Nested", ""
				switch {
				case tc.blue != 0:
					wantLeaf = "Blue definition leaf"
				case tc.green != 0:
					wantName, wantLeaf = "Green master", "Green definition leaf"
				}
				if inner.Name != wantName || wantLeaf == "" && len(inner.Children) != 0 || wantLeaf != "" && (len(inner.Children) != 1 || inner.Children[0].Name != wantLeaf) {
					t.Fatalf("%s 有效换件及子层不符: %+v", tc.name, inner)
				}
				reply, _ := jamParentTool(t, s, "export_image", map[string]any{"ids": []string{tc.id}, "format": "PNG"})
				if reply.Image == nil {
					t.Fatal(tc.name, "缺少导出图")
				}
				data, err := base64.StdEncoding.DecodeString(reply.Image.Base64)
				if err != nil {
					t.Fatal(err)
				}
				img, err := png.Decode(bytes.NewReader(data))
				if err != nil || img.Bounds() != image.Rect(0, 0, 100, 70) {
					t.Fatalf("%s PNG 尺寸不符: %v", tc.name, err)
				}
				red, green, blue := 0, 0, 0
				for y := 0; y < 70; y++ {
					for x := 0; x < 100; x++ {
						c := color.NRGBAModel.Convert(img.At(x, y)).(color.NRGBA)
						switch c {
						case color.NRGBA{R: 255, A: 255}:
							red++
						case color.NRGBA{G: 255, A: 255}:
							green++
						case color.NRGBA{B: 255, A: 255}:
							blue++
						}
					}
				}
				wantRed := 1000 - tc.blue
				if tc.green != 0 {
					wantRed = 0
				}
				if red != wantRed || green != tc.green || blue != tc.blue {
					t.Fatalf("%s 实际红/绿/蓝像素 %d/%d/%d，期望 %d/%d/%d", tc.name, red, green, blue, wantRed, tc.green, tc.blue)
				}
			}
		}
		for _, w := range workers {
			t.Run(w.name, func(t *testing.T) {
				s, dir := parity.open(t, w.api, w.name+"-nested", fixture("nested-missing-components"))
				check(t, s)
				jamParentTool(t, s, "update_node", map[string]any{"id": "4:102", "name": "Reviewed nested placements"})
				out := jamParentSave(t, s, dir)
				s.Close()
				for _, r := range workers {
					cold, _ := parity.open(t, r.api, w.name+"-read-"+r.name, out)
					check(t, cold)
					cold.Close()
				}
			})
		}
	})
}
