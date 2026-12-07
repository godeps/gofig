//go:build gofig_native && cgo

package canvas

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/godeps/gofig"
	figcodec "github.com/godeps/gofig/codec"
	figrender "github.com/godeps/gofig/render"
)

func TestNativeLayoutPersistsChildGeometry(t *testing.T) {
	ctx := t.Context()
	doc, err := figcodec.NewDocument(ctx, "Page")
	if err != nil {
		t.Fatal(err)
	}
	session := nativeSession{ctx: ctx, doc: doc, page: doc.Pages()[0]}
	jsx := `<Frame w={240} h={110} flex="row" p={10} gap={8}>
		<Rectangle w={30} h={24} fill="#111"/><Rectangle w="fill" h={24} fill="#333"/>
	</Frame>`
	data, err := json.Marshal(map[string]string{"jsx": jsx})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := session.render(data); err != nil {
		t.Fatal(err)
	}
	var file bytes.Buffer
	if err := doc.Write(ctx, &file); err != nil {
		t.Fatal(err)
	}
	reread, err := fig.Open(ctx, bytes.NewReader(file.Bytes()), int64(file.Len()))
	if err != nil {
		t.Fatal(err)
	}
	root, _ := reread.Layer(fig.ID{Session: 1, Local: 1})
	right, _ := reread.Layer(fig.ID{Session: 1, Local: 3})
	if root.Stack.Direction != "HORIZONTAL" || root.Stack.Gap != 8 ||
		right.Transform[2] != 48 || right.Transform[5] != 10 || right.Width != 182 || right.LayoutGrow != 1 {
		t.Fatalf("FIG 原生自动布局参数或子节点坐标错误: %+v / %+v", root.Stack, right)
	}
}

func TestNativeLayoutEnablingFlowHugsContent(t *testing.T) {
	ctx := t.Context()
	doc, err := figcodec.NewDocument(ctx, "Page")
	if err != nil {
		t.Fatal(err)
	}
	session := nativeSession{ctx: ctx, doc: doc, page: doc.Pages()[0]}
	jsx := `<Frame w={240} h={110}>
		<Rectangle w={30} h={24} fill="#111"/><Rectangle w={40} h={32} fill="#333"/>
	</Frame>`
	data, err := json.Marshal(map[string]string{"jsx": jsx})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := session.render(data); err != nil {
		t.Fatal(err)
	}
	if _, err := session.setLayout(jsontext.Value(`{"id":"1:1","direction":"HORIZONTAL","flow_direction":"RTL","spacing":8,"padding":10}`)); err != nil {
		t.Fatal(err)
	}
	if _, err := session.setLayoutChild(jsontext.Value(`{"id":"1:2","align_self":"MAX"}`)); err != nil {
		t.Fatal(err)
	}
	var file bytes.Buffer
	if err := doc.Write(ctx, &file); err != nil {
		t.Fatal(err)
	}
	reread, err := fig.Open(ctx, bytes.NewReader(file.Bytes()), int64(file.Len()))
	if err != nil {
		t.Fatal(err)
	}
	root, _ := reread.Layer(fig.ID{Session: 1, Local: 1})
	first, _ := reread.Layer(fig.ID{Session: 1, Local: 2})
	second, _ := reread.Layer(fig.ID{Session: 1, Local: 3})
	primaryHug, counterHug := root.Stack.HugAxes()
	if !primaryHug || !counterHug || root.Stack.Flow != "RTL" || root.Width != 98 || root.Height != 52 ||
		first.Transform[2] != 58 || first.Transform[5] != 18 || first.LayoutAlign != "MAX" ||
		second.Transform[2] != 10 || second.Transform[5] != 10 {
		t.Fatalf("FIG 自动布局尺寸、RTL 方向或子项对齐错误: %+v / %+v / %+v", root, first, second)
	}
}

