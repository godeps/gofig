package codec

import (
	"bytes"
	"math"
	"reflect"
	"strings"
	"testing"
)

func TestStrokeRejectsInvalidDashAndLeavesOutlineOnFailedEdit(t *testing.T) {
	ctx := t.Context()
	doc, err := OpenDocument(ctx, openFixture(t, "gold-preview"))
	if err != nil {
		t.Fatal(err)
	}
	id := ID{Session: 1, Local: 72}
	if err := doc.patchFields(ctx, doc.nodes[id], map[string]any{"dashPattern": []any{float32(2), float32(-1)}}); err != nil {
		t.Fatal(err)
	}
	node, _ := doc.Node(id)
	if _, err := doc.StrokeShape(ctx, node); err == nil || !strings.Contains(err.Error(), "有效的虚线间隔") {
		t.Fatalf("兼容检查接受了负虚线间隔: %v", err)
	}
	before := bytes.Clone(doc.records[node.recordIndex])
	width := float32(2)
	if err := doc.SetSolidStroke(ctx, id, Color{R: 1, A: 1}, &width, nil); err == nil {
		t.Fatal("改宽时丢弃了无法重建的存档轮廓")
	}
	after, _ := doc.Node(id)
	if !bytes.Equal(before, doc.records[node.recordIndex]) || after.StrokeWeight != node.StrokeWeight {
		t.Fatal("失败的描边修改改变了原稿")
	}
}

func TestNormalizeDashPattern(t *testing.T) {
	for _, tc := range []struct {
		input, want []float32
	}{
		{nil, nil},
		{[]float32{0, 0}, nil},
		{[]float32{1, 0}, []float32{1, 0}},
		{[]float32{3}, []float32{3, 3}},
		{[]float32{4, 0, 2}, []float32{4, 0, 2, 4, 0, 2}},
	} {
		got, err := normalizeDashPattern(tc.input)
		if err != nil || !reflect.DeepEqual(got, tc.want) {
			t.Fatalf("虚线间隔 %v = %v / %v，期望 %v", tc.input, got, err, tc.want)
		}
	}
	for _, interval := range []float32{-1, float32(math.NaN()), float32(math.Inf(1)), math.MaxFloat32} {
		if _, err := normalizeDashPattern([]float32{interval}); err == nil {
			t.Fatalf("接受了无效间隔 %v", interval)
		}
	}
}

func TestStrokeResizePreflightsProposedGeometry(t *testing.T) {
	ctx := t.Context()
	doc, err := NewDocument(ctx, "虚线")
	if err != nil {
		t.Fatal(err)
	}
	id, err := doc.AddLayer(ctx, LayerSpec{Parent: doc.Pages()[0], Kind: "RECTANGLE", Bounds: Bounds{Width: 10, Height: 10}})
	if err != nil {
		t.Fatal(err)
	}
	pattern := []float32{1, 1}
	ink := Color{A: 1}
	if err := doc.SetStroke(ctx, id, StrokeChange{Color: &ink, DashPattern: &pattern}); err != nil {
		t.Fatal(err)
	}
	node, _ := doc.Node(id)
	before := bytes.Clone(doc.records[node.recordIndex])
	width := float32(200_000)
	if err := doc.SetGeometry(ctx, id, GeometryChange{Width: &width}); err == nil || !strings.Contains(err.Error(), "绘制预算") {
		t.Fatalf("过密虚线仍可写回: %v", err)
	}
	after, _ := doc.Node(id)
	if after.Width != node.Width || !bytes.Equal(before, doc.records[node.recordIndex]) {
		t.Fatal("失败的缩放修改了原图层")
	}
}

