//go:build gofig_native && cgo

package canvas

import (
	"github.com/godeps/gofig/internal/testfixture"

	"bytes"
	"encoding/base64"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	figcodec "github.com/godeps/gofig/codec"
	"github.com/godeps/gofig/codec/kiwi"
	figrender "github.com/godeps/gofig/render"
)

func TestNativeGoldRoundStrokeEdit(t *testing.T) {
	s, id := openStrokeSession(t, "gold-preview.fig", "1:72")
	ctx := t.Context()
	original, err := s.doc.Geometry(ctx, id, true)
	if err != nil || len(original) != 1 {
		t.Fatalf("Gold 描边存档: %d / %v", len(original), err)
	}
	baseline := exportStrokeLayer(t, s, id)
	baseline.check(t, -.25, 6, color.RGBA{A: 255})
	baseline.check(t, -.46, 6.45, whitePixel)
	if baseline.bounds.Width <= 16 || baseline.bounds.Height <= 11 {
		t.Fatalf("导出裁掉了圆端: %+v", baseline.bounds)
	}

	if _, err := s.setStroke(jsontext.Value(`{"id":"1:72","color":"#c02040"}`)); err != nil {
		t.Fatal(err)
	}
	reopenStrokeSession(t, s)
	node, _ := s.doc.Node(id)
	paths, err := s.doc.Geometry(ctx, id, true)
	if err != nil || !reflect.DeepEqual(paths, original) || node.StrokeAlign != "CENTER" || node.StrokeWeight != 1 {
		t.Fatalf("改色后原有对齐、宽度或轮廓改变: %s / %g / %v", node.StrokeAlign, node.StrokeWeight, err)
	}
	raster := exportStrokeLayer(t, s, id)
	raster.check(t, -.25, 6, color.RGBA{R: 192, G: 32, B: 64, A: 255})
	raster.check(t, -.46, 6.45, whitePixel)

	if _, err := s.setStroke(jsontext.Value(`{"id":"1:72","color":"#c02040","weight":2}`)); err != nil {
		t.Fatal(err)
	}
	reopenStrokeSession(t, s)
	node, _ = s.doc.Node(id)
	paths, err = s.doc.Geometry(ctx, id, true)
	if err != nil || len(paths) != 0 || node.StrokeWeight != 2 || node.StrokeJoin != "ROUND" ||
		strokeField(t, s.doc, id, "strokeCap") != "ROUND" {
		t.Fatalf("改宽后源描边语义不符: %d / %+v / %v", len(paths), node, err)
	}
	raster = exportStrokeLayer(t, s, id)
	raster.check(t, -.75, 6, color.RGBA{R: 192, G: 32, B: 64, A: 255})
	raster.check(t, -.85, 6.85, whitePixel)
}

