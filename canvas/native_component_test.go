package canvas

import (
	"github.com/godeps/gofig/internal/testfixture"

	"bytes"
	"crypto/sha256"
	"encoding/json/jsontext"
	"fmt"
	"io"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	figcodec "github.com/godeps/gofig/codec"
	"github.com/godeps/gofig/codec/kiwi"
	figpreview "github.com/godeps/gofig/preview"
	figrender "github.com/godeps/gofig/render"
)

func TestNativeComponentSelectionEditRoundTrip(t *testing.T) {
	testNativeComponentSelection(t, Native{Font: "DejaVu Sans"}, nil)
}

func testNativeComponentSelection(t *testing.T, backend Native,
	checkPixels func(*testing.T, *nativeSession, string, string, bool, func(*nativeSession, figcodec.ID) figrender.Frame) (after func(), reopened func(*nativeSession))) {
	for _, sample := range []struct {
		file, id, nested, definition, replacement, vector string
		sibling                                           string
		pathBytes                                         int
		scale                                             float32
		public                                            bool
		matrix                                            [4]float32
	}{
		{"gold-preview.fig", "1:1687", "1:1608", "1:1607", "1:1609", "1:1610", "1:1688", 220, 1, false, [4]float32{1, 0, 0, 1}},
		{"gold-preview.fig", "1:3471", "", "1:36", "", "1:37", "", 103, 1, true, [4]float32{1, 0, 0, 1}},
		{"material3.fig", "50731:12313", "51525:5221", "51525:5218", "50656:8979", "50656:8978", "", 138, 1, false, [4]float32{-1, 8.742278e-08, -8.742278e-08, -1}},
		{"material3.fig", "56576:34608", "", "54626:27712", "", "54626:27715", "", 738, 1.0013634, true, [4]float32{1, 0, 0, 1}},
	} {
		t.Run(sample.file+"/"+sample.id, func(t *testing.T) {
			ctx := t.Context()
			input := testfixture.Require(t, filepath.Join("..", "testdata", "fixtures", sample.file))
			dir := t.TempDir()
			open := func(path string) *nativeSession {
				t.Helper()
				spec := Spec{InputPath: path, OutputDir: dir, SelectionIDs: []string{sample.id}, MaxSteps: 4}
				if sample.public && backend.Renderer != nil {
					session, _, err := backend.Open(ctx, spec)
					if err != nil {
						t.Fatal(err)
					}
					return session.(*nativeSession)
				}
				session := &nativeSession{ctx: ctx, spec: spec, backend: backend}
				if sample.public {
					if _, err := session.start(); err != nil {
						t.Fatal(err)
					}
				} else if err := session.openDocument(); err != nil {
					t.Fatal(err)
				}
				return session
			}
			execute := func(s *nativeSession, name, args string) Reply {
				t.Helper()
				reply, err := s.Do(Command{Action: "tool", Name: name, Args: jsontext.Value(args)})
				if err != nil || reply.Error != "" {
					t.Fatalf("画布工具 %s 失败: %s %v", name, reply.Error, err)
				}
				return reply
			}
			frame := func(s *nativeSession, id figcodec.ID) figrender.Frame {
				t.Helper()
				// Frame draws in page coordinates. The public export crop has its own
				// pivot convention and may fall outside a half-turned component.
				layer, err := s.currentLayout().Node(ctx, id)
				if err != nil {
					t.Fatal(err)
				}
				world, _, err := s.currentLayout().WorldTransform(ctx, id)
				if err != nil {
					t.Fatal(err)
				}
				box := transformVisualBounds([4]float32{0, 0, layer.Width, layer.Height}, world)
				bounds := box.viewportBounds()
				if bounds.Width <= 0 || bounds.Height <= 0 {
					t.Fatal("实例没有可见的世界坐标范围")
				}
				result, err := figpreview.Frame(ctx, s.doc, id, figpreview.Viewport{Bounds: bounds, Width: 128, Height: 128})
				if err != nil {
					t.Fatal(err)
				}
				return result
			}
			session := open(input)
			defer session.Close()
			id, _ := figcodec.ParseID(sample.id)
			beforeNode, _ := session.doc.Node(id)
			var foundOutline, foundSwap bool
			vectorPath := sample.id + "/" + sample.vector
			if sample.nested != "" {
				vectorPath = sample.id + "/" + sample.nested + "/" + sample.vector
			} else {
				foundSwap = true
			}
			err := session.doc.WalkInstance(ctx, id, func(layer figcodec.InstanceOccurrence, children func() error) error {
				if layer.Path == sample.id && layer.Scale != sample.scale {
					t.Fatalf("实例缩放错误: %g，期望 %g", layer.Scale, sample.scale)
				}
				if layer.Path == sample.id+"/"+sample.nested {
					foundSwap = layer.Definition.String() == sample.replacement
				}
				if layer.Path == vectorPath {
					paths := layer.FillOutline.Paths
					if sample.sibling != "" {
						paths = layer.StrokeOutline.Paths
					}
					foundOutline = len(paths) == 1 && len(paths[0].Commands) == sample.pathBytes
				}
				return children()
			})
			if err != nil || !foundSwap || !foundOutline || beforeNode.MainSymbol.String() != sample.definition {
				t.Fatalf("原稿的替换或派生路径未生效: %v %v %v", err, foundSwap, foundOutline)
			}
			sources := []string{sample.definition, sample.nested, sample.replacement, sample.vector}
			if sample.sibling != "" {
				sources = append(sources, sample.sibling)
			}
			originalFields := make(map[string]map[string][32]byte)
			for _, source := range sources {
				if source != "" {
					originalFields[source] = componentRecordFields(t, session.doc, source)
				}
			}
			instanceFields := componentRecordFields(t, session.doc, sample.id)
			before := frame(session, id)
			if !slices.ContainsFunc(before.Draws, func(draw figrender.Draw) bool {
				return draw.Op == figrender.Path && len(draw.Encoded) == sample.pathBytes
			}) {
				t.Fatal("普通预览未绘出原稿实例保存的路径")
			}
			if sample.sibling != "" {
				sibling, _ := figcodec.ParseID(sample.sibling)
				if reflect.DeepEqual(before, frame(session, sibling)) {
					t.Fatal("共享主组件的两个真实实例产生了相同的替换图标")
				}
			}
			var afterPixels func()
			var reopenedPixels func(*nativeSession)
			if checkPixels != nil {
				afterPixels, reopenedPixels = checkPixels(t, session, sample.id, sample.sibling, sample.public, frame)
			}
			x := beforeNode.Transform[2] + 9
			if sample.public {
				execute(session, "update_node", fmt.Sprintf(`{"id":%q,"x":%g,"opacity":0.5}`, sample.id, x))
			} else {
				opacity := float32(.5)
				if err := session.doc.SetGeometry(ctx, id, figcodec.GeometryChange{X: &x, Opacity: &opacity}); err != nil {
					t.Fatal(err)
				}
				// 内部组件页的直接 codec 编辑绕过 update_node，不能沿用先前的导出边界。
				session.layout = nil
			}
			after := frame(session, id)
			if len(after.Draws) != len(before.Draws)+2 || after.Draws[0].Op != figrender.BeginOpacityGroup ||
				after.Draws[0].ARGB>>24 != 128 || after.Draws[len(after.Draws)-1].Op != figrender.EndGroup {
				t.Fatalf("普通预览未保留编辑后的根透明度和子层: %v", after.Draws)
			}
			if afterPixels != nil {
				afterPixels()
			}

			saved, err := session.writeArtifact("component-roundtrip.fig", maxFIG, func(file io.Writer) error {
				return session.doc.Write(ctx, file)
			})
			if err != nil {
				t.Fatal(err)
			}
			reopened := open(filepath.Join(dir, saved.Path))
			defer reopened.Close()
			reopenedNode, _ := reopened.doc.Node(id)
			transform := reopenedNode.Transform
			if reopenedNode.MainSymbol != beforeNode.MainSymbol || transform[2] != x || reopenedNode.Opacity != .5 ||
				([4]float32{transform[0], transform[1], transform[3], transform[4]}) != sample.matrix {
				t.Fatalf("重开后放置身份、编辑或原始仿射变换丢失: %+v", reopenedNode)
			}
			if !reflect.DeepEqual(after, frame(reopened, id)) {
				t.Fatal("重开后有效路径或变换改变")
			}
			if reopenedPixels != nil {
				reopenedPixels(reopened)
			}
			reopenedFields := componentRecordFields(t, reopened.doc, sample.id)
			delete(instanceFields, "transform")
			delete(reopenedFields, "transform")
			delete(instanceFields, "opacity")
			delete(reopenedFields, "opacity")
			if !reflect.DeepEqual(instanceFields, reopenedFields) {
				t.Fatal("修改放置改写了原始实例覆盖或其他字段")
			}
			for source, fields := range originalFields {
				if !reflect.DeepEqual(fields, componentRecordFields(t, reopened.doc, source)) {
					t.Fatalf("修改放置改写了源图层或兄弟实例 %s", source)
				}
			}
		})
	}
}

