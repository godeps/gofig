//go:build gofig_native && cgo

package canvas

import (
	"bytes"
	"encoding/base64"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	figcodec "github.com/godeps/gofig/codec"
	figrender "github.com/godeps/gofig/render"
)

func openMaskTestSession(t *testing.T, backend Native, input string, selection ...string) (*nativeSession, string) {
	t.Helper()
	out := t.TempDir()
	session, _, err := backend.Open(t.Context(), Spec{
		RunID: "mask-test", OutputDir: out, InputPath: input, SelectionIDs: selection, MaxSteps: 12,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(session.Close)
	return session.(*nativeSession), out
}

func maskTestBackend(t *testing.T) Native {
	t.Helper()
	manifest := os.Getenv("GOFIG_TEST_FONT_MANIFEST")
	if manifest == "" {
		return newDesignPixelSession(t).backend
	}
	fonts, family, err := figrender.LoadFontManifest(manifest, "Inter")
	if err != nil {
		t.Fatal(err)
	}
	r, err := figrender.NewRenderer(fonts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.Close)
	return Native{Renderer: r, Font: family}
}

func maskTestCommand(name, id, extra string) Command {
	return Command{Action: "tool", Name: name, Args: jsontext.Value(fmt.Sprintf(`{"id":%q%s}`, id, extra))}
}

func maskTestExport(t *testing.T, session Session, id figcodec.ID) ([]byte, image.Image) {
	t.Helper()
	reply := nativeCall(t, session, Command{Action: "tool", Name: "export_image",
		Args: jsontext.Value(fmt.Sprintf(`{"ids":[%q],"format":"PNG"}`, id.String()))})
	data, err := base64.StdEncoding.DecodeString(reply.Image.Base64)
	if err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	return data, img
}

func assertMaskPixel(t *testing.T, img image.Image, x, y int, want color.NRGBA, tolerance int) {
	t.Helper()
	got := color.RGBAModel.Convert(img.At(x, y)).(color.RGBA)
	// 比较预乘后的 RGB 和 alpha，避免低透明度像素反预乘时放大舍入误差。
	expected := color.RGBAModel.Convert(want).(color.RGBA)
	for i, a := range [4]uint8{got.R, got.G, got.B, got.A} {
		b := [4]uint8{expected.R, expected.G, expected.B, expected.A}[i]
		if delta := int(a) - int(b); delta < -tolerance || delta > tolerance {
			t.Errorf("蒙版像素 (%d, %d) = %v，期望 %v", x, y, color.NRGBAModel.Convert(img.At(x, y)), want)
			break
		}
	}
}

func TestNativeVectorMaskReleasedPixels(t *testing.T) {
	s, out := openMaskTestSession(t, maskTestBackend(t), "")
	const gradient = `fills={[{type:"GRADIENT_LINEAR", color:{r:0,g:0,b:0,a:1},
		visible:true, opacity:0.5, gradientStops:[{position:0,color:{r:1,g:1,b:1,a:0}},
		{position:1,color:{r:1,g:1,b:1,a:1}}],gradientTransform:[[1,0,0],[0,1,0]]}]}`
	path := `<Vector x={16} y={20} w={48} h={24} d="M0 0H48V24H0Z" ` + gradient + ` opacity={0.5} mask="vector"/>`
	group := `<Frame x={12} y={12} w={68} h={40} bg="transparent" opacity={0.5} mask="vector">
		<Rectangle x={4} y={8} w={24} h={24} bg="#FFFFFF40"/>
		<Rectangle x={36} y={8} w={24} h={24} ` + gradient + `/>
	</Frame>`
	stroked := `<Rectangle x={16} y={20} w={48} h={24} ` + gradient + `
		stroke="#FFFFFF80" strokeWidth={8} strokeAlign="center" shadow="15 0 0 #FFFFFF80" mask="vector"/>`
	type point struct {
		x, y int
		want color.NRGBA
	}
	// 数值来自已发布 TS 工具对归档 FIG 的 PNG 导出。
	cases := []struct {
		name, mask string
		points     []point
	}{
		{"矢量路径", path, []point{{13, 30, color.NRGBA{}}, {32, 30, color.NRGBA{238, 93, 17, 44}}, {55, 30, color.NRGBA{238, 89, 17, 106}}}},
		{"蒙版子树", group, []point{{22, 30, color.NRGBA{239, 88, 16, 32}}, {46, 30, color.NRGBA{}}, {55, 30, color.NRGBA{242, 89, 13, 20}}}},
		{"描边及投影", stroked, []point{{13, 30, color.NRGBA{237, 90, 16, 128}}, {32, 30, color.NRGBA{237, 90, 16, 172}}, {75, 30, color.NRGBA{237, 90, 16, 128}}}},
	}
	ids := make([]figcodec.ID, len(cases))
	for i, tc := range cases {
		ids[i] = renderDesignTest(t, s, `<Frame w={84} h={64} bg="transparent">`+tc.mask+
			`<Frame w={84} h={60} bg="transparent"><Rectangle w={84} h={60} bg="#ED5A10"/></Frame></Frame>`)[0]
	}
	for _, input := range []string{`mask="outline"`, "itemReverseZIndex={true}", "reverseZ={true}"} {
		args, err := json.Marshal(map[string]string{"jsx": "<Rectangle " + input + "/>"})
		if err != nil {
			t.Fatal(err)
		}
		reply, err := s.Do(Command{Action: "tool", Name: "render", Args: args})
		if err != nil || reply.Error == "" {
			t.Fatalf("意外接受未发布的 JSX 属性 %s: %v / %s", input, err, reply.Text)
		}
	}
	nativeCall(t, s, Command{Action: "preview"})
	final := nativeCall(t, s, Command{Action: "finalize"})
	reopened, _ := openMaskTestSession(t, s.backend, filepath.Join(out, final.Output.Path))
	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root, _ := reopened.doc.Node(ids[i])
			mask, _ := reopened.doc.Node(root.Children[0])
			if !mask.IsMask || mask.MaskType != "OUTLINE" {
				t.Fatalf("重开的 FIG 蒙版 = %v / %s", mask.IsMask, mask.MaskType)
			}
			jsx := nativeCall(t, reopened, maskTestCommand("get_jsx", ids[i].String(), ""))
			if !strings.Contains(jsx.Text, `mask=\"vector\"`) {
				t.Fatal(jsx.Text)
			}
			_, img := maskTestExport(t, reopened, ids[i])
			for _, p := range tc.points {
				assertMaskPixel(t, img, p.x, p.y, p.want, 2)
			}
		})
	}
}