func TestBooleanOwnStrokeEditDoesNotInvalidateResultGeometry(t *testing.T) {
	ctx := t.Context()
	doc, err := NewDocument(ctx, "布尔描边")
	if err != nil {
		t.Fatal(err)
	}
	id, err := doc.AddLayer(ctx, LayerSpec{
		Parent: doc.Pages()[0], Kind: "BOOLEAN_OPERATION", BooleanOperation: "UNION",
		Bounds: Bounds{Width: 20, Height: 10},
	})
	if err != nil {
		t.Fatal(err)
	}
	doc, err = doc.ResolvedBooleanEdits(ctx)
	if err != nil {
		t.Fatal(err)
	}
	weight, cap, dash := float32(4), "ROUND", []float32{3}
	ink := Color{B: 1, A: 1}
	if err := doc.SetStroke(ctx, id, StrokeChange{Color: &ink, Weight: &weight, Cap: &cap, DashPattern: &dash}); err != nil {
		t.Fatal(err)
	}
	if len(doc.dirtyBooleans) != 0 {
		t.Fatalf("布尔层自身描边修改使结果路径失效: %v", doc.dirtyBooleans)
	}
	node, _ := doc.Node(id)
	shape, err := doc.StrokeShape(ctx, node)
	if err != nil || shape.Cap != "ROUND" || !reflect.DeepEqual(shape.Dashes, []float32{3, 3}) || len(shape.Outlines) != 0 {
		t.Fatalf("布尔实时描边样式不符: %+v / %v", shape, err)
	}
	var saved bytes.Buffer
	if err := doc.Write(ctx, &saved); err != nil || saved.Len() == 0 {
		t.Fatalf("只改布尔描边后无法直接写回: len=%d err=%v", saved.Len(), err)
	}
}

func TestMaterialStrokeBindingUsesModeAfterReopen(t *testing.T) {
	ctx := t.Context()
	doc, err := OpenDocument(ctx, openFixture(t, "material3"))
	if err != nil {
		t.Fatal(err)
	}
	id := ID{Session: 50716, Local: 11372}
	node, _ := doc.Node(id)
	oldPaints, err := NewStyleResolver(doc).Paints(ctx, id, true)
	if err != nil || len(oldPaints) != 1 || !oldPaints[0].Bound {
		t.Fatalf("缺少原始绑定描边: %+v / %v", oldPaints, err)
	}
	resources, err := doc.VariableResources(ctx)
	if err != nil {
		t.Fatal(err)
	}
	index, err := IndexVariables(resources)
	if err != nil {
		t.Fatal(err)
	}
	variable, found := index.Resolve(*oldPaints[0].ColorBinding)
	collection, hasCollection := index.Collection(variable)
	if !found || !hasCollection {
		t.Fatal("缺少原生颜色变量及模式集合")
	}
	dark := ID{Session: 54778, Local: 4}
	if err := doc.patchFields(ctx, doc.nodes[node.Parent], map[string]any{"variableModeBySetMap": map[string]any{
		"entries": []any{map[string]any{"variableSetID": map[string]any{"guid": encodeID(collection.ID)}, "variableModeID": encodeID(dark)}},
	}}); err != nil {
		t.Fatal(err)
	}
	var data bytes.Buffer
	if err := doc.Write(ctx, &data); err != nil {
		t.Fatal(err)
	}
	archive, err := OpenArchive(bytes.NewReader(data.Bytes()), int64(data.Len()))
	if err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenDocument(ctx, archive)
	if err != nil {
		t.Fatal(err)
	}
	paints, err := NewStyleResolver(reopened).Paints(ctx, id, true)
	if err != nil || !reflect.DeepEqual(oldPaints, paints) {
		t.Fatalf("写回变更了原始绑定描边: %+v / %v", paints, err)
	}
	modes, err := reopened.EffectiveVariableModes(ctx, id, index)
	if err != nil || modes[collection.ID] != dark {
		t.Fatalf("重开未保留继承的模式: %v / %v", modes, err)
	}
	paint, variableID, err := index.ResolvePaintColor(paints[0], modes)
	if err != nil || variableID != variable.ID || paint.Bound || RGBKey(paint.Color) != ([3]byte{73, 69, 79}) {
		t.Fatalf("未解析到暗色模式的描边: %+v / %v / %v", paint, variableID, err)
	}
}
