//go:build gofig_native && cgo

package preview

import (
	"bytes"
	"image/color"
	"image/png"
	"testing"

	figcodec "github.com/godeps/gofig/codec"
	figrender "github.com/godeps/gofig/render"
)

func TestRealPlacedContainerCorners(t *testing.T) {
	ctx := t.Context()
	renderer := cornerTestRenderer(t)
	white := color.RGBA{255, 255, 255, 255}
	for _, sample := range []struct {
		name, file, id string
		set            bool
	}{
		{"GoldInstance", "gold-preview.fig", "1:193", false},
		{"MaterialSection", "material3.fig", "55870:2704", false},
		{"MaterialComponentSetSurface", "material3.fig", "50723:10929", true},
	} {
		t.Run(sample.name, func(t *testing.T) {
			doc := openSizingFixture(t, sample.file)
			id := sizingID(t, sample.id)
			initial, _ := doc.Node(id)
			if !initial.SupportsRectCorners() || !initial.IndependentCorners || initial.ComponentSet != sample.set {
				t.Fatalf("原稿容器或圆角标记错误: %s %s", initial.Kind, id)
			}
			view := sizingViewport(t, doc, id, 32, 32)
			view.Width, view.Height = 64, 64
			raster := func(doc *figcodec.Document) ([]byte, color.RGBA) {
				t.Helper()
				var frame figrender.Frame
				var err error
				layout := NewLayoutView(doc, renderer)
				if sample.set {
					// 此处专测导出的集合自身；变体内部组件的属性路径由放置走查覆盖。
					n, nodeErr := layout.Node(ctx, id)
					if nodeErr != nil {
						t.Fatal(nodeErr)
					}
					b := frameBuilder{doc: doc, styles: layout.styles, layout: layout, frame: figrender.Frame{Width: 64, Height: 64, BackgroundARGB: 0xffffffff}}
					err = b.visitLayer(ctx, n, [6]float32{2, 0, 0, 0, 2, 0}, identityTransform, nil, nil, false, func(*paintMasks) error { return nil })
					frame = b.frame
				} else {
					frame, err = layout.SelectionFrame(ctx, []figcodec.ID{id}, view)
				}
				if err != nil {
					t.Fatal(err)
				}
				data, err := renderer.PNG(ctx, frame)
				if err != nil {
					t.Fatal(err)
				}
				img, err := png.Decode(bytes.NewReader(data))
				if err != nil {
					t.Fatal(err)
				}
				return data, color.RGBAModel.Convert(img.At(1, 1)).(color.RGBA)
			}
			before, corner := raster(doc)
			var change figcodec.GeometryChange
			if initial.Kind == "INSTANCE" {
				if corner != white {
					t.Fatalf("圆角实例初始角像素为 %v", corner)
				}
				change.CornerRadii[0] = new(float32(0))
			} else {
				if sample.set {
					if corner != white {
						t.Fatalf("原稿无填充或描边的组件集出现了编辑器边框: %v", corner)
					}
					if err := doc.SetSolidFill(ctx, id, figcodec.Color{B: 1, A: 1}); err != nil {
						t.Fatal(err)
					}
					_, corner = raster(doc)
					if corner != (color.RGBA{0, 0, 255, 255}) {
						t.Fatalf("统一半径为零时组件集的独立角改变了导出填充: %v", corner)
					}
				} else if corner == white {
					t.Fatal("分区原稿的统一半径为零，应填满左上角")
				}
				change.Radius = new(float32(24))
			}
			if err := doc.SetGeometry(ctx, id, change); err != nil {
				t.Fatal(err)
			}
			after, corner := raster(doc)
			if bytes.Equal(before, after) || (initial.Kind == "INSTANCE") != (corner != white) {
				t.Fatalf("编辑后角像素未按容器语义改变: %v", corner)
			}
			doc = saveSizingFixture(t, doc)
			reopened, _ := doc.Node(id)
			if reopened.ComponentSet != initial.ComponentSet || !reopened.IndependentCorners {
				t.Fatal("重开丢失原稿圆角声明")
			}
			got, _ := raster(doc)
			if !bytes.Equal(after, got) {
				t.Fatal("保存重开后原稿角像素改变")
			}
		})
	}
}
