//go:build gofig_native && cgo

package canvas

import (
	"bytes"
	"encoding/base64"
	"encoding/json/v2"
	"fmt"
	"image"
	"image/color"
	_ "image/jpeg"
	_ "image/png"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	_ "golang.org/x/image/webp"

	figrender "github.com/godeps/gofig/render"
)

func TestNativeOccurrenceExportPixels(t *testing.T) {
	f := newOccurrenceExportFixture(t)
	s := f.session
	font := os.Getenv("GOFIG_TEST_FONT")
	if font == "" {
		var err error
		font, err = filepath.Abs("../testdata/fonts/InterVariable.ttf")
		if err != nil {
			t.Fatal(err)
		}
	}
	renderer, err := figrender.NewRenderer([]string{font})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(renderer.Close)
	s.backend.Renderer = renderer
	source := componentRecordFields(t, s.doc, f.source.String())
	runMutation(t, s, "set_fill", fmt.Sprintf(`{"id":%q,"color":"#00ff00"}`, f.target))
	saved, revision := writeMutationFIG(t, s), s.revision
	export := func(format string, scale, maxEdge int, ids ...string) (image.Image, string) {
		t.Helper()
		args, err := json.Marshal(map[string]any{"ids": ids, "format": format, "scale": scale, "maxEdge": maxEdge})
		if err != nil {
			t.Fatal(err)
		}
		reply, err := s.Do(Command{Action: "tool", Name: "export_image", Args: args})
		if err != nil || reply.Error != "" {
			t.Fatalf("export_image %s: %+v / %v", args, reply, err)
		}
		return decodeOccurrenceExport(t, reply, format), reply.Image.Base64
	}
	check := func(img image.Image, width, height int) {
		t.Helper()
		if img.Bounds().Size() != (image.Point{X: width, Y: height}) {
			t.Fatalf("导出尺寸 %v，期望 %d×%d", img.Bounds(), width, height)
		}
	}
	pixel := func(img image.Image, x, y int, want color.NRGBA) {
		t.Helper()
		if got := color.NRGBAModel.Convert(img.At(x, y)); got != want {
			t.Fatalf("像素 (%d,%d) = %v，期望 %v", x, y, got, want)
		}
	}
	green, red, blue := color.NRGBA{G: 255, A: 255}, color.NRGBA{R: 255, A: 255}, color.NRGBA{B: 255, A: 255}
	img, single := export("PNG", 1, 1280, f.target)
	check(img, 20, 8)
	for y := range 8 {
		for x := range 20 {
			pixel(img, x, y, green)
		}
	}
	_, duplicate := export("PNG", 1, 1280, f.target, f.target)
	if duplicate != single {
		t.Fatal("重复路径改变了导出")
	}
	img, _ = export("PNG", 1, 1280, f.container)
	check(img, 18, 20)
	pixel(img, 2, 3, blue)
	pixel(img, 17, 3, green)
	pixel(img, 0, 0, color.NRGBA{})

	// TS 同时计算显式选中的容器和后代的范围，绘制时仍保留容器自身的裁切。
	img, _ = export("PNG", 1, 1280, f.siblingContainer, f.sibling)
	check(img, 22, 20)
	for y := range 20 {
		for x := range 22 {
			var want color.NRGBA
			switch {
			case y >= 3 && y < 11 && x >= 2 && x < 7:
				want = blue
			case y >= 3 && y < 11 && x >= 7 && x < 18:
				want = red
			}
			pixel(img, x, y, want)
		}
	}
	for _, id := range []string{f.sibling, f.unclipped} {
		img, _ = export("PNG", 1, 1280, id)
		check(img, 20, 8)
		for y := range 8 {
			for x := range 20 {
				pixel(img, x, y, red)
			}
		}
	}
	img, _ = export("PNG", 1, 1280, f.ownRotation)
	check(img, 8, 20)
	pixel(img, 0, 0, blue)
	pixel(img, 7, 19, blue)
	img, _ = export("PNG", 1, 1280, f.physical.String(), f.ownRotation)
	check(img, 164, 56)
	for y := range 56 {
		for x := range 164 {
			var want color.NRGBA
			if x < 10 && y < 23 || x >= 142 && x < 150 && y >= 42 {
				want = blue
			}
			pixel(img, x, y, want)
		}
	}
	// TS 以各层的名义范围确定编码区域，混选时按页面顺序绘制有效覆盖。
	img, _ = export("PNG", 1, 1280, f.target, f.physical.String(), f.target, f.physical.String())
	check(img, 33, 23)
	for y := range 23 {
		for x := range 33 {
			var want color.NRGBA
			switch {
			case x >= 5 && x < 13 && y >= 2 && y < 22:
				want = green
			case x < 10:
				want = blue
			}
			pixel(img, x, y, want)
		}
	}
	img, _ = export("PNG", 1, 1280, f.unclipped, f.physical.String())
	check(img, 132, 56)
	for y := range 56 {
		for x := range 132 {
			var want color.NRGBA
			switch {
			case x >= 112 && y >= 48:
				want = red
			case x < 10 && y < 23:
				want = blue
			}
			pixel(img, x, y, want)
		}
	}
	img, _ = export("PNG", 4, 64, f.sibling)
	check(img, 64, 26)
	pixel(img, 63, 24, red)
	pixel(img, 63, 25, color.NRGBA{R: 255, A: 153})
	img, _ = export("PNG", 4, 64, f.physical.String(), f.target)
	check(img, 92, 64)
	pixel(img, 91, 63, color.NRGBA{})

	img, _ = export("PNG", 1, 1280, f.effect)
	check(img, 16, 10)
	pixel(img, 1, 5, blue)
	pixel(img, 4, 5, red)
	pixel(img, 13, 5, blue)
	for _, format := range []string{"PNG", "JPG", "WEBP"} {
		t.Run(format, func(t *testing.T) {
			img, _ := export(format, 2, 24, f.target)
			check(img, 24, 10)
			r, g, b, a := img.At(5, 5).RGBA()
			if g < 60000 || r > 5000 || b > 5000 || a != 65535 {
				t.Fatalf("%s 内部像素 = %d,%d,%d,%d", format, r, g, b, a)
			}
		})
	}
	if s.revision != revision || !bytes.Equal(saved, writeMutationFIG(t, s)) {
		t.Fatal("导出改写了文档或修订号")
	}
	if !maps.Equal(componentRecordFields(t, s.doc, f.source.String()), source) {
		t.Fatal("源图层记录被改写")
	}
}