func TestNativeMaterialStrokeBindingAndSavedOutline(t *testing.T) {
	s, id := openStrokeSession(t, "material3.fig", "50716:11372")
	ctx := t.Context()
	original, err := s.doc.Geometry(ctx, id, true)
	if err != nil || len(original) != 1 {
		t.Fatalf("Material 3 描边存档: %d / %v", len(original), err)
	}
	dash := []any{float32(0), float32(0)}
	assertBinding := func(bound bool) {
		t.Helper()
		strokes, err := figcodec.NewStyleResolver(s.doc).Paints(ctx, id, true)
		if err != nil || len(strokes) != 1 || strokes[0].Bound != bound ||
			bound && (strokes[0].ColorBinding == nil || strokes[0].ColorBinding.GUID == nil ||
				strokes[0].ColorBinding.GUID.String() != "54778:431") {
			t.Fatalf("描边颜色绑定不符: %+v / %v", strokes, err)
		}
		node, _ := s.doc.Node(id)
		paths, err := s.doc.Geometry(ctx, id, true)
		if err != nil || !reflect.DeepEqual(paths, original) || node.StrokeAlign != "INSIDE" || len(node.Children) == 0 ||
			!reflect.DeepEqual(strokeField(t, s.doc, id, "dashPattern"), dash) {
			t.Fatalf("原有描边对齐、虚线、轮廓或子树变化: %+v / %v", node, err)
		}
	}
	assertBinding(true)
	if err := s.doc.Rename(ctx, id, "Button stroke witness"); err != nil {
		t.Fatal(err)
	}
	reopenStrokeSession(t, s)
	assertBinding(true)
	raster := exportStrokeLayer(t, s, id)
	raster.check(t, 75, .5, color.RGBA{R: 202, G: 196, B: 208, A: 255})
	raster.check(t, 120, .5, color.RGBA{R: 202, G: 196, B: 208, A: 255})
	raster.check(t, 75, 1.5, color.RGBA{R: 254, G: 247, B: 255, A: 255})
	raster.check(t, 4, 4, whitePixel)

	if _, err := s.setStroke(jsontext.Value(`{"id":"50716:11372","color":"#c02040"}`)); err != nil {
		t.Fatal(err)
	}
	reopenStrokeSession(t, s)
	assertBinding(false)
	raster = exportStrokeLayer(t, s, id)
	raster.check(t, 75, .5, color.RGBA{R: 192, G: 32, B: 64, A: 255})
	raster.check(t, 75, 1.5, color.RGBA{R: 254, G: 247, B: 255, A: 255})

	if _, err := s.setStroke(jsontext.Value(`{"id":"50716:11372","color":"#c02040","weight":2}`)); err != nil {
		t.Fatal(err)
	}
	reopenStrokeSession(t, s)
	paths, err := s.doc.Geometry(ctx, id, true)
	if err != nil || len(paths) != 0 || !reflect.DeepEqual(strokeField(t, s.doc, id, "dashPattern"), dash) {
		t.Fatalf("改宽后存档轮廓或原始间隔不符: %d / %v", len(paths), err)
	}
	raster = exportStrokeLayer(t, s, id)
	raster.check(t, 75, 1.5, color.RGBA{R: 192, G: 32, B: 64, A: 255})
	raster.check(t, 75, 2.5, color.RGBA{R: 254, G: 247, B: 255, A: 255})
}

var whitePixel = color.RGBA{R: 255, G: 255, B: 255, A: 255}

type exportedStroke struct {
	pixels image.Image
	bounds figcodec.Bounds
}

func (export exportedStroke) check(t *testing.T, localX, localY float32, want color.RGBA) {
	t.Helper()
	x := int((localX - export.bounds.X) / export.bounds.Width * float32(export.pixels.Bounds().Dx()))
	y := int((localY - export.bounds.Y) / export.bounds.Height * float32(export.pixels.Bounds().Dy()))
	if !image.Pt(x, y).In(export.pixels.Bounds()) {
		t.Fatalf("坐标 (%g,%g) 对应像素 (%d,%d) 未导出: %+v", localX, localY, x, y, export.bounds)
	}
	// 参考像素取自白底画板；导出的 PNG 保留透明背景。
	r, g, b, a := export.pixels.At(x, y).RGBA()
	overWhite := func(channel uint32) uint8 { return uint8((channel + 65535 - a) / 257) }
	if got := (color.RGBA{R: overWhite(r), G: overWhite(g), B: overWhite(b), A: 255}); got != want {
		t.Fatalf("坐标 (%g,%g) 对应像素 (%d,%d) = %v，期望 %v", localX, localY, x, y, got, want)
	}
}

func openStrokeSession(t *testing.T, fixture, target string) (*nativeSession, figcodec.ID) {
	t.Helper()
	font := os.Getenv("GOFIG_TEST_FONT")
	if font == "" {
		t.Skip("设置 GOFIG_TEST_FONT 以启动原生 Skia")
	}
	renderer, err := figrender.NewRenderer([]string{font})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(renderer.Close)
	file, err := os.Open(testfixture.Require(t, filepath.Join("..", "testdata", "fixtures", fixture)))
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
	id, err := figcodec.ParseID(target)
	if err != nil {
		t.Fatal(err)
	}
	for _, page := range doc.Pages() {
		if doc.Within(page, id) {
			return &nativeSession{ctx: t.Context(), doc: doc, backend: Native{Renderer: renderer},
				page: page, selection: []figcodec.ID{id}}, id
		}
	}
	t.Fatalf("缺少原稿图层 %s", id)
	return nil, id
}

