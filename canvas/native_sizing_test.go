package canvas

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"testing"

	figcodec "github.com/godeps/gofig/codec"
	figrender "github.com/godeps/gofig/render"
)

func TestNativeSizingToolsUseScriptResize(t *testing.T) {
	ctx := t.Context()
	doc, err := figcodec.NewDocument(ctx, "尺寸")
	if err != nil {
		t.Fatal(err)
	}
	page := doc.Pages()[0]
	id, err := doc.AddLayer(ctx, figcodec.LayerSpec{Parent: page, Kind: "RECTANGLE", Bounds: figcodec.Bounds{Width: 60, Height: 30}})
	if err != nil {
		t.Fatal(err)
	}
	zero := float32(0)
	if err := doc.SetSizeLimits(ctx, id, figcodec.SizeLimits{MaxHeight: &zero}); err != nil {
		t.Fatal(err)
	}
	if err := doc.SetTargetAspectRatio(ctx, id, &figcodec.AspectRatioTarget{X: 60, Y: 30}); err != nil {
		t.Fatal(err)
	}
	s := nativeSession{ctx: ctx, doc: doc, page: page}
	reply, err := s.tool("get_node", jsontext.Value(`{"id":"1:1"}`))
	if err != nil {
		t.Fatal(err)
	}
	var info nativeNodeInfo
	if err := json.Unmarshal([]byte(reply.Text), &info); err != nil {
		t.Fatal(err)
	}
	if info.MaxHeight == nil || *info.MaxHeight != 0 || info.MaxWidth != nil ||
		info.TargetAspectRatio == nil || *info.TargetAspectRatio != (figcodec.AspectRatioTarget{X: 60, Y: 30}) {
		t.Fatalf("get_node 应区分零上限和无上限: %s", reply.Text)
	}
	if _, err := s.tool("update_node", jsontext.Value(`{"id":"1:1","width":90}`)); err != nil {
		t.Fatal(err)
	}
	layer, _ := doc.Node(id)
	if layer.Width != 90 || layer.Height != 30 || *layer.TargetAspectRatio != (figcodec.AspectRatioTarget{X: 90, Y: 30}) {
		t.Fatalf("脚本式单轴 update_node 应沿用另一轴并重新捕获比例: %+v", layer)
	}
	if _, err := s.tool("resize_node", jsontext.Value(`{"id":"1:1","height":9}`)); err == nil {
		t.Fatal("resize_node 缺少宽度时应明确拒绝")
	}
	if _, err := s.tool("resize_node", jsontext.Value(`{"id":"1:1","width":42,"height":7}`)); err != nil {
		t.Fatal(err)
	}
	layer, _ = doc.Node(id)
	if layer.Width != 42 || layer.Height != 7 || *layer.TargetAspectRatio != (figcodec.AspectRatioTarget{X: 42, Y: 7}) {
		t.Fatalf("resize_node 应采用两个显式尺寸: %+v", layer)
	}
}

func TestNativeResizeCannotReflowOutsideSelection(t *testing.T) {
	ctx := t.Context()
	doc, err := figcodec.NewDocument(ctx, "选区")
	if err != nil {
		t.Fatal(err)
	}
	page := doc.Pages()[0]
	root, err := doc.AddLayer(ctx, figcodec.LayerSpec{Parent: page, Kind: "FRAME", Bounds: figcodec.Bounds{Width: 120, Height: 60}})
	if err != nil {
		t.Fatal(err)
	}
	if err := doc.SetStackLayout(ctx, root, figcodec.StackLayout{Direction: "HORIZONTAL", PrimarySize: "FIXED", CounterSize: "FIXED"}); err != nil {
		t.Fatal(err)
	}
	child, err := doc.AddLayer(ctx, figcodec.LayerSpec{Parent: root, Kind: "RECTANGLE", Bounds: figcodec.Bounds{Width: 40, Height: 20}})
	if err != nil {
		t.Fatal(err)
	}
	s := nativeSession{ctx: ctx, doc: doc, page: page, selection: []figcodec.ID{child}, spec: Spec{SelectionIDs: []string{child.String()}}}
	if _, err := s.tool("resize_node", jsontext.Value(`{"id":"1:2","width":100,"height":20}`)); err == nil {
		t.Fatal("子图层大小改变时应拒绝重排选区外的父容器")
	}
	layer, _ := doc.Node(child)
	if layer.Width != 40 || layer.Height != 20 || s.revision != 0 {
		t.Fatalf("拒绝选区外重排后仍看到了修改: %+v", layer)
	}
}

func TestNativeFixedCrossAxisLeavesInheritedStretch(t *testing.T) {
	ctx := t.Context()
	doc, err := figcodec.NewDocument(ctx, "交叉轴")
	if err != nil {
		t.Fatal(err)
	}
	page := doc.Pages()[0]
	root, err := doc.AddLayer(ctx, figcodec.LayerSpec{Parent: page, Kind: "FRAME", Bounds: figcodec.Bounds{Width: 200, Height: 80}})
	if err != nil {
		t.Fatal(err)
	}
	child, err := doc.AddLayer(ctx, figcodec.LayerSpec{Parent: root, Kind: "RECTANGLE", Bounds: figcodec.Bounds{Width: 30, Height: 20}})
	if err != nil {
		t.Fatal(err)
	}
	if err := doc.SetStackLayout(ctx, root, figcodec.StackLayout{
		Direction: "HORIZONTAL", PrimarySize: "FIXED", CounterSize: "FIXED", Align: "STRETCH",
	}); err != nil {
		t.Fatal(err)
	}
	if err := doc.SetTargetAspectRatio(ctx, child, &figcodec.AspectRatioTarget{X: 3, Y: 2}); err != nil {
		t.Fatal(err)
	}
	err = doc.Reflow(ctx, root)
	if errors.Is(err, figrender.ErrUnavailable) {
		t.Skip("需要原生 Yoga 来计算继承的交叉轴拉伸")
	}
	if err != nil {
		t.Fatal(err)
	}
	before, _ := doc.Node(child)
	if before.Width != 120 || before.Height != 80 {
		t.Fatalf("继承的拉伸应在交叉轴驱动比例: %g × %g", before.Width, before.Height)
	}
	s := nativeSession{ctx: ctx, doc: doc, page: page}
	if _, err := s.tool("set_layout_child", jsontext.Value(`{"id":"1:2","sizing_vertical":"FIXED"}`)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.tool("resize_node", jsontext.Value(`{"id":"1:1","width":200,"height":100}`)); err != nil {
		t.Fatal(err)
	}
	placed, _ := doc.Node(child)
	if placed.Width != 120 || placed.Height != 80 || placed.LayoutAlign != "MIN" {
		t.Fatalf("显式固定交叉轴后仍跟随父容器重新拉伸: %+v", placed)
	}
}
