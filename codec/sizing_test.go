package codec

import (
	"bytes"
	"errors"
	"math"
	"testing"

	figrender "github.com/godeps/gofig/render"
)

func TestSourceSizingFIGRoundTrip(t *testing.T) {
	ctx := t.Context()
	doc, err := NewDocument(ctx, "尺寸")
	if err != nil {
		t.Fatal(err)
	}
	id, err := doc.AddLayer(ctx, LayerSpec{Parent: doc.Pages()[0], Kind: "RECTANGLE", Bounds: Bounds{Width: 90, Height: 40}})
	if err != nil {
		t.Fatal(err)
	}
	minWidth, maxHeight := float32(25), float32(0)
	if err := doc.SetSizeLimits(ctx, id, SizeLimits{MinWidth: &minWidth, MaxHeight: &maxHeight}); err != nil {
		t.Fatal(err)
	}
	if err := doc.SetTargetAspectRatio(ctx, id, &AspectRatioTarget{X: 90, Y: 40}); err != nil {
		t.Fatal(err)
	}
	doc = reopenSizingDocument(t, doc)
	width := float32(135)
	if err := doc.Resize(ctx, id, GeometryChange{Width: &width}, true, nil); err != nil {
		t.Fatal(err)
	}
	node, _ := doc.Node(id)
	if node.Width != 135 || node.Height != 60 || *node.TargetAspectRatio != (AspectRatioTarget{X: 90, Y: 40}) {
		t.Fatalf("单轴编辑应跟随已有宽高比: %+v", node)
	}
	height := float32(35)
	if err := doc.Resize(ctx, id, GeometryChange{Width: &width, Height: &height}, false, nil); err != nil {
		t.Fatal(err)
	}
	doc = reopenSizingDocument(t, doc)
	node, _ = doc.Node(id)
	limits := node.SizeLimits
	if node.Width != 135 || node.Height != 35 || *node.TargetAspectRatio != (AspectRatioTarget{X: 135, Y: 35}) ||
		limits.MinWidth == nil || *limits.MinWidth != 25 || limits.MinHeight != nil || limits.MaxWidth != nil ||
		limits.MaxHeight == nil || *limits.MaxHeight != 0 {
		t.Fatalf("显式 resize、独立轴限制或锁未在重开后保留: %+v, %+v", node, limits)
	}
	*limits.MinWidth = 12345
	limits = doc.nodes[id].SizeLimits
	if *limits.MinWidth != 25 {
		t.Fatal("查阅返回的副本不应修改源限制")
	}
	if err := doc.SetSizeLimits(ctx, id, SizeLimits{}); err != nil {
		t.Fatal(err)
	}
	if err := doc.SetTargetAspectRatio(ctx, id, nil); err != nil {
		t.Fatal(err)
	}
	doc = reopenSizingDocument(t, doc)
	node, _ = doc.Node(id)
	if node.SizeLimits != (SizeLimits{}) || node.TargetAspectRatio != nil {
		t.Fatal("删除尺寸限制及锁后重开仍有旧值")
	}
}

func TestSourceSizingEmptyVariantsAndZero(t *testing.T) {
	ctx := t.Context()
	doc, err := NewDocument(ctx, "零尺寸")
	if err != nil {
		t.Fatal(err)
	}
	id, err := doc.AddLayer(ctx, LayerSpec{Parent: doc.Pages()[0], Kind: "RECTANGLE", Bounds: Bounds{Width: 12, Height: 8}})
	if err != nil {
		t.Fatal(err)
	}
	values := map[string]any{
		"minSize":           map[string]any{},
		"maxSize":           encodeOptionalSize(-1, float32(math.Inf(1))),
		"targetAspectRatio": encodeOptionalSize(12, 0),
	}
	if err := doc.patchFields(ctx, doc.nodes[id], values); err != nil {
		t.Fatal(err)
	}
	doc = reopenSizingDocument(t, doc)
	node, _ := doc.Node(id)
	if node.SizingError() != nil || node.SizeLimits != (SizeLimits{}) || node.TargetAspectRatio.Y != 0 || node.EnforcedAspectRatio() != 0 {
		t.Fatalf("可选记录、无上限及零轴锁的解释错误: %+v", node)
	}
	zero := float32(0)
	if err := doc.Resize(ctx, id, GeometryChange{Width: &zero}, true, nil); err != nil {
		t.Fatal(err)
	}
	doc = reopenSizingDocument(t, doc)
	node, _ = doc.Node(id)
	if node.Width != 0 || node.Height != 8 || *node.TargetAspectRatio != (AspectRatioTarget{X: 12, Y: 0}) {
		t.Fatalf("单轴零尺寸或不生效的锁未在重开后保留: %+v", node)
	}
	if err := doc.Resize(ctx, id, GeometryChange{Width: &zero, Height: &zero}, false, nil); err != nil {
		t.Fatal(err)
	}
	node, _ = doc.Node(id)
	if node.Width != 0.0001 || node.Height != 0.0001 || *node.TargetAspectRatio != (AspectRatioTarget{X: 0.0001, Y: 0.0001}) {
		t.Fatalf("脚本 resize 的零尺寸下限错误: %+v", node)
	}
	if err := doc.patchFields(ctx, doc.nodes[id], map[string]any{"maxSize": encodeOptionalSize(float32(math.NaN()), 19)}); err != nil {
		t.Fatal(err)
	}
	doc = reopenSizingDocument(t, doc)
	node, _ = doc.Node(id)
	if node.SizingError() == nil || node.SizeLimits.MaxHeight == nil || *node.SizeLimits.MaxHeight != 19 {
		t.Fatalf("非法轴应继续受限，另一轴仍应独立解码: %+v", node)
	}
	if err := doc.Resize(ctx, id, GeometryChange{Width: &zero}, true, nil); err == nil {
		t.Fatal("不应静默编辑含非法尺寸记录的图层")
	}
}