func reopenStrokeSession(t *testing.T, s *nativeSession) {
	t.Helper()
	var output bytes.Buffer
	if err := s.doc.Write(t.Context(), &output); err != nil {
		t.Fatal(err)
	}
	archive, err := figcodec.OpenArchive(bytes.NewReader(output.Bytes()), int64(output.Len()))
	if err != nil {
		t.Fatal(err)
	}
	s.doc, err = figcodec.OpenDocument(t.Context(), archive)
	if err != nil {
		t.Fatal(err)
	}
}

func exportStrokeLayer(t *testing.T, s *nativeSession, id figcodec.ID) exportedStroke {
	t.Helper()
	// 仅读取原图层的边框像素，隔离仍未支持的 Material 3 子实例。隐藏操作随临时副本回滚。
	var result exportedStroke
	isolated := errors.New("完成隔离导出")
	err := s.doc.Edit(func(doc *figcodec.Document) error {
		copy := *s
		copy.doc = doc
		node, _ := doc.Node(id)
		visible := false
		for _, child := range node.Children {
			if err := doc.SetGeometry(t.Context(), child, figcodec.GeometryChange{Visible: &visible}); err != nil {
				return err
			}
		}
		args := fmt.Sprintf(`{"ids":[%q],"scale":16,"maxEdge":3072}`, id.String())
		reply, err := copy.exportImage(jsontext.Value(args))
		if err != nil {
			return err
		}
		data, err := base64.StdEncoding.DecodeString(reply.Image.Base64)
		if err != nil {
			return err
		}
		result.pixels, err = png.Decode(bytes.NewReader(data))
		if err != nil {
			return err
		}
		bounds, found, err := copy.exportBounds([]figcodec.ID{id})
		if err != nil || !found {
			return fmt.Errorf("缺少描边导出边界: %w", err)
		}
		world, _ := doc.WorldTransform(id)
		bounds.X, bounds.Y = bounds.X-world[2], bounds.Y-world[5]
		result.bounds = bounds
		return isolated
	})
	if !errors.Is(err, isolated) {
		t.Fatal(err)
	}
	return result
}

