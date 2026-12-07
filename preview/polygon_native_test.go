//go:build gofig_native && cgo

package preview

import (
	"bytes"
	"math"
	"testing"

	figcodec "github.com/godeps/gofig/codec"
)

func TestNativeGoldPolygonEditsSurviveReopen(t *testing.T) {
	ctx := t.Context()
	doc := openEffectFixture(t, "gold-preview")
	renderer := cornerTestRenderer(t)
	count := 0
	for _, id := range doc.Nodes() {
		n, _ := doc.Node(id)
		if !n.IsPolygon() {
			continue
		}
		count++
		t.Run(id.String(), func(t *testing.T) {
			world, _ := doc.WorldTransform(id)
			minX, minY := float32(math.Inf(1)), float32(math.Inf(1))
			maxX, maxY := -minX, -minY
			for _, x := range [...]float32{0, n.Width} {
				for _, y := range [...]float32{0, n.Height} {
					px, py := world[0]*x+world[1]*y+world[2], world[3]*x+world[4]*y+world[5]
					minX, maxX, minY, maxY = min(minX, px), max(maxX, px), min(minY, py), max(maxY, py)
				}
			}
			view := Viewport{Bounds: figcodec.Bounds{X: minX - 2, Y: minY - 2, Width: maxX - minX + 4, Height: maxY - minY + 4}, Width: 128, Height: 128}
			draw := func(d *figcodec.Document) []byte {
				t.Helper()
				f, err := Frame(ctx, d, id, view)
				if err != nil || len(f.Draws) == 0 {
					t.Fatalf("原生选区缺少轮廓: %v", err)
				}
				png, err := renderer.PNG(ctx, f)
				if err != nil {
					t.Fatal(err)
				}
				return png
			}
			if !n.Visible {
				hidden, err := Frame(ctx, doc, id, view)
				if err != nil || len(hidden.Draws) != 0 {
					t.Fatalf("隐藏的原稿形状仍有绘制: %d，%v", len(hidden.Draws), err)
				}
				show := true
				if err := doc.SetGeometry(ctx, id, figcodec.GeometryChange{Visible: &show}); err != nil {
					t.Fatal(err)
				}
				// 两个隐藏的形状都是白色，放在白色选区中显式换色，再验证轮廓编辑。
				if err := doc.SetSolidFill(ctx, id, figcodec.Color{R: .8, B: .25, A: 1}); err != nil {
					t.Fatal(err)
				}
			}
			before := draw(doc)
			points := uint32(7)
			if n.PointCount == points {
				points = 4
			}
			smooth := float32(.5)
			change := figcodec.GeometryChange{PointCount: &points, CornerSmoothing: &smooth}
			if n.Kind == "STAR" {
				ratio := float32(.6)
				change.StarInnerRadius = &ratio
			}
			if err := doc.SetGeometry(ctx, id, change); err != nil {
				t.Fatal(err)
			}
			after := draw(doc)
			if bytes.Equal(before, after) {
				t.Fatal("点数修改没有改变导出像素")
			}
			reopened := reopenEffectFixture(t, doc)
			stored, _ := reopened.Node(id)
			if stored.PointCount != points || stored.CornerSmoothing != smooth || n.Kind == "STAR" && stored.StarInnerRadius != .6 {
				t.Fatal("重开后丢失星形或多边形参数")
			}
			if !bytes.Equal(after, draw(reopened)) {
				t.Fatal("重开后多边形像素改变")
			}
		})
	}
	if count != 6 {
		t.Fatalf("Gold 原稿多边形和星形数变为 %d", count)
	}
}