func TestResizeParentLocksOneFlexibleAxisWithoutAffectingInstanceImport(t *testing.T) {
	node := Node{
		Kind: "RECTANGLE", Width: 100, Height: 50, Transform: [6]float32{1, 0, 50, 0, 1, 50},
		HorizontalConstraint: "SCALE", VerticalConstraint: "MAX", TargetAspectRatio: &AspectRatioTarget{X: 100, Y: 50},
	}
	from, to := [2]float32{200, 200}, [2]float32{300, 200}
	placed := resizeSourceChild(node, from, to, false)
	if placed.Width != 150 || placed.Height != 75 || placed.Transform[2] != 75 || placed.Transform[5] != 25 {
		t.Fatalf("自由布局应继承单个伸缩轴并固定另一轴的末端: %+v", placed)
	}
	imported := ResizeInstanceChild(node, from, to)
	if imported.Width != 150 || imported.Height != 50 || imported.Transform[5] != 50 {
		t.Fatalf("导入实例不应重新解释已保存的比例元数据: %+v", imported)
	}
	node.VerticalConstraint = "STRETCH"
	placed = resizeSourceChild(node, from, to, false)
	if placed.Width != 150 || placed.Height != 50 {
		t.Fatalf("两个伸缩轴都应由父容器驱动: %+v", placed)
	}
}

func TestResizeLockedAbsoluteChildAfterHugGrows(t *testing.T) {
	for _, test := range []struct {
		horizontal, vertical string
		want                 [4]float32
	}{
		{"STRETCH", "MIN", [4]float32{50, 50, 200, 100}},
		{"STRETCH", "CENTER", [4]float32{50, 25, 200, 100}},
		{"SCALE", "MAX", [4]float32{75, 25, 150, 75}},
		{"STRETCH", "STRETCH", [4]float32{50, 50, 200, 50}},
	} {
		t.Run(test.horizontal+"/"+test.vertical, func(t *testing.T) {
			child := Node{
				Kind: "RECTANGLE", Width: 100, Height: 50, Transform: [6]float32{1, 0, 50, 0, 1, 50},
				HorizontalConstraint: test.horizontal, VerticalConstraint: test.vertical,
				TargetAspectRatio: &AspectRatioTarget{X: 100, Y: 50},
			}
			placed := resizeSourceChild(child, [2]float32{200, 200}, [2]float32{300, 200}, true)
			got := [4]float32{placed.Transform[2], placed.Transform[5], placed.Width, placed.Height}
			if got != test.want {
				t.Fatalf("布局变化后绝对定位层的位置和尺寸为 %v，期望 %v", got, test.want)
			}
		})
	}
}

func TestResizeWithYogaBoundsPlacesAbsoluteChildrenOnce(t *testing.T) {
	ctx := t.Context()
	doc, err := NewDocument(ctx, "绝对定位")
	if err != nil {
		t.Fatal(err)
	}
	frame, err := doc.AddLayer(ctx, LayerSpec{Parent: doc.Pages()[0], Kind: "FRAME", Bounds: Bounds{Width: 200, Height: 100}})
	if err != nil {
		t.Fatal(err)
	}
	child, err := doc.AddLayer(ctx, LayerSpec{Parent: frame, Kind: "RECTANGLE", Bounds: Bounds{Width: 20, Height: 10}})
	if err != nil {
		t.Fatal(err)
	}
	if err := doc.SetStackLayout(ctx, frame, StackLayout{Direction: "HORIZONTAL", PrimarySize: "FIXED", CounterSize: "FIXED"}); err != nil {
		t.Fatal(err)
	}
	if err := doc.patchFields(ctx, doc.nodes[child], map[string]any{"horizontalConstraint": "STRETCH", "stackPositioning": "ABSOLUTE"}); err != nil {
		t.Fatal(err)
	}
	minimum, requested := float32(280), float32(100)
	if err := doc.SetSizeLimits(ctx, frame, SizeLimits{MinWidth: &minimum}); err != nil {
		t.Fatal(err)
	}
	doc = reopenSizingDocument(t, doc)
	err = doc.Resize(ctx, frame, GeometryChange{Width: &requested}, true, nil)
	if errors.Is(err, figrender.ErrUnavailable) {
		t.Skip("需要原生 Yoga 来计算容器的最终尺寸")
	}
	if err != nil {
		t.Fatal(err)
	}
	doc = reopenSizingDocument(t, doc)
	root, _ := doc.Node(frame)
	placed, _ := doc.Node(child)
	if root.Width != 280 || placed.Width != 100 {
		t.Fatalf("绝对定位层应直接从 200 宽的父级调整到 280，父级与子层宽为 %g、%g", root.Width, placed.Width)
	}
}

func reopenSizingDocument(t *testing.T, doc *Document) *Document {
	t.Helper()
	var saved bytes.Buffer
	if err := doc.Write(t.Context(), &saved); err != nil {
		t.Fatal(err)
	}
	archive, err := OpenArchive(bytes.NewReader(saved.Bytes()), int64(saved.Len()))
	if err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenDocument(t.Context(), archive)
	if err != nil {
		t.Fatal(err)
	}
	return reopened
}
