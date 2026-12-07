//go:build gofig_native && cgo

package codec

import (
	"strings"
	"testing"
)

func TestOccurrenceSwapRetainsOldPaddingWithVerifiedReplacementGeometry(t *testing.T) {
	for _, tc := range []struct {
		name        string
		version     int32
		height      float32
		sourceX     float32
		cachedX     float32
		authoredPad bool
		want        bool
	}{
		{name: "换版缓存复现新主组件的尺寸与放置", version: 1, height: 56, sourceX: 336, cachedX: 12, want: true},
		{name: "未知缓存版本", version: 2, height: 56, sourceX: 336, cachedX: 12},
		{name: "缺少根尺寸缓存", version: 1, sourceX: 336, cachedX: 12},
		{name: "缓存尺寸与新主组件不同", version: 1, height: 57, sourceX: 336, cachedX: 12},
		{name: "派生兄弟坐标与主组件不同", version: 1, height: 56, sourceX: 336, cachedX: 13},
		{name: "主组件坐标无法复现", version: 1, height: 56, sourceX: 335, cachedX: 12},
		{name: "显式覆盖内边距", version: 1, height: 56, sourceX: 336, cachedX: 12, authoredPad: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			doc, err := NewDocument(ctx, "换版保留放置内边距")
			if err != nil {
				t.Fatal(err)
			}
			page := doc.Pages()[0]
			layout := func(horizontal, vertical float32) map[string]any {
				return map[string]any{
					"stackMode": "HORIZONTAL", "stackPrimarySizing": "FIXED", "stackCounterSizing": "RESIZE_TO_FIT_WITH_IMPLICIT_SIZE",
					"stackPrimaryAlignItems": "SPACE_EVENLY", "stackCounterAlignItems": "CENTER", "stackSpacing": float32(10),
					"stackHorizontalPadding": horizontal, "stackPaddingRight": horizontal,
					"stackVerticalPadding": vertical, "stackPaddingBottom": vertical,
				}
			}
			old := occurrenceTestLayer(t, doc, page, "SYMBOL", 384, 44, 0, 0, layout(10, 6))
			replacement := occurrenceTestLayer(t, doc, page, "SYMBOL", 384, 56, 0, 0, layout(12, 8))
			leading := occurrenceTestLayer(t, doc, replacement, "FRAME", 138, 40, 12, 8, nil)
			trailing := occurrenceTestLayer(t, doc, replacement, "FRAME", 36, 36, tc.sourceX, 10, nil)
			wrapper := occurrenceTestLayer(t, doc, page, "SYMBOL", 384, 56, 0, 0, nil)
			placed := layout(10, 6)
			placed["symbolData"] = map[string]any{"symbolID": encodeID(old)}
			nested := occurrenceTestLayer(t, doc, wrapper, "INSTANCE", 384, 44, 0, 0, placed)
			swap := map[string]any{"guidPath": occurrenceTestPath(nested), "overriddenSymbolID": encodeID(replacement)}
			if tc.authoredPad {
				swap["stackHorizontalPadding"] = float32(10)
			}
			saved := []any{map[string]any{"guidPath": occurrenceTestPath(nested, leading), "size": map[string]any{"x": float32(138), "y": float32(40)}}}
			if tc.height != 0 {
				saved = append(saved, map[string]any{"guidPath": occurrenceTestPath(nested), "size": map[string]any{"x": float32(384), "y": tc.height}})
			}
			if tc.cachedX != 12 {
				saved = append(saved, map[string]any{"guidPath": occurrenceTestPath(nested, leading),
					"transform": encodeMatrix([6]float32{1, 0, tc.cachedX, 0, 1, 8})})
			}
			root := occurrenceTestLayer(t, doc, page, "INSTANCE", 384, 56, 0, 0, map[string]any{
				"symbolData":                     map[string]any{"symbolID": encodeID(wrapper), "symbolOverrides": []any{swap}},
				"derivedSymbolDataLayoutVersion": tc.version,
				"derivedSymbolData":              saved,
			})
			doc = reopenOccurrenceTest(t, doc)
			got := make(map[ID]Node)
			err = doc.WalkInstance(ctx, root, func(o InstanceOccurrence, children func() error) error {
				got[o.Layer.ID] = o.Layer
				return children()
			})
			if !tc.want {
				if err == nil || !strings.Contains(err.Error(), "缺少有效的派生尺寸和坐标") {
					t.Fatalf("应保留缺少布局证据的诊断，得到 %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got[nested].Stack.Padding != [4]float32{6, 10, 6, 10} ||
				got[nested].Height != 56 || got[leading].Transform[2] != 12 ||
				got[trailing].Transform != [6]float32{1, 0, 336, 0, 1, 10} {
				t.Fatalf("放置内边距或派生几何不匹配：%+v / %+v / %+v", got[nested], got[leading], got[trailing])
			}
		})
	}
}

func TestOccurrenceSwapVerifiesMissingFlowGeometry(t *testing.T) {
	ctx := t.Context()
	doc, err := NewDocument(ctx, "换版流内几何")
	if err != nil {
		t.Fatal(err)
	}
	page := doc.Pages()[0]
	old := occurrenceTestLayer(t, doc, page, "SYMBOL", 100, 24, 0, 0, nil)
	master := occurrenceTestLayer(t, doc, page, "SYMBOL", 60, 24, 0, 0, map[string]any{
		"stackMode": "HORIZONTAL", "stackPrimarySizing": "FIXED", "stackCounterAlignItems": "CENTER",
		"stackHorizontalPadding": float32(4), "stackSpacing": float32(6),
	})
	first := occurrenceTestLayer(t, doc, master, "RECTANGLE", 16, 12, 4, 6, nil)
	second := occurrenceTestLayer(t, doc, master, "RECTANGLE", 24, 16, 26, 4, nil)
	wrapper := occurrenceTestLayer(t, doc, page, "SYMBOL", 100, 24, 0, 0, nil)
	nested := occurrenceTestLayer(t, doc, wrapper, "INSTANCE", 100, 24, 0, 0, map[string]any{
		"symbolData": map[string]any{"symbolID": encodeID(old)},
	})
	root := func(version int32, centered bool, cachedX float32) ID {
		swap := map[string]any{"guidPath": occurrenceTestPath(nested), "overriddenSymbolID": encodeID(master)}
		if centered {
			swap["stackPrimaryAlignItems"] = "CENTER"
		}
		return occurrenceTestLayer(t, doc, page, "INSTANCE", 100, 24, 0, 0, map[string]any{
			"symbolData":                     map[string]any{"symbolID": encodeID(wrapper), "symbolOverrides": []any{swap}},
			"derivedSymbolDataLayoutVersion": version,
			"derivedSymbolData": []any{
				map[string]any{"guidPath": occurrenceTestPath(nested), "size": map[string]any{"x": float32(100), "y": float32(24)}},
				map[string]any{"guidPath": occurrenceTestPath(nested, second),
					"transform": encodeMatrix([6]float32{1, 0, cachedX, 0, 1, 4})},
			},
		})
	}
	valid, unknown, changed, dirty := root(1, false, 26), root(2, false, 26), root(1, true, 26), root(1, false, 27)
	doc = reopenOccurrenceTest(t, doc)
	got := make(map[ID]Node)
	visit := func(o InstanceOccurrence, children func() error) error {
		got[o.Layer.ID] = o.Layer
		return children()
	}
	if err := doc.WalkInstance(ctx, valid, visit); err != nil {
		t.Fatal(err)
	}
	if got[nested].Width != 100 || got[first].Width != 16 || got[first].Transform[2] != 4 ||
		got[first].Transform[5] != 6 || got[second].Transform[2] != 26 {
		t.Fatalf("换版没有复用经过核验的流内几何: %+v / %+v", got[first], got[second])
	}
	for _, tc := range []struct {
		name string
		root ID
	}{{"未知版本", unknown}, {"坐标实际需要重排", changed}, {"兄弟项缓存与布局不符", dirty}} {
		t.Run(tc.name, func(t *testing.T) {
			err := doc.WalkInstance(t.Context(), tc.root, visit)
			if err == nil || !strings.Contains(err.Error(), "缺少有效的派生尺寸和坐标") {
				t.Fatalf("应保留缺少布局证据的诊断，得到 %v", err)
			}
		})
	}
}

func TestOccurrenceSwapUsesOnlyCurrentVariantFlow(t *testing.T) {
	ctx := t.Context()
	doc, err := NewDocument(ctx, "换版作用域")
	if err != nil {
		t.Fatal(err)
	}
	page := doc.Pages()[0]
	layout := map[string]any{"stackMode": "HORIZONTAL", "stackPrimarySizing": "FIXED"}
	original := occurrenceTestLayer(t, doc, page, "SYMBOL", 80, 24, 0, 0, layout)
	discarded := occurrenceTestLayer(t, doc, page, "SYMBOL", 60, 24, 0, 0, layout)
	replacement := occurrenceTestLayer(t, doc, page, "SYMBOL", 100, 24, 0, 0, layout)
	oldChild := occurrenceTestLayer(t, doc, discarded, "RECTANGLE", 10, 10, 0, 0, nil)
	newChild := occurrenceTestLayer(t, doc, replacement, "RECTANGLE", 10, 10, 0, 0, nil)
	innerMaster := occurrenceTestLayer(t, doc, page, "SYMBOL", 80, 24, 0, 0, nil)
	leaf := occurrenceTestLayer(t, doc, innerMaster, "INSTANCE", 80, 24, 0, 0, map[string]any{
		"symbolData": map[string]any{"symbolID": encodeID(original)},
	})
	outerMaster := occurrenceTestLayer(t, doc, page, "SYMBOL", 80, 24, 0, 0, nil)
	inner := occurrenceTestLayer(t, doc, outerMaster, "INSTANCE", 80, 24, 0, 0, map[string]any{
		"symbolData": map[string]any{"symbolID": encodeID(innerMaster), "symbolOverrides": []any{
			map[string]any{"guidPath": occurrenceTestPath(leaf), "overriddenSymbolID": encodeID(discarded),
				"stackPrimaryAlignItems": "CENTER"},
		}},
		"derivedSymbolDataLayoutVersion": int32(1),
		"derivedSymbolData": []any{
			map[string]any{"guidPath": occurrenceTestPath(leaf, oldChild), "size": map[string]any{"x": float32(20), "y": float32(10)}},
		},
	})
	root := func(version int32) ID {
		return occurrenceTestLayer(t, doc, page, "INSTANCE", 80, 24, 0, 0, map[string]any{
			"symbolData": map[string]any{"symbolID": encodeID(outerMaster), "symbolOverrides": []any{
				map[string]any{"guidPath": occurrenceTestPath(inner, leaf), "overriddenSymbolID": encodeID(replacement)},
			}},
			"derivedSymbolDataLayoutVersion": version,
			"derivedSymbolData": []any{map[string]any{
				"guidPath": occurrenceTestPath(inner, leaf, newChild),
				"size":     map[string]any{"x": float32(15), "y": float32(10)},
			}},
		})
	}
	valid, unknown := root(1), root(2)
	doc = reopenOccurrenceTest(t, doc)
	got := make(map[ID]Node)
	visit := func(o InstanceOccurrence, children func() error) error {
		got[o.Layer.ID] = o.Layer
		return children()
	}
	if err := doc.WalkInstance(ctx, valid, visit); err != nil {
		t.Fatal(err)
	}
	if got[newChild].Width != 15 || got[oldChild].ID != (ID{}) {
		t.Fatalf("换版使用了已被替代的子层或几何: %+v / %+v", got[newChild], got[oldChild])
	}
	if err := doc.WalkInstance(ctx, unknown, visit); err == nil || !strings.Contains(err.Error(), "缺少有效的派生尺寸和坐标") {
		t.Fatalf("末次换版的未知缓存版本需要明确诊断，得到 %v", err)
	}
}

func TestOccurrenceSwapChecksCachedReplacementAlongItsSourceAxis(t *testing.T) {
	ctx := t.Context()
	doc, err := NewDocument(ctx, "保留旧放置轴")
	if err != nil {
		t.Fatal(err)
	}
	page := doc.Pages()[0]
	oldFlow := map[string]any{"stackMode": "VERTICAL", "stackPrimarySizing": "FIXED"}
	old := occurrenceTestLayer(t, doc, page, "SYMBOL", 80, 16, 0, 0, oldFlow)
	master := occurrenceTestLayer(t, doc, page, "SYMBOL", 50, 20, 0, 0, map[string]any{
		"stackMode": "HORIZONTAL", "stackSpacing": float32(10),
	})
	first := occurrenceTestLayer(t, doc, master, "RECTANGLE", 20, 20, 0, 0, nil)
	second := occurrenceTestLayer(t, doc, master, "RECTANGLE", 20, 20, 30, 0, nil)
	wrapper := occurrenceTestLayer(t, doc, page, "SYMBOL", 80, 16, 0, 0, nil)
	nested := occurrenceTestLayer(t, doc, wrapper, "INSTANCE", 80, 16, 0, 0, map[string]any{
		"symbolData": map[string]any{"symbolID": encodeID(old)}, "stackMode": "VERTICAL", "stackPrimarySizing": "FIXED",
	})
	root := func(width float32) ID {
		return occurrenceTestLayer(t, doc, page, "INSTANCE", 80, 16, 0, 0, map[string]any{
			"symbolData": map[string]any{"symbolID": encodeID(wrapper), "symbolOverrides": []any{
				map[string]any{"guidPath": occurrenceTestPath(nested), "overriddenSymbolID": encodeID(master)},
			}},
			"derivedSymbolDataLayoutVersion": int32(1),
			"derivedSymbolData": []any{map[string]any{
				"guidPath": occurrenceTestPath(nested), "size": map[string]any{"x": width, "y": float32(20)},
			}},
		})
	}
	valid, differentSize := root(50), root(51)
	doc = reopenOccurrenceTest(t, doc)
	got := make(map[ID]Node)
	visit := func(o InstanceOccurrence, children func() error) error {
		got[o.Layer.ID] = o.Layer
		return children()
	}
	if err := doc.WalkInstance(ctx, valid, visit); err != nil {
		t.Fatal(err)
	}
	if got[nested].Stack.Direction != "VERTICAL" || got[first].Transform[2] != 0 ||
		got[second].Transform[2] != 30 || got[second].Transform[5] != 0 {
		t.Fatalf("换版未复用新主组件的存档坐标: %+v / %+v", got[first], got[second])
	}
	if err := doc.WalkInstance(ctx, differentSize, visit); err == nil || !strings.Contains(err.Error(), "缺少有效的派生尺寸和坐标") {
		t.Fatalf("轴不一致且缓存尺寸不同，应报告缺少几何证据，得到 %v", err)
	}
}

func TestSparseSwapCannotAssumeAnUnresolvedAxisLimit(t *testing.T) {
	for _, field := range []string{"MIN_WIDTH", "MIN_HEIGHT", "MAX_WIDTH", "MAX_HEIGHT"} {
		if !hasFlowBindings(map[string]map[string]any{field: {"dataType": "ALIAS"}}) {
			t.Fatalf("%s may change the children's allocated space", field)
		}
	}
}

func TestSwappedFlowAcceptsOnlyUnchangingLiteralSizeInputs(t *testing.T) {
	set, token, mode := ID{Local: 10}, ID{Local: 11}, ID{Local: 12}
	values := map[ID]VariableValue{mode: {Type: "FLOAT", Value: float32(16)}}
	collection := VariableResource{Kind: "VARIABLE_SET", ID: set, Modes: []VariableMode{{ID: mode}}}
	variable := VariableResource{Kind: "VARIABLE", ID: token, Parent: set, ValueType: "FLOAT", Values: values}
	makeResolver := func() *VariableResolver {
		idx, err := IndexVariables([]VariableResource{collection, variable})
		if err != nil {
			t.Fatal(err)
		}
		return NewVariableResolver(nil, idx)
	}
	bound := map[string]map[string]any{"STACK_SPACING": {"dataType": "ALIAS", "resolvedDataType": "FLOAT", "value": map[string]any{"alias": map[string]any{"guid": encodeID(token)}}}}
	node := Node{Kind: "FRAME", Stack: StackLayout{Direction: "VERTICAL", Gap: 32}}
	if !makeResolver().fixedFlowInputs(node, bound, 2) {
		t.Fatal("fixed 16-unit gap at 2x should match 32")
	}
	if makeResolver().fixedFlowInputs(node, bound, 1) {
		t.Fatal("different gap reused the old flow")
	}
	other := ID{Local: 13}
	collection.Modes = append(collection.Modes, VariableMode{ID: other})
	values[other] = VariableValue{Type: "FLOAT", Value: float32(24)}
	if makeResolver().fixedFlowInputs(node, bound, 2) {
		t.Fatal("another collection mode could alter layout")
	}
}

func TestFixedQuarterTurnUsesTransformedFlowBoxWithoutRewritingSource(t *testing.T) {
	n := Node{Kind: "FRAME", HasSize: true, Visible: true, Width: 152, Height: 16, Transform: [6]float32{6.123234e-17, -1, 184, 1, 6.123234e-17, 0}}
	input := []Node{n}
	rows, ok := sparseFlowBoxes(input)
	if !ok || rows[0].Width != 16 || rows[0].Height != 152 || rows[0].Transform != [6]float32{1, 0, 168, 0, 1, 0} || input[0].Transform != n.Transform {
		t.Fatal("incorrect rotated flow bounds")
	}
	n.Transform[0] = 0.3
	if _, ok := sparseFlowBoxes([]Node{n}); ok {
		t.Fatal("skew was treated as a quarter turn")
	}
	n = input[0]
	n.LayoutGrow = 1
	if _, ok := sparseFlowBoxes([]Node{n}); ok {
		t.Fatal("rotated flexible axis was treated as fixed")
	}
}