func TestGoldScaledComponentDrawingAndSourceRoundTrip(t *testing.T) {
	ctx := t.Context()
	input := filepath.Join("..", "testdata", "fixtures", "gold-preview.fig")
	session := &nativeSession{ctx: ctx, spec: Spec{InputPath: input}}
	if err := session.openDocument(); err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	doc := session.doc
	root, _ := figcodec.ParseID("1:3503")
	world, _ := doc.WorldTransform(root)
	view := figpreview.Viewport{Bounds: figcodec.Bounds{X: world[2], Y: world[5], Width: 400, Height: 44}, Width: 400, Height: 44}
	frame := func(doc *figcodec.Document, root figcodec.ID, view figpreview.Viewport) figrender.Frame {
		t.Helper()
		draws, err := figpreview.Frame(ctx, doc, root, view)
		if err != nil {
			t.Fatal(err)
		}
		return draws
	}
	const avatarPath = "1:3503/1:1909/1:1820/1:936/1:768/1:727"
	var checkedNested, checkedLabel bool
	if err := doc.WalkInstance(ctx, root, func(layer figcodec.InstanceOccurrence, children func() error) error {
		switch layer.Path {
		case "1:3503/1:1909":
			checkedNested = layer.Scale == .8908441662788391 && layer.Layer.StrokeWeight == layer.Scale &&
				layer.Layer.Width == 375.74981689453125 && layer.Layer.Stack.Gap == 8.908441543579102 &&
				layer.Layer.Transform[2] == 8.908441543579102
		case "1:3503/1:1909/1:1824":
			checkedLabel = layer.Layer.Width == 69 && layer.Layer.Height == 18 &&
				layer.Layer.Transform[2] == 14.253506660461426 && layer.Layer.Transform[5] == 10.690130233764648
		}
		return children()
	}); err != nil || !checkedNested || !checkedLabel {
		t.Fatalf("原稿实例的 TS 放置参照不符: %v，容器=%v，文字=%v", err, checkedNested, checkedLabel)
	}
	regressions := make(map[figcodec.ID]figrender.Frame)
	for _, id := range []string{"1:1909", "1:3471"} {
		source, _ := figcodec.ParseID(id)
		world, _ := doc.WorldTransform(source)
		viewport := view
		viewport.Bounds.X, viewport.Bounds.Y = world[2], world[5]
		prior := frame(doc, source, viewport)
		if !slices.ContainsFunc(prior.Draws, func(draw figrender.Draw) bool {
			return draw.Op == figrender.Path && len(draw.Encoded) > 0 && draw.ARGB>>24 == 255
		}) {
			t.Fatalf("原稿节点 %s 缺少有效绘制路径", id)
		}
		regressions[source] = prior
	}
	want := frame(doc, root, view)
	var avatar, glyphs int
	for i, draw := range want.Draws {
		if draw.Op == figrender.Path && draw.ARGB == 0xff6b7280 && draw.Width == 69 &&
			draw.Transform[0] == 12.471817970275879 && draw.Transform[4] == -12.471817970275879 && len(draw.Encoded) > 1 {
			glyphs++
		}
		if draw.Op == figrender.Image && draw.Transform[2] == 21.380260467529297 {
			avatar++
			if i == 0 || i+1 == len(want.Draws) || want.Draws[i-1].Op != figrender.BeginClip ||
				len(want.Draws[i-1].Encoded) != 46 || want.Draws[i+1].Op != figrender.EndGroup {
				t.Fatal("头像图片缺少原稿保存的裁切路径")
			}
			want.Draws[i-1].Transform[2] += 2
			want.Draws[i].Transform[2] += 2
		}
	}
	if avatar != 1 || glyphs != 9 {
		t.Fatalf("原稿应绘制单一目标头像和九个可见文字轮廓: 头像=%d，文字=%d", avatar, glyphs)
	}
	fields := componentRecordFields(t, doc, "1:3503")
	avatarFields := componentRecordFields(t, doc, "1:727")
	x := float32(2)
	if _, err := doc.SetInstanceChildGeometry(ctx, avatarPath, figcodec.GeometryChange{X: &x}); err != nil {
		t.Fatal(err)
	}
	if got := frame(doc, root, view); !reflect.DeepEqual(got, want) {
		t.Fatal("原地编辑后仅应平移目标头像及其裁切路径")
	}
	var output bytes.Buffer
	if err := doc.Write(ctx, &output); err != nil {
		t.Fatal(err)
	}
	archive, err := figcodec.OpenArchive(bytes.NewReader(output.Bytes()), int64(output.Len()))
	if err != nil {
		t.Fatal(err)
	}
	reopened, err := figcodec.OpenDocument(ctx, archive)
	if err != nil {
		t.Fatal(err)
	}
	if got := frame(reopened, root, view); !reflect.DeepEqual(got, want) {
		t.Fatal("重开后的缩放实例与编辑结果不同")
	}
	after := componentRecordFields(t, reopened, "1:3503")
	if after["derivedSymbolData"] == fields["derivedSymbolData"] {
		t.Fatal("头像编辑没有更新实例派生记录")
	}
	delete(after, "derivedSymbolData")
	delete(fields, "derivedSymbolData")
	if !reflect.DeepEqual(after, fields) || !reflect.DeepEqual(avatarFields, componentRecordFields(t, reopened, "1:727")) {
		t.Fatal("头像编辑改写了源图层或其他原始字段")
	}
	for source, before := range regressions {
		world, _ := reopened.WorldTransform(source)
		viewport := view
		viewport.Bounds.X, viewport.Bounds.Y = world[2], world[5]
		if !reflect.DeepEqual(before, frame(reopened, source, viewport)) {
			t.Fatalf("放置编辑改变了独立源节点 %s 的绘制", source)
		}
	}
}

func componentRecordFields(t *testing.T, doc *figcodec.Document, id string) map[string][32]byte {
	t.Helper()
	source, err := figcodec.ParseID(id)
	if err != nil {
		t.Fatal(err)
	}
	fields := make(map[string][32]byte)
	if err := doc.VisitFields(t.Context(), source, func(field *kiwi.Field, data []byte) error {
		fields[field.Name] = sha256.Sum256(data)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return fields
}