func decodeOccurrenceExport(t *testing.T, reply Reply, format string) image.Image {
	t.Helper()
	if reply.Image == nil {
		t.Fatalf("export_image 未返回图像: %s", reply.Text)
	}
	raw, err := base64.StdEncoding.DecodeString(reply.Image.Base64)
	if err != nil {
		t.Fatal(err)
	}
	img, decoded, err := image.Decode(bytes.NewReader(raw))
	want := map[string]string{"PNG": "png", "JPG": "jpeg", "WEBP": "webp"}[format]
	if err != nil || decoded != want || reply.Image.MIME != "image/"+want {
		t.Fatalf("导出格式 %s = %s / %s / %v", format, decoded, reply.Image.MIME, err)
	}
	return img
}

func TestPublishedOccurrenceExportParity(t *testing.T) {
	executable := os.Getenv("GOFIG_TEST_TS_WORKER")
	if executable == "" {
		t.Skip("设置 GOFIG_TEST_TS_WORKER 和 GOFIG_TEST_FONT_MANIFEST 运行跨 worker 验收")
	}
	fonts, family, err := figrender.LoadFontManifest(os.Getenv("GOFIG_TEST_FONT_MANIFEST"), "Noto Sans SC")
	if err != nil {
		t.Fatal(err)
	}
	renderer, err := figrender.NewRenderer(fonts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(renderer.Close)
	f := newOccurrenceExportFixture(t)
	runMutation(t, f.session, "set_fill", fmt.Sprintf(`{"id":%q,"color":"#00ff00"}`, f.target))
	input := canvasInput(t, t.TempDir(), "occurrence-export.fig", writeMutationFIG(t, f.session))
	open := func(backend Backend) Session {
		t.Helper()
		remote, _, _, _ := startCanvasFixture(t, backend, 1)
		session, _, err := remote.Open(t.Context(), Spec{
			RunID: "occurrence-export-parity", InputPath: input.Path, OutputDir: t.TempDir(), MaxSteps: 16,
		})
		if err != nil {
			t.Fatalf("打开 %T: %v", backend, err)
		}
		t.Cleanup(session.Close)
		return session
	}
	reference := open(Local{Executable: executable})
	candidate := open(Native{Renderer: renderer, Font: family})
	call := func(t *testing.T, session Session, tool string, args map[string]any) Reply {
		t.Helper()
		data, err := json.Marshal(args)
		if err != nil {
			t.Fatal(err)
		}
		return nativeCall(t, session, Command{Action: "tool", Name: tool, Args: data})
	}
	referenceID := func(path, name string) string {
		t.Helper()
		owner, _, _ := strings.Cut(path, "/")
		reply := call(t, reference, "get_node", map[string]any{"id": owner, "depth": 4})
		var node nativeNodeInfo
		if err := json.Unmarshal([]byte(reply.Text), &node); err != nil {
			t.Fatal(err)
		}
		nodes := []nativeNodeInfo{node}
		for len(nodes) > 0 {
			next := nodes[0]
			if next.Name == name {
				return next.ID
			}
			nodes = append(nodes[1:], next.Children...)
		}
		t.Fatalf("在基准放置 %s 中找不到 %q: %s", owner, name, reply.Text)
		return ""
	}
	physical := f.physical.String()
	target := referenceID(f.target, "Target")
	sibling := referenceID(f.sibling, "Target")
	unclipped := referenceID(f.unclipped, "Unclipped target")
	for _, sample := range []struct {
		name         string
		ts, goIDs    []string
		size         image.Point
		keepGreen    bool
		scale, edge  int
		edgeRounding bool
	}{
		{name: "普通物理矩形", ts: []string{physical}, goIDs: []string{physical}, size: image.Pt(10, 23)},
		{name: "普通实例后代", ts: []string{unclipped}, goIDs: []string{f.unclipped}, size: image.Pt(20, 8)},
		{name: "裁切容器内单选", ts: []string{sibling}, goIDs: []string{f.sibling}, size: image.Pt(20, 8)},
		{name: "有小数像素的边缘", ts: []string{sibling}, goIDs: []string{f.sibling}, size: image.Pt(64, 26), scale: 4, edge: 64},
		{name: "旋转祖先内单选", ts: []string{target}, goIDs: []string{f.target}, size: image.Pt(20, 8), keepGreen: true},
		{name: "普通后代混选", ts: []string{physical, unclipped}, goIDs: []string{f.unclipped, physical}, size: image.Pt(132, 56)},
		{name: "旋转后代混选", ts: []string{physical, target}, goIDs: []string{f.target, physical}, size: image.Pt(33, 23)},
		{name: "缩放混选的透明范围", ts: []string{physical, target}, goIDs: []string{f.target, physical}, size: image.Pt(92, 64), scale: 4, edge: 64, edgeRounding: true},
	} {
		t.Run(sample.name, func(t *testing.T) {
			export := func(session Session, ids []string) image.Image {
				args := map[string]any{"ids": ids}
				if sample.scale != 0 {
					args["scale"], args["maxEdge"] = sample.scale, sample.edge
				}
				return decodeOccurrenceExport(t, call(t, session, "export_image", args), "PNG")
			}
			want, got := export(reference, sample.ts), export(candidate, sample.goIDs)
			if want.Bounds().Size() != sample.size || got.Bounds().Size() != sample.size {
				t.Fatalf("尺寸 TS %v，Go %v，期望 %v", want.Bounds(), got.Bounds(), sample.size)
			}
			for y := range sample.size.Y {
				for x := range sample.size.X {
					expected := color.NRGBAModel.Convert(want.At(x, y)).(color.NRGBA)
					if sample.keepGreen {
						// TS 对此变换关系返回透明，原生画布保留实际放置的颜色覆盖。
						expected = color.NRGBA{G: 255, A: 255}
					}
					actual := color.NRGBAModel.Convert(got.At(x, y)).(color.NRGBA)
					if actual == expected {
						continue
					}
					// 两种 Skia 构建在子像素边缘最多相差一个通道级，透明范围应完全相同。
					if !sample.edgeRounding || !sameExportEdge(actual, expected) {
						t.Fatalf("像素 (%d,%d) = %v，期望 %v", x, y, actual, expected)
					}
				}
			}
		})
	}
}

func sameExportEdge(actual, expected color.NRGBA) bool {
	if actual.A == 0 || expected.A == 0 {
		return false
	}
	for _, values := range [4][2]uint8{{actual.R, expected.R}, {actual.G, expected.G}, {actual.B, expected.B}, {actual.A, expected.A}} {
		if max(values[0], values[1])-min(values[0], values[1]) > 1 {
			return false
		}
	}
	return true
}
