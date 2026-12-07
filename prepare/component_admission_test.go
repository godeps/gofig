package prepare

import (
	"context"
	"errors"
	"io"
	"testing"

	figcodec "github.com/godeps/gofig/codec"
)

func TestPlacedPaintAndRigidTransformAdmission(t *testing.T) {
	doc, err := figcodec.NewDocument(t.Context(), "实例准入")
	if err != nil {
		t.Fatal(err)
	}
	node, _ := doc.Node(doc.Pages()[0])
	node.Kind = "FRAME"
	for _, tc := range []struct {
		name      string
		matrix    [6]float32
		blend     string
		wantBlock bool
	}{
		{"源声明位置", [6]float32{1, 0, 14, 0, 1, -4}, "NORMAL", false},
		{"变换含斜切", [6]float32{1, .5, 14, 0, 1, -4}, "NORMAL", true},
		{"无法识别的填充混合", [6]float32{1, 0, 14, 0, 1, -4}, "UNKNOWN", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, err := newSceneProjection(t.Context(), doc)
			if err != nil {
				t.Fatal(err)
			}
			layer := map[string]any{}
			edit := figcodec.InstanceEdit{Transform: &tc.matrix, FillPaints: []figcodec.Paint{{Kind: "SOLID", Visible: true, Opacity: 1, BlendMode: tc.blend}}}
			_, err = p.projectInstanceEdit(t.Context(), layer, node, node.ID, edit, figcodec.InstanceEdit{}, false, 1)
			if (p.nativeBlock != "" || err != nil) != tc.wantBlock {
				t.Fatalf("原生限制 %q, err=%v", p.nativeBlock, err)
			}
			if !tc.wantBlock && (layer["x"] != float64(14) || layer["y"] != float64(-4)) {
				t.Fatalf("位置没有投影: %+v", layer)
			}
		})
	}
}

func TestGoldPlacedSourceSizeBindingsRemainNative(t *testing.T) {
	ctx := t.Context()
	doc := openSceneFixture(t, "gold-preview.fig")
	p, err := newSceneProjection(ctx, doc)
	if err != nil {
		t.Fatal(err)
	}
	root := figcodec.ID{Session: 1, Local: 3491}
	found := false
	err = doc.WalkInstance(ctx, root, func(layer figcodec.InstanceOccurrence, children func() error) error {
		if layer.Path == "1:3491/1:1080/1:1073" {
			for _, edit := range layer.Edits {
				entries, err := edit.PropertyVariableEntries()
				if err != nil {
					return err
				}
				if entries["WIDTH"] == nil || entries["HEIGHT"] == nil {
					continue
				}
				if layer.Layer.Width != 16 || layer.Layer.Height != 16 {
					t.Fatalf("源尺寸 %v×%v", layer.Layer.Width, layer.Layer.Height)
				}
				block, err := p.checkPlacedVariableBindings(ctx, layer.Layer, root, edit, edit.PlacementUnits())
				if err != nil || block != "" {
					t.Fatalf("有效的 16×16 绑定被拒绝：%s / %v", block, err)
				}
				found = true
			}
		}
		return children()
	})
	if err != nil || !found {
		t.Fatalf("未取到真实宽高覆盖：%v", err)
	}
}