func TestNativeReverseMaskArchiveRetainsStoredOrder(t *testing.T) {
	s, _ := openMaskTestSession(t, maskTestBackend(t), "")
	const (
		before = `<Rectangle name="Before" position="absolute" w={24} h={40} bg="#FF0000"/>`
		vector = `<Rectangle name="Vector" position="absolute" x={16} w={24} h={40} bg="#FFFFFF" opacity={0.5} mask="vector"/>`
		first  = `<Rectangle name="First" position="absolute" w={20} h={40} bg="#FFFFFF" opacity={0.5} mask="vector"/>`
		wide   = `<Rectangle name="First" position="absolute" w={24} h={40} bg="#FFFFFF" opacity={0.5} mask="vector"/>`
		luma   = `<Rectangle name="Second" position="absolute" x={16} w={20} h={40} bg="#FFFFFF" opacity={0.5} mask="luminance"/>`
		last   = `<Rectangle name="Last" position="absolute" x={40} w={16} h={40} bg="#FFFFFF" mask="alpha"/>`
		red    = `<Rectangle name="Red" position="absolute" w={56} h={40} bg="#FF0000"/>`
		blue   = `<Rectangle name="Blue" position="absolute" w={56} h={40} bg="#0000FF"/>`
	)
	// 已发布 TS 对同一份 FIG 在 (8,15)、(18,15)、(30,15)、(45,15) 的 RGBA 取样。
	cases := []struct {
		children string
		pixels   [4]color.NRGBA
	}{
		{before + vector + blue, [4]color.NRGBA{{255, 0, 0, 255}, {127, 0, 128, 255}, {0, 0, 255, 128}, {}}},
		{first + red + luma + blue, [4]color.NRGBA{{255, 0, 0, 128}, {153, 0, 102, 160}, {0, 0, 255, 64}, {}}},
		{wide + luma + blue + last, [4]color.NRGBA{{0, 0, 255, 128}, {0, 0, 255, 160}, {0, 0, 255, 64}, {}}},
		{before + vector, [4]color.NRGBA{{255, 0, 0, 255}, {255, 0, 0, 255}, {}, {}}},
	}
	roots := make([]figcodec.ID, len(cases))
	for i, tc := range cases {
		id := renderDesignTest(t, s, `<Frame flex="row" w={56} h={40} bg="transparent">`+tc.children+`</Frame>`)[0]
		roots[i] = id
		root, _ := s.doc.Node(id)
		root.Stack.ReverseZIndex = true
		if err := s.doc.SetStackLayout(t.Context(), id, root.Stack); err != nil {
			t.Fatal(err)
		}
	}
	source := filepath.Join(t.TempDir(), "source.fig")
	if err := os.WriteFile(source, writeMutationFIG(t, s), 0600); err != nil {
		t.Fatal(err)
	}
	root, _ := s.doc.Node(roots[0])
	maskID := root.Children[1].String()
	editing, out := openMaskTestSession(t, s.backend, source, maskID)
	for i, tc := range cases {
		_, img := maskTestExport(t, editing, roots[i])
		for j, x := range [...]int{8, 18, 30, 45} {
			assertMaskPixel(t, img, x, 15, tc.pixels[j], 0)
		}
	}
	// 带反序标志的归档仍按发布版的 JSX 顺序公开，可用 get_node 读取同一原始 ID。
	jsx := nativeCall(t, editing, maskTestCommand("get_jsx", roots[0].String(), ""))
	if strings.Contains(jsx.Text, "itemReverseZIndex") || strings.Contains(jsx.Text, "reverseZ") ||
		strings.Index(jsx.Text, "Before") >= strings.Index(jsx.Text, "Vector") ||
		!strings.Contains(jsx.Text, `mask=\"vector\"`) {
		t.Fatal(jsx.Text)
	}
	info := nativeCall(t, editing, maskTestCommand("get_node", maskID, `,"depth":0`))
	if !strings.Contains(info.Text, maskID) || !strings.Contains(info.Text, `"opacity":0.5`) ||
		strings.Contains(info.Text, `"maskType"`) || strings.Contains(info.Text, `"isMask"`) {
		t.Fatal(info.Text)
	}
	rejected, err := editing.Do(maskTestCommand("update_node", root.Children[0].String(), `,"opacity":0.25`))
	if err != nil || !strings.Contains(rejected.Error, "selected layers") {
		t.Fatalf("选区限制失效: %v / %s", err, rejected.Error)
	}
	nativeCall(t, editing, maskTestCommand("update_node", maskID, `,"opacity":0.25`))
	preview := nativeCall(t, editing, Command{Action: "preview"})
	if preview.Revision != 1 || preview.Image == nil {
		t.Fatal("选区修改缺少当前预览")
	}
	beforeSave, img := maskTestExport(t, editing, roots[0])
	assertMaskPixel(t, img, 18, 15, color.NRGBA{191, 0, 64, 255}, 0)
	assertMaskPixel(t, img, 30, 15, color.NRGBA{0, 0, 255, 64}, 0)
	final := nativeCall(t, editing, Command{Action: "finalize"})
	reopened, _ := openMaskTestSession(t, s.backend, filepath.Join(out, final.Output.Path))
	afterSave, _ := maskTestExport(t, reopened, roots[0])
	afterRoot, _ := reopened.doc.Node(roots[0])
	mask, _ := reopened.doc.Node(root.Children[1])
	if !bytes.Equal(beforeSave, afterSave) || !afterRoot.Stack.ReverseZIndex ||
		!mask.IsMask || mask.MaskType != "OUTLINE" || mask.Opacity != 0.25 {
		t.Fatal("保存重开后蒙版、反序标志或像素改变")
	}
}
