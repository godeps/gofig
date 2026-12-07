package preview

import (
	"github.com/godeps/gofig/internal/testfixture"

	"os"
	"path/filepath"
	"slices"
	"testing"

	figcodec "github.com/godeps/gofig/codec"
	figrender "github.com/godeps/gofig/render"
)

func TestMaterial3SharedTextStyleIsUsedAfterContentEdit(t *testing.T) {
	ctx := t.Context()
	file, err := os.Open(testfixture.Require(t, filepath.Join("..", "testdata", "fixtures", "material3.fig")))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		t.Fatal(err)
	}
	archive, err := figcodec.OpenArchive(file, info.Size())
	if err != nil {
		t.Fatal(err)
	}
	doc, err := figcodec.OpenDocument(ctx, archive)
	if err != nil {
		t.Fatal(err)
	}
	id := figcodec.ID{Session: 49823, Local: 12156}
	node, found := doc.Node(id)
	if !found || node.Kind != "TEXT" || node.FontSize != 18 {
		t.Fatalf("缺少 Material 3 的共享文字样式样例: %s", id)
	}
	styles := figcodec.NewStyleResolver(doc)
	style, err := styles.TextStyle(ctx, id)
	if err != nil || style.Node.ID != (figcodec.ID{Session: 53699, Local: 36024}) || style.Node.FontSize != 16 {
		t.Fatalf("样例未解析到原稿共享文字样式: %+v %v", style, err)
	}
	effective := style.ApplyText(node)
	world, _ := doc.WorldTransform(id)
	view := Viewport{Bounds: figcodec.Bounds{X: world[2], Y: world[5], Width: node.Width, Height: node.Height}, Width: 300, Height: 60}
	original, err := Frame(ctx, doc, id, view)
	if err != nil || len(original.Draws) != 14 || original.Draws[0].Op != figrender.Path {
		t.Fatalf("原稿带绑定颜色的字形未沿用原轮廓: %d %v", len(original.Draws), err)
	}
	if err := doc.SetText(ctx, id, "Go FIG"); err != nil {
		t.Fatal(err)
	}
	frame, err := Frame(ctx, doc, id, view)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(frame.Draws, func(draw figrender.Draw) bool { return draw.Op == figrender.Text })
	if i < 0 {
		t.Fatal("修改后的共享样式文字未重新排版")
	}
	draw := frame.Draws[i]
	if draw.FontFamily != effective.FontFamily || draw.FontSize != effective.FontSize || draw.Characters != "Go FIG" ||
		draw.LineHeight != effective.LineHeight.Pixels(effective.FontSize) ||
		draw.LetterSpacing != effective.LetterSpacing.Pixels(effective.FontSize) {
		t.Fatalf("重排未使用共享文字样式: %+v", draw)
	}
}