func TestDialogPlacedIconUsesArchivedPathStyle(t *testing.T) {
	ctx := t.Context()
	doc := openSceneFixture(t, "material3.fig")
	p, err := newSceneProjection(ctx, doc)
	if err != nil {
		t.Fatal(err)
	}
	root := figcodec.ID{Session: 58650, Local: 8823}
	var verified bool
	err = doc.WalkInstance(ctx, root, func(o figcodec.InstanceOccurrence, children func() error) error {
		if o.Path != "58650:8823/54616:25410" {
			return children()
		}
		for _, e := range o.Edits {
			if len(e.FillGeometry) != 1 || e.FillGeometry[0].Style != 2 {
				continue
			}
			layer, err := p.projectNode(ctx, o.Layer, true)
			if err != nil {
				return err
			}
			if p.nativeBlock != "" {
				t.Fatalf("原始图层的障碍: %s", p.nativeBlock)
			}
			if err := p.applyPlacedPathStyles(ctx, o.Layer, layer, e); err != nil || p.nativeBlock != "" {
				t.Fatalf("真实路径样式未命中：%s / %v", p.nativeBlock, err)
			}
			bad := e
			bad.FillGeometry = append([]figcodec.GeometryPath(nil), e.FillGeometry...)
			bad.FillGeometry[0].Style = ^uint32(0)
			if err := p.applyPlacedPathStyles(ctx, o.Layer, layer, bad); err != nil || p.nativeBlock == "" || e.FillGeometry[0].Style != 2 {
				t.Fatalf("未知样式或源字段不符：%q / %v", p.nativeBlock, err)
			}
			verified = true
		}
		return children()
	})
	if err != nil || !verified {
		t.Fatalf("未验证真实 510 字节图标路径：%v", err)
	}
}

func TestPlacedDrawingChecksActualRootOnceAndPreservesFailures(t *testing.T) {
	id := figcodec.ID{Session: 9, Local: 23}
	calls := 0
	var failure error
	p := sceneProjection{checkedDrawings: map[figcodec.ID]bool{id: false}, checkDrawing: func(ctx context.Context, got figcodec.ID) error {
		calls++
		if got != id {
			t.Fatalf("检查了错误实例 %s", got)
		}
		return failure
	}}
	failure = io.ErrUnexpectedEOF
	if err := p.checkPlacedDrawing(t.Context(), id, "文字"); !errors.Is(err, failure) || errors.Is(err, ErrUnsupported) {
		t.Fatalf("输入错误被替换: %v", err)
	}
	failure = errors.New("缺少字形")
	if err := p.checkPlacedDrawing(t.Context(), id, "文字"); !errors.Is(err, failure) || !errors.Is(err, ErrUnsupported) {
		t.Fatalf("绘制诊断被替换: %v", err)
	}
	failure = nil
	for _, reason := range []string{"文字", "字体"} {
		if err := p.checkPlacedDrawing(t.Context(), id, reason); err != nil {
			t.Fatal(err)
		}
	}
	if calls != 3 {
		t.Fatalf("失败必须可重试，成功放置只验证一次，实际 %d 次", calls)
	}
}

func TestGoldDrawingAdmissionUsesRealPlacedInstanceScopes(t *testing.T) {
	ctx := t.Context()
	doc := openSceneFixture(t, "gold-preview.fig")
	seen := make(map[figcodec.ID]bool)
	err := CheckCompatibilityWithDrawing(ctx, doc, func(_ context.Context, id figcodec.ID) error {
		seen[id] = true
		if id == (figcodec.ID{Session: 1, Local: 1167}) {
			t.Fatalf("以隐藏母版单独校验了本应在放置处合成的文字")
		}
		return nil
	}, figcodec.ID{Local: 1})
	if err != nil {
		t.Fatal(err)
	}
	for _, local := range []uint32{3491, 3501, 3503, 3517} {
		if !seen[figcodec.ID{Session: 1, Local: local}] {
			t.Fatalf("未验证公开页的真实实例 1:%d", local)
		}
	}
}

func TestMaterialToolbarAdmissionAlwaysChecksActualPlacement(t *testing.T) {
	ctx := t.Context()
	doc := openSceneFixture(t, "material3.fig")
	root := figcodec.ID{Session: 58468, Local: 12743}
	failure := errors.New("工具栏换件中的流内子层缺少放置几何")
	calls := 0
	err := CheckCompatibilityWithDrawing(ctx, doc, func(_ context.Context, id figcodec.ID) error {
		if id != root {
			t.Fatalf("检查了范围外的放置 %s", id)
		}
		calls++
		return failure
	}, root)
	if calls != 1 || !errors.Is(err, failure) || !errors.Is(err, ErrUnsupported) {
		t.Fatalf("真实放置绘制异常没有在原生打开前报告：%d / %v", calls, err)
	}
}
