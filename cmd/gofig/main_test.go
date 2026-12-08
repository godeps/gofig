package main

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/godeps/gofig"
	figcodec "github.com/godeps/gofig/codec"
)

func TestComposeInspectAndEdit(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	pngFile := filepath.Join(dir, "background.png")
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, image.NewRGBA(image.Rect(0, 0, 3, 3))); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(pngFile, encoded.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	input := filepath.Join(dir, "poster.fig")
	args := []string{"compose", "--image", pngFile, "--title", "第一版", "--output", input}
	if err := run(ctx, args, io.Discard, io.Discard); err != nil {
		t.Fatal(err)
	}
	var info bytes.Buffer
	if err := run(ctx, []string{"inspect", "--input", input}, &info, io.Discard); err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(info.Bytes(), []byte(`"childCount":2`)) {
		t.Fatalf("输出缺少图层数: %s", info.String())
	}
	if err := run(ctx, args, io.Discard, io.Discard); err == nil {
		t.Fatal("覆盖了既有文件")
	}
	output := filepath.Join(dir, "updated.fig")
	if err := run(ctx, []string{"set-text", "--input", input, "--output", output, "--id", "1:2", "--text", "第二版"},
		io.Discard, io.Discard); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(output)
	if err != nil {
		t.Fatal(err)
	}
	doc, err := fig.Open(ctx, bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	layer, ok := doc.Layer(fig.ID{Session: 1, Local: 2})
	if !ok || layer.Kind != "TEXT" || layer.Text != "第二版" {
		t.Fatalf("编辑后的文字层不符: %+v", layer)
	}
}

func TestResizeGoldPreviewComponentFromCLI(t *testing.T) {
	ctx := t.Context()
	input := filepath.Join("..", "..", "testdata", "fixtures", "gold-preview.fig")
	open := func(path string) *fig.Document {
		t.Helper()
		file, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = file.Close() })
		info, err := file.Stat()
		if err != nil {
			t.Fatal(err)
		}
		doc, err := fig.Open(ctx, file, info.Size())
		if err != nil {
			t.Fatal(err)
		}
		return doc
	}
	root, child := fig.ID{Session: 1, Local: 36}, fig.ID{Session: 1, Local: 37}
	doc := open(input)
	parent, parentFound := doc.Layer(root)
	before, childFound := doc.Layer(child)
	if !parentFound || !childFound || parent.Width <= 0 || parent.Height <= 0 || before.Parent != root {
		t.Fatal("Gold Preview 的源组件及其矢量层不符")
	}
	output := filepath.Join(t.TempDir(), "resized.fig")
	if err := run(ctx, []string{"resize", "--input", input, "--output", output, "--id", root.String(), "--width", "80", "--height", "26"},
		io.Discard, io.Discard); err != nil {
		t.Fatal(err)
	}
	result := open(output)
	placed, _ := result.Layer(root)
	after, _ := result.Layer(child)
	width := float32(float64(before.Width) * (80 / float64(parent.Width)))
	height := float32(float64(before.Height) * (26 / float64(parent.Height)))
	if placed.Width != 80 || placed.Height != 26 || after.Width != width || after.Height != height || after.Parent != root {
		t.Fatalf("CLI 生成的 FIG 重开后图层约束不符: %+v / %+v", placed, after)
	}
}

func TestResizeCLIWithOneAxisKeepsSourceRatio(t *testing.T) {
	ctx := t.Context()
	doc, err := figcodec.NewDocument(ctx, "尺寸")
	if err != nil {
		t.Fatal(err)
	}
	id, err := doc.AddLayer(ctx, figcodec.LayerSpec{
		Parent: doc.Pages()[0], Kind: "RECTANGLE", Bounds: figcodec.Bounds{Width: 50, Height: 20},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := doc.SetTargetAspectRatio(ctx, id, &figcodec.AspectRatioTarget{X: 50, Y: 20}); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	input := filepath.Join(dir, "source.fig")
	var data bytes.Buffer
	if err := doc.Write(ctx, &data); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(input, data.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	output := filepath.Join(dir, "resized.fig")
	if err := run(ctx, []string{"resize", "--input", input, "--output", output, "--id", id.String(), "--height", "32"}, io.Discard, io.Discard); err != nil {
		t.Fatal(err)
	}
	saved, err := os.ReadFile(output)
	if err != nil {
		t.Fatal(err)
	}
	reopened, err := fig.Open(ctx, bytes.NewReader(saved), int64(len(saved)))
	if err != nil {
		t.Fatal(err)
	}
	layer, _ := reopened.Layer(id)
	if layer.Width != 80 || layer.Height != 32 || *layer.TargetAspectRatio != (figcodec.AspectRatioTarget{X: 50, Y: 20}) {
		t.Fatalf("命令的单轴输入未保持原始锁: %+v", layer)
	}
}

// Fonts reported as supported are not necessarily installed.
func TestFontsRegistryCLI(t *testing.T) {
	var output bytes.Buffer
	if err := run(context.Background(), []string{"fonts"}, &output, io.Discard); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"Alibaba Sans", "阿里巴巴普惠体", "阿里妈妈数黑体", "钉钉进步体", "vendor-free-commercial"} {
		if !bytes.Contains(output.Bytes(), []byte(name)) {
			t.Fatalf("font listing lacks %q: %s", name, output.String())
		}
	}
	if err := run(context.Background(), []string{"fonts", "--unsupported"}, io.Discard, io.Discard); err == nil {
		t.Fatal("unknown flag accepted")
	}
}
