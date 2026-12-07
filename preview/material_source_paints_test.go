package preview

import (
	"bytes"
	"math"
	"os"
	"path/filepath"
	"slices"
	"testing"

	figcodec "github.com/godeps/gofig/codec"
	"github.com/godeps/gofig/prepare"
	figrender "github.com/godeps/gofig/render"
)

func TestMaterialNativeSourcePaints(t *testing.T) {
	ctx := t.Context()
	doc := openEffectFixture(t, "material3")
	id := func(key string) figcodec.ID {
		t.Helper()
		value, err := figcodec.ParseID(key)
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
	frame := func(key string) []figrender.Draw {
		t.Helper()
		layer := id(key)
		draws, err := Frame(ctx, doc, layer, effectViewport(t, doc, layer))
		if err != nil {
			t.Fatalf("原稿图层 %s: %v", layer, err)
		}
		return draws.Draws
	}
	placedPaths := func(root, source string, stroke bool) []figcodec.GeometryPath {
		t.Helper()
		geometry, err := doc.InstanceGeometry(ctx, id(root))
		if err != nil {
			t.Fatal(err)
		}
		saved := geometry.Derived[source]
		if stroke {
			return saved.StrokeGeometry
		}
		return saved.FillGeometry
	}
	imageDraw := func(root, source, hash, blend string, fit figrender.ImageFit, alpha uint32, crop *[6]float32) figrender.Draw {
		t.Helper()
		data, err := doc.Image(ctx, hash)
		if err != nil {
			t.Fatal(err)
		}
		blendMode, _ := figrender.ParseBlendMode(blend)
		var found []figrender.Draw
		draws := frame(root)
		for i, draw := range draws {
			if draw.Op != figrender.Image {
				continue
			}
			if draw.ImageFit != fit || draw.Blend != blendMode || draw.ARGB>>24 != alpha || draw.ImageGrayscale ||
				!bytes.Equal(draw.Encoded, data) || (draw.ImageCrop == nil) != (crop == nil) ||
				crop != nil && *draw.ImageCrop != *crop {
				t.Fatalf("%s 的原图、取样或合成字段不匹配", root)
			}
			if source != "" {
				paths := placedPaths(root, source, false)
				if len(paths) != 1 || i == 0 || draws[i-1].Op != figrender.BeginClip ||
					!bytes.Equal(draws[i-1].Encoded, paths[0].Commands) {
					t.Fatalf("%s 的图片没有使用原稿放置裁切 %s", root, source)
				}
			}
			if crop != nil && !slices.ContainsFunc(draws[i+1:], func(mask figrender.Draw) bool {
				return mask.Op == figrender.BeginOpacityGroup && mask.MaskLayer == figrender.MaskDstIn
			}) {
				t.Fatalf("%s 的裁切原图缺少 Favicon 蒙版", root)
			}
			found = append(found, draw)
		}
		if len(found) != 1 {
			t.Fatalf("%s 应绘制一个原图，实际 %d", root, len(found))
		}
		return found[0]
	}
	pathDraw := func(root string, paths []figcodec.GeometryPath, stroke bool) figrender.Draw {
		t.Helper()
		if len(paths) != 1 {
			t.Fatalf("%s 的原稿轮廓数量为 %d", root, len(paths))
		}
		var found []figrender.Draw
		for _, draw := range frame(root) {
			if draw.Op == figrender.Path && draw.ShadowStroke == stroke && bytes.Equal(draw.Encoded, paths[0].Commands) {
				found = append(found, draw)
			}
		}
		if len(found) != 1 || found[0].StrokeWidth != 0 || found[0].EvenOdd != (paths[0].WindingRule == "EVENODD") {
			t.Fatalf("%s 没有按原稿路径直接绘制轮廓", root)
		}
		return found[0]
	}

	for _, key := range []string{"55141:14171", "55141:14252", "58548:7093", "53923:28220", "53923:28224"} {
		if err := prepare.CheckCompatibilityWithDrawing(ctx, doc, NewLayoutView(doc, nil).CheckInstanceDrawing, id(key)); err != nil {
			t.Fatalf("原生准入 %s: %v", key, err)
		}
	}
	for _, root := range []string{"58710:12952", "58710:12962", "58710:12942"} {
		draw := imageDraw(root, "57314:35499", "e7a16c2e9d982da7e492c5e0b20480029e3cadbf", "MULTIPLY", figrender.ImageTile, 153, nil)
		if draw.ImageScale != 1 || draw.Width != 360 || draw.Height != 80 {
			t.Fatalf("%s 的平铺尺寸有误", root)
		}
	}
	const media = "58710:12950"
	const mediaHash = "054dfe02e425078fdd66113858fbed2e929f9c10"
	imageDraw(media, "", mediaHash, "LUMINOSITY", figrender.ImageContain, 255, nil)
	crop := [6]float32{.9086782, 0, .0540859, 0, .5833334, .20477767}
	for _, root := range []string{"53923:28220", "53923:28224"} {
		imageDraw(root, "52999:30231", "d9d281a91b0b7f055f26b0743ba9d76c56849a5b", "NORMAL", 0, 255, &crop)
	}
	for _, key := range []string{"58005:8558", "58548:7296"} {
		paths, err := doc.Geometry(ctx, id(key), false)
		if err != nil {
			t.Fatal(err)
		}
		pathDraw(key, paths, false)
	}
	const wave = "58005:7989"
	pathDraw("58005:8020", placedPaths("58005:8020", wave, true), true)
	const segment = "58005:8021"
	paths := placedPaths(segment, wave, true)
	source, err := doc.Geometry(ctx, id(wave), true)
	if err != nil || len(source) != 1 || len(paths) != 1 || bytes.Equal(source[0].Commands, paths[0].Commands) {
		t.Fatalf("伸展放置必须保留与主组件不同的原稿描边: %v", err)
	}
	before := pathDraw(segment, paths, true)
	const shift = 3
	if _, err := doc.SetInstanceChildGeometry(ctx, segment+"/"+wave, figcodec.GeometryChange{X: new(float32(shift))}); err != nil {
		t.Fatal(err)
	}
	if err := doc.SetGeometry(ctx, id(media), figcodec.GeometryChange{Opacity: new(float32(.5))}); err != nil {
		t.Fatal(err)
	}
	saved, err := os.Create(filepath.Join(t.TempDir(), "edited.fig"))
	if err != nil {
		t.Fatal(err)
	}
	defer saved.Close()
	if err := doc.Write(ctx, saved); err != nil {
		t.Fatal(err)
	}
	info, err := saved.Stat()
	if err != nil {
		t.Fatal(err)
	}
	archive, err := figcodec.OpenArchive(saved, info.Size())
	if err != nil {
		t.Fatal(err)
	}
	doc = nil
	doc, err = figcodec.OpenDocument(ctx, archive)
	if err != nil {
		t.Fatal(err)
	}
	after := pathDraw(segment, paths, true)
	expected := before.Transform[2] + before.Transform[0]*shift
	if math.Abs(float64(after.Transform[2]-expected)) > 1e-4 || after.Transform[5] != before.Transform[5] {
		t.Fatalf("重开后波形移动量不符: %v → %v", before.Transform, after.Transform)
	}
	root, _ := doc.Node(id(media))
	if root.Opacity != .5 {
		t.Fatalf("重开后的原图层不透明度是 %g", root.Opacity)
	}
	imageDraw(media, "", mediaHash, "LUMINOSITY", figrender.ImageContain, 255, nil)
}
