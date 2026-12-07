//go:build gofig_native && cgo

package preview

import (
	"bytes"
	"image/color"
	"image/png"
	"os"
	"slices"
	"testing"

	figcodec "github.com/godeps/gofig/codec"
	figrender "github.com/godeps/gofig/render"
)

// 用两个重叠的兄弟节点区分布局顺序与画布叠放顺序，并覆盖再次编辑、保存及重开。
func TestStackPaintOrderSurvivesReopen(t *testing.T) {
	ctx := t.Context()
	font := os.Getenv("GOFIG_TEST_FONT")
	if font == "" {
		t.Skip("设置 GOFIG_TEST_FONT 以验证重叠区域像素")
	}
	renderer, err := figrender.NewRenderer([]string{font})
	if err != nil {
		t.Fatal(err)
	}
	defer renderer.Close()
	doc, err := figcodec.NewDocument(ctx, "层叠")
	if err != nil {
		t.Fatal(err)
	}
	bounds := figcodec.Bounds{Width: 10, Height: 10}
	frame, err := doc.AddLayer(ctx, figcodec.LayerSpec{Parent: doc.Pages()[0], Kind: "FRAME", Bounds: bounds})
	if err != nil {
		t.Fatal(err)
	}
	var ids []figcodec.ID
	for _, fill := range []figcodec.Color{{R: 1, A: 1}, {B: 1, A: 1}} {
		id, err := doc.AddLayer(ctx, figcodec.LayerSpec{Parent: frame, Kind: "RECTANGLE", Bounds: bounds, Solid: &fill})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	layout := figcodec.StackLayout{Direction: "HORIZONTAL", PrimarySize: "FIXED", CounterSize: "FIXED"}
	for _, reverse := range []bool{false, true, false} {
		layout.ReverseZIndex = reverse
		if err := doc.SetStackLayout(ctx, frame, layout); err != nil {
			t.Fatal(err)
		}
		var saved bytes.Buffer
		if err := doc.Write(ctx, &saved); err != nil {
			t.Fatal(err)
		}
		archive, err := figcodec.OpenArchive(bytes.NewReader(saved.Bytes()), int64(saved.Len()))
		if err != nil {
			t.Fatal(err)
		}
		doc, err = figcodec.OpenDocument(ctx, archive)
		if err != nil {
			t.Fatal(err)
		}
		node, ok := doc.Node(frame)
		if !ok || node.Stack.ReverseZIndex != reverse || !slices.Equal(ids, node.Children) {
			t.Fatalf("重开后子项次序或叠放标记错误: %v, %v", node.Children, node.Stack)
		}
		draws, err := Frame(ctx, doc, frame, Viewport{Bounds: bounds, Width: 10, Height: 10})
		if err != nil {
			t.Fatal(err)
		}
		out, err := renderer.PNG(ctx, draws)
		if err != nil {
			t.Fatal(err)
		}
		raster, err := png.Decode(bytes.NewReader(out))
		if err != nil {
			t.Fatal(err)
		}
		want := color.RGBA{B: 255, A: 255}
		if reverse {
			want = color.RGBA{R: 255, A: 255}
		}
		if got := color.RGBAModel.Convert(raster.At(5, 5)); got != want {
			t.Fatalf("首项置顶 %t: 重叠像素 %v, 需要 %v", reverse, got, want)
		}
	}
}
