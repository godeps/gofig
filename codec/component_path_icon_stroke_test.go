package codec

import (
	"bytes"
	"errors"
	"maps"
	"testing"
)

func TestHistoricalIconStrokeRequiresIndependentActiveEvidence(t *testing.T) {
	ctx := t.Context()
	doc, err := NewDocument(ctx, "实例图标")
	if err != nil {
		t.Fatal(err)
	}
	outline := func(w float32) []byte {
		move := pathPoints(nil, 1, VectorPoint{})
		line := pathPoints(move, 2, VectorPoint{X: float64(w)})
		return append(pathPoints(line, 2, VectorPoint{X: float64(w), Y: float64(w)}), 0)
	}
	doc.blobs = [][]byte{outline(5), outline(8), outline(4)}
	contour := func(index uint32) []any {
		return []any{map[string]any{"commandsBlob": index, "styleID": uint32(0), "windingRule": "NONZERO"}}
	}
	size := func(n float32) map[string]any { return map[string]any{"x": n, "y": n} }
	position := func(n float32) map[string]any { return encodeMatrix([6]float32{1, 0, n, 0, 1, n}) }
	page := doc.Pages()[0]
	library := occurrenceTestLayer(t, doc, page, "FRAME", 64, 24, 0, 0, nil)
	previous := occurrenceTestLayer(t, doc, library, "SYMBOL", 24, 24, 0, 0, nil)
	active := occurrenceTestLayer(t, doc, library, "SYMBOL", 24, 24, 24, 0, nil)
	vector := func(parent ID, blob uint32) ID {
		return occurrenceTestLayer(t, doc, parent, "VECTOR", 18, 18, 3, 3, map[string]any{
			"strokeWeight": float32(2), "strokeAlign": "CENTER", "strokeGeometry": contour(blob),
		})
	}
	old, current := vector(previous, 0), vector(active, 1)
	prop := ID{7, 1}
	master := occurrenceTestLayer(t, doc, page, "SYMBOL", 24, 24, 0, 0, map[string]any{
		"componentPropDefs": []any{map[string]any{
			"id": encodeID(prop), "type": "INSTANCE_SWAP", "initialValue": map[string]any{"guidValue": encodeID(active)},
		}},
	})
	literal := solidPaint(Color{R: 0.5, A: 1})
	literal["colorVar"] = map[string]any{
		"dataType": "ALIAS", "resolvedDataType": "COLOR",
		"value": map[string]any{"alias": map[string]any{"guid": encodeID(ID{7, 2})}},
	}
	paints := []any{literal}
	placement := occurrenceTestLayer(t, doc, master, "INSTANCE", 12, 12, 6, 6, map[string]any{
		"parameterConsumptionMap": map[string]any{"entries": []any{map[string]any{
			"variableField": "OVERRIDDEN_SYMBOL_ID",
			"variableData": map[string]any{"dataType": "PROP_REF",
				"value": map[string]any{"propRefValue": map[string]any{"defId": encodeID(prop)}},
			},
		}}},
		"symbolData": map[string]any{
			"symbolID": encodeID(active), "uniformScaleFactor": float32(0.5),
			"symbolOverrides": []any{map[string]any{"guidPath": occurrenceTestPath(current), "strokePaints": paints}},
		},
		"derivedSymbolDataLayoutVersion": int32(1),
		"derivedSymbolData": []any{map[string]any{
			"guidPath": occurrenceTestPath(current), "size": size(9), "transform": position(1.5),
			"strokeWeight": float32(1), "strokeGeometry": contour(2),
		}},
	})
	weight := map[string]any{"guidPath": occurrenceTestPath(placement, old), "strokeWeight": float32(3)}
	paint := map[string]any{"guidPath": occurrenceTestPath(placement, old), "overrideLevel": int32(1), "strokePaints": paints}
	copyOf := func(rows []any) ID {
		return occurrenceTestLayer(t, doc, page, "INSTANCE", 24, 24, 0, 0, map[string]any{
			"symbolData":                     map[string]any{"symbolID": encodeID(master), "symbolOverrides": rows},
			"derivedSymbolDataLayoutVersion": int32(1),
			"derivedSymbolData": []any{
				map[string]any{"guidPath": occurrenceTestPath(placement), "size": size(12), "transform": position(6)},
				map[string]any{"guidPath": occurrenceTestPath(placement, current), "strokeGeometry": contour(2)},
			},
		})
	}
	owner := copyOf([]any{weight, paint})
	duplicate := copyOf([]any{weight, weight, paint})
	doc = reopenOccurrenceTest(t, doc)
	oldKey, activeKey := InstancePathKey([]ID{placement, old}), InstancePathKey([]ID{placement, current})
	input, err := doc.InstanceGeometry(ctx, owner)
	if err != nil {
		t.Fatal(err)
	}
	got, err := doc.ResolveInstanceEdits(ctx, input)
	if err != nil || len(got.HistoricalPaths) != 1 || got.HistoricalPaths[0].Reason != "inactive-icon-stroke" ||
		got.HistoricalPaths[0].SourceComponent != previous || got.HistoricalPaths[0].SourceTarget != old ||
		len(got.Overrides) != 0 || len(got.Derived[activeKey].StrokeGeometry) != 1 {
		t.Fatalf("旧声明与活动轮廓应独立解析: %+v, %v", got.HistoricalPaths, err)
	}
	seen := false
	err = doc.WalkInstance(ctx, owner, func(o InstanceOccurrence, children func() error) error {
		if o.Layer.ID == current {
			seen = true
			if o.Layer.StrokeWeight != 1 || len(o.StrokeOutline.Paths) != 1 ||
				!bytes.Equal(o.StrokeOutline.Paths[0].Commands, doc.blobs[2]) {
				t.Fatalf("活动矢量使用了旧宽度或轮廓: %+v", o)
			}
		}
		return children()
	})
	if err != nil || !seen {
		t.Fatalf("活动矢量未展开: %v", err)
	}
	reject := func(t *testing.T, input InstanceGeometry) {
		t.Helper()
		_, err := doc.ResolveInstanceEdits(ctx, input)
		if missing, ok := errors.AsType[missingInstanceSegment](err); !ok || missing.id != old {
			t.Fatalf("应保留旧地址的失配诊断: %v", err)
		}
	}
	for _, tc := range []struct {
		name   string
		mutate func(*InstanceGeometry)
	}{
		{"没有活动快照", func(g *InstanceGeometry) { delete(g.Derived, activeKey) }},
		{"活动轮廓与源放置不一致", func(g *InstanceGeometry) {
			edit := g.Derived[activeKey]
			edit.StrokeGeometry = []GeometryPath{{WindingRule: "NONZERO", Commands: doc.blobs[0]}}
			g.Derived[activeKey] = edit
		}},
		{"旧宽度与原始记录不一致", func(g *InstanceGeometry) {
			edit := g.Overrides[oldKey]
			edit.StrokeWeight = new(float32(4))
			g.Overrides[oldKey] = edit
		}},
		{"旧声明夹带其他属性", func(g *InstanceGeometry) {
			edit := g.Overrides[oldKey]
			edit.Opacity = new(float32(0.5))
			g.Overrides[oldKey] = edit
		}},
		{"旧颜料绑定不等于活动绑定", func(g *InstanceGeometry) {
			edit := g.Overrides[oldKey]
			paint := edit.StrokePaints[0]
			paint.ColorBinding = &ResourceRef{GUID: new(ID{7, 3})}
			edit.StrokePaints = []Paint{paint}
			g.Overrides[oldKey] = edit
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			modified := input
			modified.Overrides, modified.Derived = maps.Clone(input.Overrides), maps.Clone(input.Derived)
			tc.mutate(&modified)
			reject(t, modified)
		})
	}
	t.Run("不接受同路径重复字段", func(t *testing.T) {
		repeated, err := doc.InstanceGeometry(ctx, duplicate)
		if err != nil {
			t.Fatal(err)
		}
		reject(t, repeated)
	})
	t.Run("歧义仍然由活动树报错", func(t *testing.T) {
		doc.nodes[current].OverrideKey = &old
		t.Cleanup(func() { doc.nodes[current].OverrideKey = nil })
		id := occurrenceTestLayer(t, doc, active, "VECTOR", 18, 18, 3, 3, nil)
		doc.nodes[id].OverrideKey = &old
		_, err := doc.ResolveInstanceEdits(ctx, input)
		if _, ok := errors.AsType[ambiguousInstanceSegment](err); !ok {
			t.Fatalf("歧义路径未报错: %v", err)
		}
	})
}
