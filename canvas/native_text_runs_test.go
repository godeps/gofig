//go:build gofig_native && cgo

package canvas

import (
	"github.com/godeps/gofig/internal/testfixture"

	"bytes"
	"encoding/base64"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	figcodec "github.com/godeps/gofig/codec"
	figpreview "github.com/godeps/gofig/preview"
	figrender "github.com/godeps/gofig/render"
)

func TestNativeMaterialRichTextEditorRoundTrip(t *testing.T) {
	roboto := os.Getenv("GOFIG_TEST_ROBOTO")
	if roboto == "" {
		t.Skip("设置 GOFIG_TEST_ROBOTO 以验证 Material 原稿的 Roboto 排版")
	}
	renderer, err := figrender.NewRenderer([]string{roboto})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(renderer.Close)
	ctx := t.Context()
	id := figcodec.ID{Session: 54727, Local: 23655}
	path, err := filepath.Abs(testfixture.Require(t, "../testdata/fixtures/material3.fig"))
	if err != nil {
		t.Fatal(err)
	}
	backend := Native{Renderer: renderer, Font: "Roboto"}
	open := func(path string) *nativeSession {
		t.Helper()
		session, _, err := backend.Open(ctx, Spec{
			RunID: "rich-text-material", InputPath: path, OutputDir: t.TempDir(), MaxSteps: 8, SelectionIDs: []string{id.String()},
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(session.Close)
		native, ok := session.(*nativeSession)
		if !ok {
			t.Fatal("文字回归未进入原生会话")
		}
		return native
	}
	export := func(session *nativeSession) []byte {
		t.Helper()
		reply := nativeCall(t, session, Command{Action: "tool", Name: "export_image",
			Args: jsontext.Value(`{"ids":["54727:23655"],"scale":2,"maxEdge":1600}`)})
		if reply.Image == nil {
			t.Fatal("原生导出缺少图像")
		}
		data, err := base64.StdEncoding.DecodeString(reply.Image.Base64)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	session := open(path)
	before, _ := session.doc.Node(id)
	original, _, err := session.doc.TextData(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	originalRaster := export(session)
	raw, err := png.Decode(bytes.NewReader(originalRaster))
	if err != nil {
		t.Fatal(err)
	}
	if raw.Bounds().Dx() != 1310 || raw.Bounds().Dy() != 576 {
		t.Fatalf("原稿双倍导出边界 = %v", raw.Bounds())
	}
	// 每个样式的装饰取一个原矩形内部像素，避开抗锯齿边缘。
	for _, point := range [][2]int{{60, 54}, {260, 438}} {
		got := color.NRGBAModel.Convert(raw.At(point[0], point[1])).(color.NRGBA)
		want := color.NRGBA{R: 103, G: 80, B: 164, A: 255}
		if got != want {
			t.Fatalf("装饰像素 %v = %v，期望 %v", point, got, want)
		}
	}

	text := strings.Replace(before.Text, "Symbols", "éßπ\nGlyphs", 1)
	args, err := json.Marshal(map[string]string{"id": id.String(), "text": text})
	if err != nil {
		t.Fatal(err)
	}
	nativeCall(t, session, Command{Action: "tool", Name: "set_text", Args: args})
	nativeCall(t, session, Command{Action: "tool", Name: "set_text_properties",
		Args: jsontext.Value(`{"id":"54727:23655","direction":"RTL","text_case":"UPPER"}`)})
	editedRaster := export(session)
	if bytes.Equal(originalRaster, editedRaster) {
		t.Fatal("换行、方向和大小写编辑没有改变画布")
	}
	after, _ := session.doc.Node(id)
	view := figpreview.NewLayoutView(session.doc, renderer)
	measured, err := view.MeasureTextSize(ctx, after)
	if err != nil || after.Width != 655 || measured.Height != after.Height || after.Height <= 0 {
		t.Fatalf("写回的自动尺寸与原生段落测量不符: %+v / %v", after, err)
	}

	// 保存完整真实 FIG。所选图层的像素通过公开导出命令验收。
	saved := filepath.Join(t.TempDir(), "edited.fig")
	file, err := os.Create(saved)
	if err != nil {
		t.Fatal(err)
	}
	writeErr := session.doc.Write(ctx, file)
	closeErr := file.Close()
	if writeErr != nil || closeErr != nil {
		t.Fatalf("保存 FIG 失败: %v / %v", writeErr, closeErr)
	}
	reopened := open(saved)
	closed, _ := reopened.doc.Node(id)
	source, derived, err := reopened.doc.TextData(ctx, id)
	if err != nil || closed.Text != text || closed.TextFormat.Direction != "RTL" ||
		closed.TextFormat.Case != "UPPER" || closed.Height != after.Height ||
		derived["glyphs"] != nil || derived["decorations"] != nil ||
		!reflect.DeepEqual(source["styleOverrideTable"], original["styleOverrideTable"]) {
		t.Fatalf("重开未保留原文、排版或字符样式，或仍引用旧轮廓: %v", err)
	}
	runs := figcodec.TextStyleRanges(closed.Text, source)
	if len(runs) != 4 || runs[0].End != 19 || runs[0].StyleID != 24 || runs[2].StyleID != 25 {
		t.Fatalf("编辑后原始字符区间无效: %v", runs)
	}
	if restored := export(reopened); !bytes.Equal(editedRaster, restored) {
		t.Fatal("重开后原生分段文字像素改变")
	}
	t.Logf("Material %s，原稿 %.0f×%.0f，编辑重开 %.0f×%.0f，原稿与重开 PNG %d/%d 字节",
		id, before.Width, before.Height, closed.Width, closed.Height, len(originalRaster), len(editedRaster))
}
