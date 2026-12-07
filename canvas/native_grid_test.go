//go:build gofig_native && cgo

package canvas

import (
	"github.com/godeps/gofig/internal/testfixture"

	"bytes"
	"encoding/json/jsontext"
	"image"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"testing"

	figcodec "github.com/godeps/gofig/codec"
	figpreview "github.com/godeps/gofig/preview"
	figrender "github.com/godeps/gofig/render"
)

func TestNativeMaterialGridResizePixelsAndReopen(t *testing.T) {
	font := os.Getenv("GOFIG_TEST_FONT")
	if font == "" {
		t.Skip("设置 GOFIG_TEST_FONT 以运行 Material 网格像素验收")
	}
	ctx := t.Context()
	renderer, err := figrender.NewRenderer([]string{font})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(renderer.Close)

	parse := func(value string) figcodec.ID {
		t.Helper()
		id, err := figcodec.ParseID(value)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	target, peer := parse("58027:76098"), parse("58694:34208")
	mainRipple, peerRipple := parse("58699:45374"), parse("58699:45372")
	first, second := parse("58027:76099"), parse("58694:33833")
	backend := Native{Renderer: renderer, Font: "Inter"}
	outputDir := t.TempDir()
	open := func(path string) *nativeSession {
		t.Helper()
		// 选择直接父容器，使尺寸编辑可以重排同一纵向栈。
		session, _, err := backend.Open(ctx, Spec{
			RunID: "material-grid", InputPath: path, OutputDir: outputDir,
			SelectionIDs: []string{"58027:76095"}, MaxSteps: 4,
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(session.Close)
		return session.(*nativeSession)
	}

	input := testfixture.Require(t, filepath.Join("..", "testdata", "fixtures", "material3.fig"))
	session := open(input)
	if err := session.doc.CheckGridLayout(ctx, target); err != nil {
		t.Fatal(err)
	}
	// Ripple 是受选中网格移动的真实矢量。局部视口避免扩展兄弟图层中的实例覆盖。
	raster := func(doc *figcodec.Document, grid, ripple figcodec.ID) ([]byte, image.Rectangle) {
		t.Helper()
		origin, found := doc.WorldTransform(grid)
		if !found || !doc.Within(grid, ripple) {
			t.Fatal("缺少源网格或其 Ripple 图层")
		}
		frame, err := figpreview.Frame(ctx, doc, ripple, figpreview.Viewport{
			Bounds: figcodec.Bounds{X: origin[2] + 310, Y: origin[5], Width: 180, Height: 80},
			Width:  180, Height: 80,
		})
		if err != nil {
			t.Fatal(err)
		}
		data, err := renderer.PNG(ctx, frame)
		if err != nil {
			t.Fatal(err)
		}
		pixels, err := png.Decode(bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		var ink image.Rectangle
		for y := range pixels.Bounds().Dy() {
			for x := range pixels.Bounds().Dx() {
				r, g, b, _ := pixels.At(x, y).RGBA()
				if r != 0xffff || g != 0xffff || b != 0xffff {
					ink = ink.Union(image.Rect(x, y, x+1, y+1))
				}
			}
		}
		if ink.Empty() {
			t.Fatalf("原生 PNG 缺少源矢量 %s", ripple)
		}
		return data, ink
	}
	before, beforeInk := raster(session.doc, target, mainRipple)
	peerBefore, _ := raster(session.doc, peer, peerRipple)
	peerGeometry, _ := session.doc.Node(peer)
	reply, err := session.Do(Command{Action: "tool", Name: "resize_node",
		Args: jsontext.Value(`{"id":"58027:76098","width":637,"height":119}`)})
	if err != nil || reply.Error != "" {
		t.Fatalf("原生 resize_node: %v / %s", err, reply.Error)
	}
	after, afterInk := raster(session.doc, target, mainRipple)
	peerAfter, _ := raster(session.doc, peer, peerRipple)
	// 第四列中心增加 3.5 个份额；总宽增加 100，五列各增 20。
	if bytes.Equal(before, after) || math.Abs(float64(afterInk.Min.X-beforeInk.Min.X-70)) > 1 ||
		math.Abs(float64(afterInk.Max.X-beforeInk.Max.X-70)) > 1 || beforeInk.Min.Y != afterInk.Min.Y {
		t.Fatalf("源矢量像素移动 %v → %v，期望水平移动 70 像素", beforeInk, afterInk)
	}
	if !bytes.Equal(peerBefore, peerAfter) {
		t.Fatal("同一纵向栈中未编辑的网格像素发生改变")
	}

	path := filepath.Join(outputDir, "grid-edited.fig")
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	writeErr := session.doc.Write(ctx, file)
	if err := file.Close(); writeErr != nil || err != nil {
		t.Fatalf("保存完整 FIG: %v / %v", writeErr, err)
	}
	reopened := open(path)
	if err := reopened.doc.CheckGridLayout(ctx, target); err != nil {
		t.Fatal(err)
	}
	grid, _ := reopened.doc.Node(target)
	if grid.Width != 637 || grid.Height != 119 {
		t.Fatalf("重开的网格尺寸 %g × %g", grid.Width, grid.Height)
	}
	for id, want := range map[figcodec.ID]float32{first: 43.7, second: 169.1} {
		node, ok := reopened.doc.Node(id)
		if !ok || math.Abs(float64(node.Transform[2]-want)) > 0.001 || node.Transform[5] != 8.25 || node.Width != 48 || node.Height != 48 {
			t.Fatalf("重开的图层 %s 几何：%v %g × %g", id, node.Transform, node.Width, node.Height)
		}
	}
	peerReopened, _ := reopened.doc.Node(peer)
	if peerReopened.Transform != peerGeometry.Transform || peerReopened.Width != peerGeometry.Width || peerReopened.Height != peerGeometry.Height {
		t.Fatal("同一纵向栈中未编辑的网格几何发生改变")
	}
	reopenedPNG, _ := raster(reopened.doc, target, mainRipple)
	reopenedPeerPNG, _ := raster(reopened.doc, peer, peerRipple)
	if !bytes.Equal(after, reopenedPNG) || !bytes.Equal(peerBefore, reopenedPeerPNG) {
		t.Fatal("原生 PNG 在完整 FIG 重开后发生改变")
	}
}
