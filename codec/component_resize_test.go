package codec

import (
	"bytes"
	"testing"
)

func TestGoldPreviewResizesSourceComponentAndPreservesVectorOutline(t *testing.T) {
	ctx := t.Context()
	doc, err := OpenDocument(ctx, openFixture(t, "gold-preview"))
	if err != nil {
		t.Fatal(err)
	}
	id := ID{Session: 1, Local: 37}
	vector, found := doc.Node(id)
	component, parentFound := doc.Node(vector.Parent)
	if !found || !parentFound || component.Kind != "SYMBOL" || vector.Kind != "VECTOR" ||
		vector.HorizontalConstraint != "SCALE" || vector.VerticalConstraint != "SCALE" {
		t.Fatal("Gold Preview 的双轴缩放矢量样例不完整")
	}
	paths, err := doc.Geometry(ctx, id, false)
	if err != nil || len(paths) == 0 {
		t.Fatalf("原稿矢量轮廓不可用: %v", err)
	}
	width, height := component.Width*2, component.Height*.5
	if err := doc.SetGeometry(ctx, component.ID, GeometryChange{Width: &width, Height: &height}); err != nil {
		t.Fatal(err)
	}
	var saved bytes.Buffer
	if err := doc.Write(ctx, &saved); err != nil {
		t.Fatal(err)
	}
	archive, err := OpenArchive(bytes.NewReader(saved.Bytes()), int64(saved.Len()))
	if err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenDocument(ctx, archive)
	if err != nil {
		t.Fatal(err)
	}
	node, exists := reopened.Node(id)
	if !exists || node.Parent != component.ID || node.Width != vector.Width*2 || node.Height != vector.Height*.5 ||
		node.Transform[2] != vector.Transform[2]*2 || node.Transform[5] != vector.Transform[5]*.5 {
		t.Fatalf("重开后矢量尺寸、位置或身份未按原稿约束保存: %+v", node)
	}
	scaled, err := reopened.Geometry(ctx, id, false)
	if err != nil || len(scaled) != len(paths) {
		t.Fatalf("重开后的矢量轮廓丢失: %v", err)
	}
	for i, path := range paths {
		want, err := ScalePath(ctx, path.Commands, 2, .5)
		if err != nil || !bytes.Equal(scaled[i].Commands, want) || scaled[i].WindingRule != path.WindingRule {
			t.Fatalf("重开后的矢量路径 %d 未保留缩放及绕组规则: %v", i, err)
		}
	}
}

func TestResizeInstanceChildAppliesSavedConstraints(t *testing.T) {
	node := Node{
		Width: 12, Height: 8, Transform: [6]float32{1, 0, 6, 0, 1, 3},
		HorizontalConstraint: "SCALE", VerticalConstraint: "MAX",
	}
	placed := ResizeInstanceChild(node, [2]float32{24, 24}, [2]float32{16, 16})
	if placed.Width != 8 || placed.Height != 8 || placed.Transform[2] != 4 || placed.Transform[5] != -5 {
		t.Fatalf("按比例和末端约束未按放置尺寸计算: %+v", placed)
	}
	node.HorizontalConstraint, node.VerticalConstraint = "STRETCH", "CENTER"
	placed = ResizeInstanceChild(node, [2]float32{24, 24}, [2]float32{6, 16})
	if placed.Width != 0 || placed.Height != 8 || placed.Transform[2] != 6 || placed.Transform[5] != -1 {
		t.Fatalf("拉伸和居中约束未按放置尺寸计算: %+v", placed)
	}
}