func TestNativeRemotePosterAndSelection(t *testing.T) {
	font := os.Getenv("GOFIG_TEST_FONT")
	if font == "" {
		t.Skip("设置 GOFIG_TEST_FONT 以验证原生画布")
	}
	renderer, err := figrender.NewRenderer([]string{font})
	if err != nil {
		t.Fatal(err)
	}
	defer renderer.Close()
	backend := Native{Renderer: renderer, Font: "DejaVu Sans"}
	primary, primaryDir, _, _ := startCanvasFixture(t, backend, 2)
	secondary, secondaryDir, _, _ := startCanvasFixture(t, backend, 1)
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()

	firstOutput := t.TempDir()
	session, setup, err := primary.Open(ctx, Spec{RunID: "poster", MaxSteps: 8, OutputDir: firstOutput})
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	if setup.Baseline == nil || len(setup.Tools) == 0 {
		t.Fatal("远端原生画布缺少基线或工具")
	}
	var fixture bytes.Buffer
	if err := png.Encode(&fixture, image.NewGray(image.Rect(0, 0, 8, 8))); err != nil {
		t.Fatal(err)
	}
	reference := canvasInput(t, t.TempDir(), "generated.png", fixture.Bytes())
	asset := nativeCall(t, session, Command{Action: "asset", Reference: &reference})
	var registered nativeAssetInfo
	if err := json.Unmarshal([]byte(asset.Text), &registered); err != nil || registered.ImageHash == "" || asset.Image == nil {
		t.Fatalf("新图片注册失败: %v", err)
	}
	options := fmt.Sprintf(`{"name":"产品海报","imageHash":%q,"width":500,"height":280,
		"textLayers":[{"text":"Editable title","x":20,"y":40,"width":455,"size":34,"color":"#fff"}]}`, registered.ImageHash)
	nativeCall(t, session, Command{Action: "tool", Name: "compose_poster", Args: jsontext.Value(options)})
	for name, mime := range map[string]string{"PNG": "image/png", "JPG": "image/jpeg", "WEBP": "image/webp"} {
		arguments := fmt.Sprintf(`{"ids":["1:1"],"format":%q}`, name)
		image := nativeCall(t, session, Command{Action: "tool", Name: "export_image", Args: jsontext.Value(arguments)})
		if image.Image == nil || image.Image.MIME != mime || image.Image.Base64 == "" {
			t.Fatalf("远端画布未返回 %s 预览", name)
		}
	}
	js := nativeCall(t, session, Command{Action: "tool", Name: "get_jsx", Args: jsontext.Value(`{"id":"1:1"}`)})
	var snapshot struct {
		JSX string `json:"jsx"`
	}
	if err := json.Unmarshal([]byte(js.Text), &snapshot); err != nil {
		t.Fatal(err)
	}
	if _, err := parseDesignJSX(snapshot.JSX); err != nil {
		t.Fatalf("无法解析远端返回的静态 Design JSX: %v", err)
	}
	preview := nativeCall(t, session, Command{Action: "preview"})
	if preview.Revision != 1 || preview.Image == nil {
		t.Fatal("远端画布缺少视觉预览")
	}
	final := nativeCall(t, session, Command{Action: "finalize"})
	if final.DesignName != "产品海报" || final.Output.Size == 0 || final.Preview.Size == 0 {
		t.Fatalf("远端画布产物不符: %+v", final)
	}
	firstFile := filepath.Join(firstOutput, final.Output.Path)
	secondOutput := t.TempDir()
	secondSession, _, err := secondary.Open(ctx, Spec{
		RunID: "revise", MaxSteps: 8, InputPath: firstFile, OutputDir: secondOutput, SelectionIDs: []string{"1:3"},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer secondSession.Close()
	rejected, err := secondSession.Do(Command{Action: "tool", Name: "set_text", Args: jsontext.Value(`{"id":"1:2","text":"outside"}`)})
	if err != nil || rejected.Error == "" {
		t.Fatalf("远端画布接受了选区外的修改: %v / %+v", err, rejected)
	}
	nativeCall(t, secondSession, Command{Action: "tool", Name: "set_text", Args: jsontext.Value(`{"id":"1:3","text":"Updated title"}`)})
	nativeCall(t, secondSession, Command{Action: "tool", Name: "set_text_properties", Args: jsontext.Value(
		`{"id":"1:3","align_horizontal":"CENTER","align_vertical":"BOTTOM","auto_resize":"WIDTH_AND_HEIGHT","direction":"LTR","text_decoration":"UNDERLINE"}`)})
	nativeCall(t, secondSession, Command{Action: "preview"})
	edited := nativeCall(t, secondSession, Command{Action: "finalize"})
	assertTextLayer(t, ctx, firstFile, "Editable title")
	editedFile := filepath.Join(secondOutput, edited.Output.Path)
	assertTextLayer(t, ctx, editedFile, "Updated title")
	reread := readTestFIG(t, ctx, editedFile)
	title, _ := reread.Layer(fig.ID{Session: 1, Local: 3})
	if title.TextFormat.Horizontal != "CENTER" || title.TextFormat.Vertical != "BOTTOM" ||
		title.TextFormat.Decoration != "UNDERLINE" || title.TextFormat.Direction != "LTR" ||
		title.TextFormat.AutoResize != "WIDTH_AND_HEIGHT" || title.Width <= 0 || title.Height <= 0 {
		t.Fatalf("未保存原生文字排版或测量尺寸: %+v / %v x %v", title.TextFormat, title.Width, title.Height)
	}
	assertCanvasIdle(t, primaryDir)
	assertCanvasIdle(t, secondaryDir)
}

func TestNativeCanvasSelectsCompatibilityWorkerBeforeTools(t *testing.T) {
	// This source needs Inter to recompute a placed string. Deliberately supply only Arabic.
	font, err := filepath.Abs("../testdata/fonts/NotoNaskhArabic-Regular.ttf")
	if err != nil {
		t.Fatal(err)
	}
	renderer, err := figrender.NewRenderer([]string{font})
	if err != nil {
		t.Fatal(err)
	}
	defer renderer.Close()
	path := filepath.Join(t.TempDir(), "legacy-fixture")
	if err := os.WriteFile(path, []byte("#!/bin/sh\nread -r init\nprintf '%s\\n' '{\"instructions\":\"legacy canvas\"}'\nwhile read -r tool; do printf '%s\\n' '{\"text\":\"legacy handled tool\"}'; done\n"), 0700); err != nil {
		t.Fatal(err)
	}
	backend := Native{Renderer: renderer, Font: "Noto Naskh Arabic", Fallback: Local{Executable: path}}
	unsupported, err := filepath.Abs("../testdata/fixtures/variable-override-precedence.fig")
	if err != nil {
		t.Fatal(err)
	}
	session, reply, err := backend.Open(t.Context(), Spec{
		RunID: "fixture-legacy", InputPath: unsupported, OutputDir: t.TempDir(), MaxSteps: 8,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	if reply.Instructions != "legacy canvas" {
		t.Fatal("兼容会话应转交 TS 工具")
	}
	reply, err = session.Do(Command{Action: "tool", Name: "get_selection"})
	if err != nil || reply.Text != "legacy handled tool" {
		t.Fatalf("兼容会话未固定为 TS: %+v %v", reply, err)
	}
	native, reply, err := backend.Open(t.Context(), Spec{RunID: "fixture-native", OutputDir: t.TempDir(), MaxSteps: 8})
	if err != nil {
		t.Fatal(err)
	}
	defer native.Close()
	if !strings.Contains(reply.Instructions, "native document tools") || reply.Baseline == nil {
		t.Fatal("新设计应默认使用 Go")
	}
}

func nativeCall(t *testing.T, session Session, command Command) Reply {
	t.Helper()
	reply, err := session.Do(command)
	if err != nil || reply.Error != "" {
		t.Fatalf("原生画布 %s %s 失败: %v / %s", command.Action, command.Name, err, reply.Error)
	}
	return reply
}

func assertTextLayer(t *testing.T, ctx context.Context, path, expected string) {
	t.Helper()
	doc := readTestFIG(t, ctx, path)
	title, found := doc.Layer(fig.ID{Session: 1, Local: 3})
	if !found || title.Kind != "TEXT" || title.Text != expected {
		t.Fatalf("未找到独立的文字图层 %q", expected)
	}
}

func readTestFIG(t *testing.T, ctx context.Context, path string) *fig.Document {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	doc, err := fig.Open(ctx, bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	return doc
}
