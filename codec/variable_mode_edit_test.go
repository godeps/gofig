package codec

import (
	"bytes"
	"testing"

	"github.com/godeps/gofig/codec/kiwi"
)

func TestModeEditPreservesOtherCollectionsAndNodeFields(t *testing.T) {
	ctx := t.Context()
	doc, err := NewDocument(ctx, "模式写回")
	if err != nil {
		t.Fatal(err)
	}
	id := doc.Pages()[0]
	set, other, extension := ID{Local: 90}, ID{Local: 91}, ID{Local: 92}
	light, dark := ID{Local: 93}, ID{Local: 94}
	index, err := IndexVariables([]VariableResource{{ID: set, Kind: "VARIABLE_SET", Modes: []VariableMode{{ID: light}, {ID: dark}}}})
	if err != nil {
		t.Fatal(err)
	}
	modeMap := doc.node.Field("variableModeBySetMap").RecordDefinition()
	entries := modeMap.Field("entries")
	element := entries.RecordArrayElement()
	original, err := element.Build(ctx, map[string]any{
		"variableSetID":          map[string]any{"guid": encodeID(other)},
		"variableSetExtensionID": map[string]any{"guid": encodeID(extension)},
		"variableModeID":         encodeID(light),
	})
	if err != nil {
		t.Fatal(err)
	}
	list, err := entries.EncodeRecords([][]byte{original})
	if err != nil {
		t.Fatal(err)
	}
	mapBytes, err := modeMap.Rewrite(ctx, []byte{0}, map[string][]byte{"entries": list})
	if err != nil {
		t.Fatal(err)
	}
	source := doc.nodes[id]
	before, err := doc.node.Rewrite(ctx, doc.records[source.recordIndex], map[string][]byte{"variableModeBySetMap": mapBytes})
	if err != nil {
		t.Fatal(err)
	}
	doc.records[source.recordIndex] = before
	for _, mode := range []ID{light, dark, dark} {
		if err := doc.SetVariableMode(ctx, id, set, mode, index); err != nil {
			t.Fatal(err)
		}
		raw := doc.records[doc.nodes[id].recordIndex]
		unchanged, err := doc.node.Rewrite(ctx, raw, map[string][]byte{"variableModeBySetMap": mapBytes})
		if err != nil || !bytes.Equal(unchanged, before) {
			t.Fatalf("修改模式改变了图层其他原始字段: %v", err)
		}
		mapRaw, err := lookupField(ctx, doc.node, raw, "variableModeBySetMap")
		if err != nil {
			t.Fatal(err)
		}
		rawEntries, err := lookupField(ctx, modeMap, mapRaw, "entries")
		if err != nil {
			t.Fatal(err)
		}
		var count int
		if err := entries.VisitRecords(ctx, rawEntries, func(def *kiwi.Definition, data []byte) error {
			count++
			if count == 1 {
				if !bytes.Equal(data, original) {
					t.Fatal("未编辑的扩展集合或其顺序已改变")
				}
				return nil
			}
			selected, found, err := readNodeMode(ctx, def, data)
			if err != nil || !found || selected.Set.GUID == nil || *selected.Set.GUID != set || selected.Mode != mode {
				t.Fatalf("目标模式写回错误: %+v / %v", selected, err)
			}
			return nil
		}); err != nil || count != 2 {
			t.Fatalf("模式条目数发生变化: %d / %v", count, err)
		}
		doc = reopenOccurrenceTest(t, doc)
	}
}

func TestInactivePolygonCornerVariableKeepsUnifiedGeometry(t *testing.T) {
	node := Node{Kind: "STAR", Radius: 2, PointCount: 5, Width: 32, Height: 32, StarInnerRadius: .38}
	if !applyPropertyValue(&node, "RECTANGLE_TOP_RIGHT_CORNER_RADIUS", float32(9)) ||
		node.CornerRadii[1] != 9 || !node.CornerRadiiSet[1] || node.IndependentCorners || node.Radius != 2 {
		t.Fatal("四角元数据影响了统一的星形圆角")
	}
	node.IndependentCorners = true
	if applyPropertyValue(&node, "RECTANGLE_TOP_RIGHT_CORNER_RADIUS", float32(9)) {
		t.Fatal("无几何实现的独立星形圆角被误当作可绘制")
	}
}
