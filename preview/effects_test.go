package preview

import (
	"github.com/godeps/gofig/internal/testfixture"

	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	figcodec "github.com/godeps/gofig/codec"
	figrender "github.com/godeps/gofig/render"
)

func openEffectFixture(t *testing.T, name string) *figcodec.Document {
	t.Helper()
	file, err := os.Open(testfixture.Require(t, filepath.Join("..", "testdata", "fixtures", name+".fig")))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { file.Close() })
	info, err := file.Stat()
	if err != nil {
		t.Fatal(err)
	}
	archive, err := figcodec.OpenArchive(file, info.Size())
	if err != nil {
		t.Fatal(err)
	}
	doc, err := figcodec.OpenDocument(t.Context(), archive)
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

func reopenEffectFixture(t *testing.T, doc *figcodec.Document) *figcodec.Document {
	t.Helper()
	var raw bytes.Buffer
	if err := doc.Write(t.Context(), &raw); err != nil {
		t.Fatal(err)
	}
	archive, err := figcodec.OpenArchive(bytes.NewReader(raw.Bytes()), int64(raw.Len()))
	if err != nil {
		t.Fatal(err)
	}
	result, err := figcodec.OpenDocument(t.Context(), archive)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func effectViewport(t *testing.T, doc *figcodec.Document, id figcodec.ID) Viewport {
	t.Helper()
	node, found := doc.Node(id)
	if !found {
		t.Fatalf("缺少原稿图层 %s", id)
	}
	world, _ := doc.WorldTransform(id)
	return Viewport{Bounds: figcodec.Bounds{X: world[2] - 20, Y: world[5] - 20, Width: node.Width + 40, Height: node.Height + 40},
		Width: int(node.Width) + 40, Height: int(node.Height) + 40}
}

func TestEffectStyleAndNormalEditsSurviveReopen(t *testing.T) {
	doc := openEffectFixture(t, "material3")
	id := figcodec.ID{Session: 50716, Local: 11404}
	style := figcodec.ID{Session: 50732, Local: 11524}
	viewport := effectViewport(t, doc, id)
	node, _ := doc.Node(id)
	if node.Kind != "SYMBOL" || len(node.Children) != 1 || !node.ClipsContent {
		t.Fatalf("首个 Material 样例布局改变: %+v", node)
	}
	ctx := t.Context()
	resolver := figcodec.NewStyleResolver(doc)
	before, err := resolver.Effects(ctx, id)
	if err != nil || len(before) != 2 || before[0].Spread != 1 || before[1].Spread != 0 ||
		before[0].Color.A != .15 || before[1].Color.A != .3 || !before[0].ShowBehind || !before[1].ShowBehind {
		t.Fatalf("渲染效果和原稿不符: %+v, %v", before, err)
	}
	styleEffects, err := resolver.Effects(ctx, style)
	if err != nil || !slices.Equal(before, styleEffects) {
		t.Fatalf("共享效果样式不符: %+v, %v", styleEffects, err)
	}
	move, width := node.Transform[2]+4, node.Width+8
	if err := doc.SetGeometry(ctx, id, figcodec.GeometryChange{X: &move, Width: &width}); err != nil {
		t.Fatal(err)
	}
	if err := doc.SetSolidFill(ctx, id, figcodec.Color{R: 1, A: 1}); err != nil {
		t.Fatal(err)
	}
	edited, err := Frame(ctx, doc, id, viewport)
	if err != nil {
		t.Fatal(err)
	}
	if len(edited.Draws) <= 4 || edited.Draws[0].Op != figrender.ShadowShape || edited.Draws[0].Width != width ||
		edited.Draws[0].Transform[2] != 24 || edited.Draws[1].Op != figrender.ShadowShape || edited.Draws[2].ARGB != 0xffff0000 {
		t.Fatalf("移动、缩放和改填充没有更新效果和真实子树: %v", edited.Draws)
	}
	doc = reopenEffectFixture(t, doc)
	reopened, err := Frame(ctx, doc, id, viewport)
	if err != nil || !reflect.DeepEqual(edited, reopened) {
		t.Fatalf("保存并重开改变了绘制批次: %v", err)
	}
}
