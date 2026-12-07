package codec

import (
	"bytes"
	"reflect"
	"slices"
	"testing"
)

func TestPaletteDetachesMatchingStyleAndVariable(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	doc, err := NewDocument(ctx, "调色板")
	if err != nil {
		t.Fatal(err)
	}
	page := doc.Pages()[0]
	light, dark := ID{Session: 9, Local: 1}, ID{Session: 9, Local: 2}
	collection := occurrenceTestLayer(t, doc, page, "VARIABLE_SET", 0, 0, 0, 0, map[string]any{
		"internalOnly": true, "variableSetModes": []any{
			map[string]any{"id": encodeID(light), "name": "Light"},
			map[string]any{"id": encodeID(dark), "name": "Dark"},
		},
	})
	encodeColorValue := func(color Color) map[string]any {
		return map[string]any{"dataType": "COLOR", "value": map[string]any{"colorValue": solidPaint(color)["color"]}}
	}
	cold, warm := Color{B: 1, A: .25}, Color{R: 1, A: .4}
	token := occurrenceTestLayer(t, doc, collection, "VARIABLE", 0, 0, 0, 0, map[string]any{
		"variableResolvedType": "COLOR", "variableSetID": map[string]any{"guid": encodeID(collection)},
		"variableDataValues": map[string]any{"entries": []any{
			map[string]any{"modeID": encodeID(light), "variableData": encodeColorValue(cold)},
			map[string]any{"modeID": encodeID(dark), "variableData": encodeColorValue(warm)},
		}},
	})
	bound := solidPaint(Color{G: 1, A: 1})
	bound["colorVar"] = map[string]any{
		"dataType": "ALIAS", "resolvedDataType": "COLOR",
		"value": map[string]any{"alias": map[string]any{"guid": encodeID(token)}},
	}
	bound["visible"] = false
	otherToken := occurrenceTestLayer(t, doc, collection, "VARIABLE", 0, 0, 0, 0, map[string]any{
		"variableResolvedType": "COLOR", "variableSetID": map[string]any{"guid": encodeID(collection)},
		"variableDataValues": map[string]any{"entries": []any{
			map[string]any{"modeID": encodeID(light), "variableData": encodeColorValue(cold)},
		}},
	})
	otherBound := solidPaint(Color{B: 1, A: .8})
	otherBound["colorVar"] = map[string]any{
		"dataType": "ALIAS", "resolvedDataType": "COLOR",
		"value": map[string]any{"alias": map[string]any{"guid": encodeID(otherToken)}},
	}
	style := occurrenceTestLayer(t, doc, page, "RECTANGLE", 1, 1, 0, 0, map[string]any{
		"styleType": "FILL", "fillPaints": []any{bound, solidPaint(Color{R: 1, G: 1, A: .6})},
	})
	ref := map[string]any{"guid": encodeID(style)}
	parent := occurrenceTestLayer(t, doc, page, "FRAME", 20, 20, 0, 0, map[string]any{
		"variableModeBySetMap": map[string]any{"entries": []any{
			map[string]any{"variableSetID": map[string]any{"guid": encodeID(collection)}, "variableModeID": encodeID(dark)},
		}},
	})
	consumer := occurrenceTestLayer(t, doc, parent, "RECTANGLE", 10, 10, 1, 2, map[string]any{
		"styleIdForFill": ref, "styleIdForStrokeFill": ref,
		"strokeWeight": float32(2), "dashPattern": []any{float32(2), float32(3)},
		"fillPaints": []any{solidPaint(Color{G: 1, A: 1})},
	})
	sibling := occurrenceTestLayer(t, doc, page, "RECTANGLE", 10, 10, 0, 0, map[string]any{"styleIdForFill": ref})
	opacity := solidPaint(warm)
	opacity["opacityVar"] = map[string]any{
		"dataType": "FLOAT", "value": map[string]any{"floatValue": float32(.4)},
	}
	local := occurrenceTestLayer(t, doc, parent, "RECTANGLE", 10, 10, 0, 0, map[string]any{
		"fillPaints": []any{bound, otherBound, opacity},
	})
	doc = reopenOccurrenceTest(t, doc)
	original := slices.Clone(doc.records)
	layers, err := NewStyleResolver(doc).ReadPalette(ctx, parent, "")
	if err != nil || len(layers) != 3 {
		t.Fatalf("读取子树: %+v / %v", layers, err)
	}
	want := PaintCount{Fills: 3, Strokes: 1}
	replacements := map[[3]byte]Color{{255, 0, 0}: {G: 1, A: 1}}
	err = doc.Edit(func(draft *Document) error {
		updated, counts, err := draft.replacePaletteColors(ctx, layers, replacements)
		if err == nil && (updated != 2 || counts[[3]byte{255, 0, 0}] != want) {
			t.Fatalf("当前模式的颜料计数: %d, %v", updated, counts)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	doc = reopenOccurrenceTest(t, doc)
	for i, raw := range doc.records {
		if i != doc.nodes[consumer].recordIndex && i != doc.nodes[local].recordIndex && !bytes.Equal(raw, original[i]) {
			t.Fatalf("未选中的源记录 %d 发生变化", i)
		}
	}
	resolver := NewStyleResolver(doc)
	for _, stroke := range []bool{false, true} {
		paints, err := resolver.Paints(ctx, consumer, stroke)
		if err != nil || len(paints) != 2 || paints[0].Bound || paints[0].Visible ||
			paints[0].Color != (Color{G: 1, A: 1}) || paints[0].Opacity != .4 ||
			paints[1].Color != (Color{R: 1, G: 1, A: .6}) {
			t.Fatalf("重开的脱离样式颜料 stroke=%t: %+v / %v", stroke, paints, err)
		}
	}
	for _, field := range []string{"styleIdForFill", "styleIdForStrokeFill"} {
		raw, err := lookupField(ctx, doc.node, doc.records[doc.nodes[consumer].recordIndex], field)
		if err != nil || raw != nil {
			t.Fatalf("消费者仍引用共享样式 %s: %x / %v", field, raw, err)
		}
	}
	localPaints, err := doc.Fills(ctx, local)
	if err != nil || len(localPaints) != 3 || localPaints[0].Bound ||
		localPaints[1].ColorBinding == nil || localPaints[1].ColorBinding.GUID == nil ||
		*localPaints[1].ColorBinding.GUID != otherToken || !localPaints[2].OtherBinding ||
		localPaints[2].Color != (Color{G: 1, A: .4}) {
		t.Fatalf("局部替换修改了另一条颜色绑定: %+v / %v", localPaints, err)
	}
	siblingLayers, err := resolver.ReadPalette(ctx, sibling, "")
	if err != nil || len(siblingLayers) != 1 ||
		!slices.Equal(slices.Collect(siblingLayers[0].SolidColors(false)), []Color{
			{B: 1, A: 1}, {R: 1, G: 1, A: .6},
		}) {
		t.Fatalf("其他模式的消费者外观发生变化: %+v / %v", siblingLayers, err)
	}
}

func TestPaletteWritesOuterInstanceOnly(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	doc, err := NewDocument(ctx, "实例调色板")
	if err != nil {
		t.Fatal(err)
	}
	page := doc.Pages()[0]
	red := Color{R: 1, A: .7}
	blue := Color{B: 1, A: .8}
	paints := func(color Color) []any { return []any{solidPaint(color)} }
	inner := occurrenceTestLayer(t, doc, page, "SYMBOL", 12, 12, 0, 0, nil)
	leaf := occurrenceTestLayer(t, doc, inner, "RECTANGLE", 10, 10, 1, 1, map[string]any{"fillPaints": paints(blue)})
	master := occurrenceTestLayer(t, doc, page, "SYMBOL", 32, 16, 0, 0, map[string]any{"fillPaints": paints(red)})
	nested := func(x float32) ID {
		return occurrenceTestLayer(t, doc, master, "INSTANCE", 12, 12, x, 1, map[string]any{
			"symbolData": map[string]any{"symbolID": encodeID(inner), "symbolOverrides": []any{
				map[string]any{"guidPath": occurrenceTestPath(leaf), "fillPaints": paints(red), "opacity": float32(.8)},
			}},
		})
	}
	left, right := nested(1), nested(17)
	style := occurrenceTestLayer(t, doc, page, "RECTANGLE", 1, 1, 0, 0, map[string]any{
		"styleType": "FILL", "fillPaints": paints(blue),
	})
	placed := func(x float32) ID {
		return occurrenceTestLayer(t, doc, page, "INSTANCE", 32, 16, x, 0, map[string]any{
			"symbolData": map[string]any{"symbolID": encodeID(master), "symbolOverrides": []any{
				map[string]any{
					"guidPath": occurrenceTestPath(left, leaf), "name": "placed leaf",
					"styleIdForStrokeFill": map[string]any{"guid": encodeID(style)},
				},
				map[string]any{"guidPath": occurrenceTestPath(left, leaf), "strokePaints": paints(red)},
			}},
		})
	}
	first, second := placed(0), placed(50)
	unsupported := occurrenceTestLayer(t, doc, page, "INSTANCE", 4, 4, 0, 0, map[string]any{
		"symbolData": map[string]any{"symbolID": encodeID(ID{Session: 9, Local: 99})},
	})
	doc = reopenOccurrenceTest(t, doc)
	original := slices.Clone(doc.records)
	root := first.String() + "/" + left.String() + "/" + leaf.String()
	reader := NewStyleResolver(doc)
	layers, err := reader.ReadPalette(ctx, first, root)
	if err != nil || len(layers) != 1 || layers[0].ID != root || layers[0].Name != "placed leaf" || layers[0].SkipReason != "" {
		t.Fatalf("无法读取嵌套实例路径: %+v / %v", layers, err)
	}
	replacements := map[[3]byte]Color{{255, 0, 0}: {G: 1, A: 1}}
	if err := doc.Edit(func(draft *Document) error {
		updated, counts, err := draft.replacePaletteColors(ctx, layers, replacements)
		if err == nil && (updated != 1 || counts[[3]byte{255, 0, 0}] != (PaintCount{Fills: 1, Strokes: 1})) {
			t.Fatalf("覆盖写入计数: %d, %v, %+v", updated, counts, layers)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	doc = reopenOccurrenceTest(t, doc)
	for i, raw := range doc.records {
		if i != doc.nodes[first].recordIndex && !bytes.Equal(raw, original[i]) {
			t.Fatalf("实例编辑修改了另一个源记录 %d", i)
		}
	}
	green := Color{G: 1, A: .7}
	reader = NewStyleResolver(doc)
	if err := doc.WalkInstance(ctx, first, func(layer InstanceOccurrence, children func() error) error {
		if layer.Path == root {
			for _, stroke := range []bool{false, true} {
				paints, err := reader.OccurrencePaints(ctx, layer, stroke)
				if err != nil || len(paints) != 1 || paints[0].Color != green ||
					layer.Layer.Name != "placed leaf" || layer.Layer.Opacity != .8 {
					t.Fatalf("重开的覆盖未生效或改变其他属性: %+v / %v", paints, err)
				}
			}
		}
		return children()
	}); err != nil {
		t.Fatal(err)
	}
	for _, row := range []struct{ owner, nested ID }{{owner: first, nested: right}, {owner: second, nested: left}} {
		owner := row.owner
		address := owner.String() + "/" + row.nested.String() + "/" + leaf.String()
		layers, err := reader.ReadPalette(ctx, owner, address)
		if err != nil || len(layers) != 1 ||
			!reflect.DeepEqual(slices.Collect(layers[0].SolidColors(false)), []Color{red}) {
			t.Fatalf("兄弟实例被修改: %+v / %v", layers, err)
		}
	}
	skipped, err := reader.ReadPalette(ctx, unsupported, "")
	if err != nil || len(skipped) != 1 || skipped[0].SkipReason != paletteInstance {
		t.Fatalf("缺少主组件的实例未明确报告: %+v / %v", skipped, err)
	}
	// 单独重着色物理实例的根。根路径使用主组件 GUID，写入仍归当前放置所有。
	layers, err = reader.ReadPalette(ctx, first, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := doc.Edit(func(draft *Document) error {
		updated, counts, err := draft.replacePaletteColors(ctx, layers[:1], replacements)
		if err == nil && (updated != 1 || counts[[3]byte{255, 0, 0}].Fills != 1) {
			t.Fatalf("实例根覆盖未写入: %d / %v", updated, counts)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	doc = reopenOccurrenceTest(t, doc)
	layer, err := doc.InstanceRoot(ctx, first)
	if err != nil {
		t.Fatal(err)
	}
	fills, err := NewStyleResolver(doc).OccurrencePaints(ctx, layer, false)
	if err != nil || len(fills) != 1 || fills[0].Color != green {
		t.Fatalf("重开的实例根颜料: %+v / %v", fills, err)
	}
}

func TestPaletteSkipsNestedPaintsAndCountsProtectedDescendants(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	doc, err := NewDocument(ctx, "独立区域与分段文字")
	if err != nil {
		t.Fatal(err)
	}
	page := doc.Pages()[0]
	red := Color{R: 1, A: 1}
	paints := []any{solidPaint(red)}
	text := func(row map[string]any) ID {
		row["styleID"] = uint32(1)
		return occurrenceTestLayer(t, doc, page, "TEXT", 16, 12, 0, 0, map[string]any{
			"fillPaints": paints,
			"textData": map[string]any{
				"characters": "A", "characterStyleIDs": []any{uint32(1)}, "styleOverrideTable": []any{row},
			},
		})
	}
	mixed := text(map[string]any{"fillPaints": paints})
	plain := text(map[string]any{"fontSize": float32(14)})
	// 网络头记录一个区域，区域使用 styleID 1。无需轮廓即可读取其独立颜料。
	doc.blobs = [][]byte{{0, 0, 0, 0, 0, 0, 0, 0, 1, 0, 0, 0, 2, 0, 0, 0, 0, 0, 0, 0}}
	vector := occurrenceTestLayer(t, doc, page, "VECTOR", 10, 10, 0, 0, map[string]any{
		"fillPaints": paints, "vectorData": map[string]any{
			"vectorNetworkBlob":  uint32(0),
			"styleOverrideTable": []any{map[string]any{"styleID": uint32(1), "fillPaints": paints}},
		},
	})
	componentSet := occurrenceTestLayer(t, doc, page, "FRAME", 20, 20, 0, 0, map[string]any{"isStateGroup": true})
	definition := occurrenceTestLayer(t, doc, componentSet, "SYMBOL", 15, 15, 0, 0, map[string]any{"fillPaints": paints})
	subtree := occurrenceTestLayer(t, doc, definition, "FRAME", 12, 12, 0, 0, nil)
	descendant := occurrenceTestLayer(t, doc, subtree, "RECTANGLE", 10, 10, 0, 0, map[string]any{"fillPaints": paints})
	style := occurrenceTestLayer(t, doc, page, "FRAME", 10, 10, 0, 0, map[string]any{"styleType": "FILL"})
	child := occurrenceTestLayer(t, doc, style, "RECTANGLE", 10, 10, 0, 0, map[string]any{"fillPaints": paints})
	doc = reopenOccurrenceTest(t, doc)
	original := slices.Clone(doc.records)
	resolver := NewStyleResolver(doc)
	layers, err := resolver.ReadPalette(ctx, page, "")
	if err != nil || len(layers) != 10 {
		t.Fatalf("页面遍历未包含完整跳过子树: %d / %v", len(layers), err)
	}
	want := map[string]string{
		mixed.String(): paletteNestedPaints, vector.String(): paletteNestedPaints,
		componentSet.String(): paletteComponent, definition.String(): paletteComponent,
		subtree.String(): paletteComponent, descendant.String(): paletteComponent,
		style.String(): paletteInternal, child.String(): paletteInternal,
	}
	for _, entry := range layers {
		if entry.SkipReason != want[entry.ID] {
			t.Fatalf("图层 %s 跳过原因 %q，期望 %q", entry.ID, entry.SkipReason, want[entry.ID])
		}
	}
	bounded, err := resolver.ReadPalette(ctx, subtree, "")
	if err != nil || len(bounded) != 2 || bounded[0].SkipReason != paletteComponent || bounded[1].SkipReason != paletteComponent {
		t.Fatalf("显式子树忽略了祖先定义: %+v / %v", bounded, err)
	}
	if err := doc.Edit(func(draft *Document) error {
		updated, counts, err := draft.replacePaletteColors(ctx, layers, map[[3]byte]Color{{255, 0, 0}: {B: 1, A: 1}})
		if err == nil && (updated != 1 || counts[[3]byte{255, 0, 0}].Fills != 1) {
			t.Fatalf("计数包含独立颜料或保护定义: %d, %v", updated, counts)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	doc = reopenOccurrenceTest(t, doc)
	for i, raw := range doc.records {
		if i != doc.nodes[plain].recordIndex && !bytes.Equal(raw, original[i]) {
			t.Fatalf("应跳过的记录 %d 已变化", i)
		}
	}
	fills, err := doc.Fills(ctx, plain)
	if err != nil || len(fills) != 1 || fills[0].Color != (Color{B: 1, A: 1}) {
		t.Fatalf("仅带字体覆盖的文字未重着色: %+v / %v", fills, err)
	}
}

func TestPaletteCountsSkippedLayersTowardsLimit(t *testing.T) {
	t.Parallel()
	doc, err := NewDocument(t.Context(), "遍历限制")
	if err != nil {
		t.Fatal(err)
	}
	root := occurrenceTestLayer(t, doc, doc.Pages()[0], "SYMBOL", 1, 1, 0, 0, nil)
	for range paletteLimit {
		occurrenceTestLayer(t, doc, root, "RECTANGLE", 1, 1, 0, 0, nil)
	}
	if layers, err := NewStyleResolver(doc).ReadPalette(t.Context(), root, ""); err != errPaletteLimit || len(layers) != 0 {
		t.Fatalf("受保护的 %d 层未触发遍历限制: %d / %v", paletteLimit+1, len(layers), err)
	}
}
