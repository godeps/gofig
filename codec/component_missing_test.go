package codec

import (
	"bytes"
	"errors"
	"testing"
)

func TestDanglingInstanceRoot(t *testing.T) {
	ctx := t.Context()
	doc, err := NewDocument(ctx, "放置")
	if err != nil {
		t.Fatal(err)
	}
	target := ID{Session: 4, Local: 3}
	path := occurrenceTestPath(target)
	id := occurrenceTestLayer(t, doc, doc.Pages()[0], "INSTANCE", 100, 70, 0, 0, map[string]any{
		"symbolData": map[string]any{
			"symbolID": encodeID(target),
			"symbolOverrides": []any{map[string]any{
				"guidPath": path, "name": "根名称", "opacity": float32(.625),
				"size":       map[string]any{"x": float32(80), "y": float32(60)},
				"transform":  encodeMatrix([6]float32{1, 0, 50, 0, 1, 25}),
				"fillPaints": []any{literalSolidPaint(Color{B: 1, A: 1})},
			}},
		},
		"derivedSymbolData": []any{map[string]any{
			"guidPath": path, "transform": encodeMatrix([6]float32{1, 0, 88, 0, 1, 88}),
		}},
	})
	child := occurrenceTestLayer(t, doc, id, "RECTANGLE", 31, 22, 58, 36, nil)
	doc = reopenOccurrenceTest(t, doc)
	childRecord := doc.records[doc.nodes[child].recordIndex]
	if err := doc.Resize(ctx, id, GeometryChange{Width: new(float32(117))}, false, nil); err != nil {
		t.Fatal(err)
	}
	doc = reopenOccurrenceTest(t, doc)
	layer, err := doc.InstanceRoot(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	n := layer.Layer
	if n.Kind != "INSTANCE" || n.Name != "根名称" || len(n.Children) != 0 || n.Width != 117 || n.Height != 70 ||
		n.Transform != ([6]float32{1, 0, 50, 0, 1, 25}) || n.Opacity != .625 || layer.Definition != (ID{}) {
		t.Fatalf("缺主组件的有效根不符: %+v", n)
	}
	paints, err := NewStyleResolver(doc).OccurrencePaints(ctx, layer, false)
	if err != nil || len(paints) != 1 || paints[0].Color != (Color{B: 1, A: 1}) {
		t.Fatalf("根覆盖填充不符: %v / %v", paints, err)
	}
	raw := doc.nodes[child]
	if raw == nil || raw.Parent != id || !bytes.Equal(doc.records[raw.recordIndex], childRecord) {
		t.Fatal("更新放置尺寸时改变了原始子记录")
	}
	err = doc.CheckInstanceDependency(ctx, id)
	dependency, ok := errors.AsType[*MissingComponentError](err)
	if !ok || dependency.Target != target || len(dependency.Source.Overrides) != 1 || len(dependency.Source.Derived) != 1 {
		t.Fatalf("显式依赖检查应保留原始缺失证据: %v", err)
	}
}

func TestDanglingInstanceIgnoresUnreachableEditsAndCaches(t *testing.T) {
	target := ID{Session: 4, Local: 3}
	other := ID{Session: 4, Local: 9}
	for _, tc := range []struct {
		name     string
		override map[string]any
		derived  map[string]any
	}{
		{name: "未知嵌套路径", override: map[string]any{"guidPath": occurrenceTestPath(other, target), "name": "后代"}},
		{name: "后代缓存", derived: map[string]any{
			"guidPath": occurrenceTestPath(other), "size": map[string]any{"x": float32(20), "y": float32(20)},
		}},
		{name: "根替换", override: map[string]any{
			"guidPath": occurrenceTestPath(target), "overriddenSymbolID": encodeID(other),
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc, err := NewDocument(t.Context(), "放置")
			if err != nil {
				t.Fatal(err)
			}
			symbol := map[string]any{"symbolID": encodeID(target)}
			patch := map[string]any{"symbolData": symbol}
			if tc.override != nil {
				symbol["symbolOverrides"] = []any{tc.override}
			}
			if tc.derived != nil {
				patch["derivedSymbolData"] = []any{tc.derived}
			}
			id := occurrenceTestLayer(t, doc, doc.Pages()[0], "INSTANCE", 100, 70, 0, 0, patch)
			doc = reopenOccurrenceTest(t, doc)
			root, err := doc.InstanceRoot(t.Context(), id)
			effective := target
			if tc.name == "根替换" {
				effective = other
			}
			if err != nil || root.Definition != (ID{}) || root.Layer.MainSymbol != effective || len(root.Layer.Children) != 0 {
				t.Fatalf("缺失的有效定义只保留放置: %+v / %v", root, err)
			}
			source, err := doc.InstanceSource(t.Context(), id)
			if err != nil || source.MainSymbol != target || len(source.Overrides)+len(source.Derived) != 1 {
				t.Fatalf("未保留缺失放置的原始声明: %+v / %v", source, err)
			}
		})
	}
}

func TestDanglingInstanceIgnoresAbsentChildPresentation(t *testing.T) {
	ctx := t.Context()
	doc, err := NewDocument(ctx, "无主组件")
	if err != nil {
		t.Fatal(err)
	}
	master, absent := ID{Session: 4, Local: 3}, ID{Session: 4, Local: 77}
	id := occurrenceTestLayer(t, doc, doc.Pages()[0], "INSTANCE", 100, 70, 0, 0, map[string]any{
		"name": "保留的放置名",
		"symbolData": map[string]any{
			"symbolID": encodeID(master),
			"symbolOverrides": []any{map[string]any{
				"guidPath": occurrenceTestPath(absent), "name": "不显示的子层", "opacity": float32(.625),
			}},
		},
	})
	doc = reopenOccurrenceTest(t, doc)
	result, err := doc.InstanceRoot(ctx, id)
	if err != nil || result.Layer.Name != "保留的放置名" || result.Layer.Opacity != 1 || len(result.Layer.Children) != 0 {
		t.Fatalf("无目标的覆盖不应改变放置本身: %+v / %v", result, err)
	}
	source, err := doc.InstanceSource(ctx, id)
	if err != nil || len(source.Overrides) != 1 || len(source.Overrides[0].Path) != 1 || source.Overrides[0].Path[0] != absent {
		t.Fatalf("原始子覆盖应可追溯: %+v / %v", source, err)
	}
}