func strokeField(t *testing.T, doc *figcodec.Document, id figcodec.ID, name string) any {
	t.Helper()
	var value any
	if err := doc.VisitFields(t.Context(), id, func(field *kiwi.Field, raw []byte) error {
		if field.Name != name {
			return nil
		}
		var err error
		value, err = field.DecodeValue(t.Context(), raw, 100)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return value
}

// 原稿中的组件集按统一半径填充；启用平滑圆角后，描边改用新的独立角轮廓。
func TestMaterialCornerEditRebuildsSavedStroke(t *testing.T) {
	s, id := openStrokeSession(t, "material3.fig", "50716:11372")
	baseline := exportStrokeLayer(t, s, id)
	baseline.check(t, 4, 4, whitePixel)
	if _, err := s.tool("update_node", jsontext.Value(`{"id":"50716:11372","top_left_radius":0,"corner_smoothing":0.5}`)); err != nil {
		t.Fatal(err)
	}
	reopenStrokeSession(t, s)
	n, _ := s.doc.Node(id)
	outlines, err := s.doc.Geometry(t.Context(), id, true)
	if err != nil || len(outlines) != 0 || !n.IndependentCorners || n.ResolvedCornerRadii()[0] != 0 || n.CornerSmoothing != .5 {
		t.Fatalf("修改后的圆角与描边存档不符: %+v, %d, %v", n, len(outlines), err)
	}
	raster := exportStrokeLayer(t, s, id)
	raster.check(t, 4, 4, whitePixel)
	raster.check(t, 4, .5, color.RGBA{R: 202, G: 196, B: 208, A: 255})
}

func TestNativeRealDashedStrokeEdit(t *testing.T) {
	purple := color.RGBA{R: 151, G: 71, B: 255, A: 255}
	red := color.RGBA{R: 192, G: 32, B: 64, A: 255}
	for _, tc := range []struct{ fixture, id string }{
		{"gold-preview.fig", "1:191"},
		{"material3.fig", "54446:25289"},
	} {
		t.Run(tc.fixture, func(t *testing.T) {
			s, id := openStrokeSession(t, tc.fixture, tc.id)
			original, err := s.doc.Geometry(t.Context(), id, true)
			if err != nil || len(original) != 1 {
				t.Fatalf("缺少原稿的虚线轮廓: %v", err)
			}
			baseline := exportStrokeLayer(t, s, id)
			baseline.check(t, 8, .5, purple)
			baseline.check(t, 12, .5, whitePixel)

			args := fmt.Sprintf(`{"id":%q,"color":"#c02040"}`, tc.id)
			if _, err := s.setStroke(jsontext.Value(args)); err != nil {
				t.Fatal(err)
			}
			reopenStrokeSession(t, s)
			preserved, err := s.doc.Geometry(t.Context(), id, true)
			if err != nil || !reflect.DeepEqual(original, preserved) {
				t.Fatalf("改色后存档轮廓变化: %v", err)
			}
			exportStrokeLayer(t, s, id).check(t, 8, .5, red)

			args = fmt.Sprintf(`{"id":%q,"weight":3}`, tc.id)
			if _, err := s.setStroke(jsontext.Value(args)); err != nil {
				t.Fatal(err)
			}
			reopenStrokeSession(t, s)
			paths, err := s.doc.Geometry(t.Context(), id, true)
			if err != nil || len(paths) != 0 ||
				!reflect.DeepEqual(strokeField(t, s.doc, id, "dashPattern"), []any{float32(10), float32(5)}) {
				t.Fatalf("改宽后存档仍含过期轮廓或丢失虚线间隔: %d / %v", len(paths), err)
			}
			repainted := exportStrokeLayer(t, s, id)
			repainted.check(t, 8, 2, red)
			repainted.check(t, 12, 2, whitePixel)
			repainted.check(t, 8, 4, whitePixel)
		})
	}
}

func TestNativeMaterialIndependentStrokeEdit(t *testing.T) {
	s, id := openStrokeSession(t, "material3.fig", "51902:7100")
	ink := color.RGBA{R: 121, G: 116, B: 126, A: 255}
	before := exportStrokeLayer(t, s, id)
	before.check(t, 25, 40.25, ink)
	if before.bounds != (figcodec.Bounds{Width: 52, Height: 40.5}) {
		t.Fatalf("原稿底边的导出范围不符: %+v", before.bounds)
	}
	if _, err := s.setStroke(jsontext.Value(`{"id":"51902:7100","align":"OUTSIDE","side_weights":[2,3,5,0],"weight":0}`)); err != nil {
		t.Fatal(err)
	}
	reopenStrokeSession(t, s)
	node, _ := s.doc.Node(id)
	shape, err := s.doc.StrokeShape(t.Context(), node)
	if err != nil || len(shape.Outlines) != 0 || shape.Sides == nil || *shape.Sides != ([4]float32{2, 3, 5, 0}) {
		t.Fatalf("独立边宽写回不符: %+v / %v", shape, err)
	}
	after := exportStrokeLayer(t, s, id)
	if after.bounds != (figcodec.Bounds{Y: -2, Width: 55, Height: 47}) {
		t.Fatalf("非对称描边的导出范围不符: %+v", after.bounds)
	}
	after.check(t, 25, -1.5, ink)
	after.check(t, 54.5, 20, ink)
	after.check(t, 25, 44.5, ink)
	after.check(t, 53.5, 44.5, ink)
	if _, err := s.setStroke(jsontext.Value(`{"id":"51902:7100","color":"#c02040","side_weights":[2,-3,5,0]}`)); err == nil {
		t.Fatal("接受了无效的边宽")
	}
	reopenStrokeSession(t, s)
	afterFailure := exportStrokeLayer(t, s, id)
	afterFailure.check(t, 54.5, 20, ink)
	if afterFailure.bounds != after.bounds {
		t.Fatal("失败操作更改了原图")
	}
}
