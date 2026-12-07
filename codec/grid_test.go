package codec

import (
	"bytes"
	"crypto/sha256"
	"io"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/godeps/gofig/codec/kiwi"
)

func TestMaterialGridSourceRoundTrip(t *testing.T) {
	ctx := t.Context()
	base := openFixture(t, "material3")
	doc := mergeDoc(t, base)
	grids := map[string]int{
		"58694:34208": 5, "58027:76098": 10, "58027:76103": 10, "58027:76206": 10,
		"58823:1887": 5, "58823:1910": 10, "58823:1955": 10,
		"58823:2013": 5, "58823:2036": 10, "58823:2081": 10,
		"58823:1761": 3, "58823:1763": 5, "58823:1786": 10, "58823:1831": 10,
	}
	var ids []ID
	for _, id := range doc.Nodes() {
		node, _ := doc.Node(id)
		if node.Stack.Direction != "GRID" {
			continue
		}
		if count := grids[id.String()]; count != len(node.Children) || count == 0 {
			t.Fatalf("未预期的源网格 %s，子项数 %d", id, len(node.Children))
		}
		ids = append(ids, id)
	}
	if len(ids) != len(grids) {
		t.Fatalf("原稿网格数量 %d，期望 %d", len(ids), len(grids))
	}
	for _, id := range ids {
		t.Run(id.String(), func(t *testing.T) {
			if err := doc.CheckGridLayout(ctx, id); err != nil {
				t.Fatal(err)
			}
		})
	}

	// 只检查、读取或预览未编辑的文件不会重写原始归档。
	sourceHash, uneditedHash := sha256.New(), sha256.New()
	if _, err := io.Copy(sourceHash, io.NewSectionReader(base.source, 0, base.size)); err != nil {
		t.Fatal(err)
	}
	if err := doc.Write(ctx, uneditedHash); err != nil || !bytes.Equal(sourceHash.Sum(nil), uneditedHash.Sum(nil)) {
		t.Fatalf("检查网格后未编辑归档发生改变: %v", err)
	}

	pick := func(key string) ID {
		t.Helper()
		id, err := ParseID(key)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	target, first, second, nextRow := pick("58027:76098"), pick("58027:76099"), pick("58694:33833"), pick("58027:76101")
	assertGridBox(t, doc, target, [4]float32{-0.5, 98, 537, 119})
	assertGridBox(t, doc, first, [4]float32{33.70000076, 8.25, 48, 48})
	assertGridBox(t, doc, second, [4]float32{139.1000061, 8.25, 48, 48})
	assertGridBox(t, doc, nextRow, [4]float32{33.70000076, 62.75, 48, 48})

	original := slices.Clone(doc.records)
	allowed := make(map[int]bool)
	gridFields := make(map[ID]map[string][]byte)
	for _, id := range ids {
		node := doc.nodes[id]
		for _, member := range append([]ID{id}, node.Children...) {
			allowed[doc.nodes[member].recordIndex] = true
			gridFields[member] = savedGridFields(t, doc, member)
		}
	}
	for _, id := range ids {
		node := doc.nodes[id]
		change := GeometryChange{Width: new(node.Width + 100)}
		if id.String() == "58823:1761" {
			// 三个高度固定的子容器只移动位置，后两行分别下移 30 和 60。
			change = GeometryChange{Height: new(node.Height + 90)}
		}
		if err := doc.SetGeometry(ctx, id, change); err != nil {
			t.Fatalf("调整源网格 %s: %v", id, err)
		}
	}
	var output bytes.Buffer
	if err := doc.Write(ctx, &output); err != nil {
		t.Fatal(err)
	}
	archive := openMergeBytes(t, output.Bytes())
	reopened := mergeDoc(t, archive)
	if len(reopened.records) != len(original) || !slices.Equal(reopened.Pages(), doc.Pages()) || !reflect.DeepEqual(reopened.blobs, doc.blobs) {
		t.Fatal("重开后记录、页面或 Blob 发生改变")
	}
	for i, raw := range original {
		if !allowed[i] && !bytes.Equal(raw, reopened.records[i]) {
			t.Fatalf("重开后无关记录 %d 发生改变", i)
		}
	}
	for name, member := range base.members {
		if member == base.canvas {
			continue
		}
		got := archive.members[name]
		if got == nil || got.CRC32 != member.CRC32 || got.UncompressedSize64 != member.UncompressedSize64 {
			t.Fatalf("归档资源发生改变: %s", name)
		}
	}
	for member, fields := range gridFields {
		if !maps.EqualFunc(fields, savedGridFields(t, reopened, member), bytes.Equal) {
			t.Fatalf("图层 %s 的源网格声明发生修改", member)
		}
	}
	for _, id := range ids {
		if err := reopened.CheckGridLayout(ctx, id); err != nil {
			t.Fatal(err)
		}
	}
	assertGridBox(t, reopened, target, [4]float32{-0.5, 98, 637, 119})
	assertGridBox(t, reopened, first, [4]float32{43.7, 8.25, 48, 48})
	assertGridBox(t, reopened, second, [4]float32{169.1, 8.25, 48, 48})
	assertGridBox(t, reopened, nextRow, [4]float32{43.7, 62.75, 48, 48})
	assertGridBox(t, reopened, pick("58823:2010"), [4]float32{20, 20, 536, 410})
	assertGridBox(t, reopened, pick("58823:1762"), [4]float32{20, 470, 536, 410})
	assertGridBox(t, reopened, pick("58823:1886"), [4]float32{20, 920, 536, 386})
}

func savedGridFields(t *testing.T, doc *Document, id ID) map[string][]byte {
	t.Helper()
	fields := make(map[string][]byte)
	if err := doc.VisitFields(t.Context(), id, func(field *kiwi.Field, raw []byte) error {
		if strings.HasPrefix(field.Name, "grid") {
			fields[field.Name] = raw
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return fields
}

func assertGridBox(t *testing.T, doc *Document, id ID, want [4]float32) {
	t.Helper()
	node, found := doc.Node(id)
	got := [4]float32{node.Transform[2], node.Transform[5], node.Width, node.Height}
	for i := range got {
		if !found || !sameGridCoordinate(want[i], got[i]) {
			t.Fatalf("图层 %s 的几何 %v，期望 %v", id, got, want)
		}
	}
}

func TestGridResizeTracksAnchorsAndAutoPlacement(t *testing.T) {
	ctx := t.Context()
	doc, err := NewDocument(ctx, "显式网格")
	if err != nil {
		t.Fatal(err)
	}
	add := func(parent ID, kind string, bounds Bounds) ID {
		t.Helper()
		id, err := doc.AddLayer(ctx, LayerSpec{Parent: parent, Kind: kind, Bounds: bounds})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	patch := func(id ID, fields map[string]any) {
		t.Helper()
		if err := doc.patchFields(ctx, doc.nodes[id], fields); err != nil {
			t.Fatal(err)
		}
	}
	guid := func(local uint32) map[string]any {
		return map[string]any{"sessionID": uint32(7), "localID": local}
	}
	position := func(local uint32, key string) map[string]any {
		return map[string]any{"id": guid(local), "position": key}
	}
	sizing := func(local uint32, kind string, value float32) map[string]any {
		measure := map[string]any{"type": kind, "value": value}
		return map[string]any{"id": guid(local), "trackSize": map[string]any{"minSizing": measure, "maxSizing": measure}}
	}
	entries := func(values ...any) map[string]any {
		return map[string]any{"entries": values}
	}
	root := add(doc.Pages()[0], "FRAME", Bounds{Width: 220, Height: 100})
	automatic := add(root, "RECTANGLE", Bounds{Width: 10, Height: 10})
	hidden := add(root, "RECTANGLE", Bounds{X: 80, Y: 75, Width: 10, Height: 10})
	absolute := add(root, "RECTANGLE", Bounds{X: 190, Y: 70, Width: 10, Height: 10})
	anchored := add(root, "RECTANGLE", Bounds{Width: 50, Height: 40})
	partial := add(root, "RECTANGLE", Bounds{Width: 20, Height: 10})
	patch(root, map[string]any{
		"stackMode": "GRID", "stackPrimarySizing": "FIXED",
		"stackVerticalPadding": float32(5), "stackPaddingRight": float32(10),
		"stackPaddingBottom": float32(7), "stackHorizontalPadding": float32(20),
		"gridColumnGap": float32(5), "gridRowGap": float32(8),
		"gridColumns":       entries(position(9, "#"), position(70, "!"), position(12, "\"")),
		"gridColumnsSizing": entries(sizing(12, "FLEX", 1), sizing(9, "FLEX", 2), sizing(70, "FIXED", 30)),
		"gridRows":          entries(position(21, "\""), position(22, "!")),
		"gridRowsSizing":    entries(sizing(21, "FLEX", 1), sizing(22, "FIXED", 25)),
	})
	patch(hidden, map[string]any{
		"visible": false, "gridColumnAnchor": guid(70), "gridRowAnchor": guid(22),
	})
	patch(absolute, map[string]any{
		"stackPositioning": "ABSOLUTE", "horizontalConstraint": "MAX",
		"gridColumnAnchor": guid(70), "gridRowAnchor": guid(22),
	})
	patch(anchored, map[string]any{
		"gridColumnAnchor": guid(12), "gridColumnSpan": uint32(2), "gridRowAnchor": guid(22),
		"gridChildHorizontalAlign": "CENTER", "gridChildVerticalAlign": "MAX",
	})
	patch(partial, map[string]any{"gridRowAnchor": guid(21)})

	// 从源记录重新读取，模拟 SDK 接收的未布局 FIG。
	var source bytes.Buffer
	if err := doc.Write(ctx, &source); err != nil {
		t.Fatal(err)
	}
	doc = mergeDoc(t, openMergeBytes(t, source.Bytes()))
	if err := doc.CheckGridLayout(ctx, root); err == nil {
		t.Fatal("源几何与网格不一致时应拒绝原生资格")
	}
	if err := doc.Resize(ctx, root, GeometryChange{Width: new(float32(280))}, false, nil); err != nil {
		t.Fatal(err)
	}
	assertGridBox(t, doc, automatic, [4]float32{30, 12.5, 10, 10})
	assertGridBox(t, doc, anchored, [4]float32{137.5, -10, 50, 40})
	assertGridBox(t, doc, partial, [4]float32{25, 38, 20, 10})
	assertGridBox(t, doc, hidden, [4]float32{80, 75, 10, 10})
	assertGridBox(t, doc, absolute, [4]float32{250, 70, 10, 10})
	if err := doc.CheckGridLayout(ctx, root); err != nil {
		t.Fatal(err)
	}

	patch(root, map[string]any{"gridAutoTracks": "ROWS"})
	if err := doc.CheckGridLayout(ctx, root); err == nil {
		t.Fatal("隐式轨道仍应受原生门禁限制")
	}
	raw := doc.records[doc.nodes[root].recordIndex]
	if err := doc.Resize(ctx, root, GeometryChange{Width: new(float32(350))}, false, nil); err == nil {
		t.Fatal("未支持的轨道必须拒绝尺寸编辑")
	}
	if !bytes.Equal(raw, doc.records[doc.nodes[root].recordIndex]) {
		t.Fatal("被拒绝的网格编辑修改了源记录")
	}
	assertGridBox(t, doc, root, [4]float32{0, 0, 280, 100})
}

func TestInactiveGridClearOnPlacedFreeform(t *testing.T) {
	empty := map[string]any{"entries": []any{}}
	for _, key := range []string{"gridRowsSizing", "gridColumnsSizing"} {
		if !IsInactiveGridSetting("NONE", key, empty) || IsInactiveGridSetting("GRID", key, empty) || IsInactiveGridSetting("NONE", key, map[string]any{"entries": []any{"unknown"}}) {
			t.Fatalf("grid clear: %s", key)
		}
		cache := InstanceEdit{Presentation: map[string]any{key: empty}}
		if err := cache.CheckDerivedPresentation(Node{}, InstanceEdit{}, 1, false, nil); err != nil {
			t.Fatal(err)
		}
		if err := cache.CheckDerivedPresentation(Node{Stack: StackLayout{Direction: "GRID"}}, InstanceEdit{}, 1, false, nil); err == nil {
			t.Fatal("active grid clear accepted without reflow")
		}
	}
}

func gridFillTestTracks(ids ...ID) (order, sizing map[string]any) {
	positions, sizes := make([]any, 0, len(ids)), make([]any, 0, len(ids))
	for i, id := range ids {
		positions = append(positions, map[string]any{"id": encodeID(id), "position": string(rune('a' + i))})
		flex := map[string]any{"type": "FLEX", "value": float32(1)}
		sizes = append(sizes, map[string]any{"id": encodeID(id), "trackSize": map[string]any{"minSizing": flex, "maxSizing": flex}})
	}
	return map[string]any{"entries": positions}, map[string]any{"entries": sizes}
}

func TestAnchoredGridFillResizesEachAxis(t *testing.T) {
	ctx := t.Context()
	doc, err := NewDocument(ctx, "双轴填充网格")
	if err != nil {
		t.Fatal(err)
	}
	first, second, third := ID{7, 1}, ID{7, 2}, ID{7, 3}
	top, bottom := ID{7, 4}, ID{7, 5}
	columns, columnSizes := gridFillTestTracks(first, second, third)
	rows, rowSizes := gridFillTestTracks(top, bottom)
	root := occurrenceTestLayer(t, doc, doc.Pages()[0], "FRAME", 384, 243, 0, 0, map[string]any{
		"stackMode": "GRID", "gridColumnGap": float32(16), "gridRowGap": float32(16),
		"gridColumns": columns, "gridColumnsSizing": columnSizes, "gridRows": rows, "gridRowsSizing": rowSizes,
	})
	w, h := float32(117.333336), float32(113.5)
	widthOnly := occurrenceTestLayer(t, doc, root, "RECTANGLE", w, h, 0, 129.5, map[string]any{
		"gridColumnAnchor": encodeID(first), "gridRowAnchor": encodeID(bottom), "stackChildPrimaryGrow": float32(1),
	})
	fixed := occurrenceTestLayer(t, doc, root, "RECTANGLE", 40, h, 133.33334, 0, map[string]any{
		"gridColumnAnchor": encodeID(second), "gridRowAnchor": encodeID(top),
	})
	both := occurrenceTestLayer(t, doc, root, "RECTANGLE", w, h, 266.6667, 0, map[string]any{
		"gridColumnAnchor": encodeID(third), "gridRowAnchor": encodeID(top),
		"stackChildPrimaryGrow": float32(1), "stackChildAlignSelf": "STRETCH",
	})
	doc = reopenOccurrenceTest(t, doc)
	if err := doc.CheckGridLayout(ctx, root); err != nil {
		t.Fatal(err)
	}
	assertGridBox(t, doc, widthOnly, [4]float32{0, 129.5, w, h})
	assertGridBox(t, doc, fixed, [4]float32{133.33334, 0, 40, h})
	assertGridBox(t, doc, both, [4]float32{266.6667, 0, w, h})
	archives := make(map[ID]map[string][]byte)
	for _, id := range []ID{root, widthOnly, fixed, both} {
		archives[id] = savedGridFields(t, doc, id)
	}
	if err := doc.Resize(ctx, root, GeometryChange{Width: new(float32(444)), Height: new(float32(283))}, false, nil); err != nil {
		t.Fatal(err)
	}
	doc = reopenOccurrenceTest(t, doc)
	if err := doc.CheckGridLayout(ctx, root); err != nil {
		t.Fatal(err)
	}
	assertGridBox(t, doc, widthOnly, [4]float32{0, 149.5, 137.33333, h})
	assertGridBox(t, doc, fixed, [4]float32{153.33333, 0, 40, h})
	assertGridBox(t, doc, both, [4]float32{306.66666, 0, 137.33333, 133.5})
	for id, fields := range archives {
		if !maps.EqualFunc(fields, savedGridFields(t, doc, id), bytes.Equal) {
			t.Fatalf("编辑改写了图层 %s 的轨道或锚点", id)
		}
	}
	for _, id := range []ID{widthOnly, fixed, both} {
		node, _ := doc.Node(id)
		if node.LayoutGrow != map[ID]float32{widthOnly: 1, both: 1}[id] ||
			(node.LayoutAlign == "STRETCH") != (id == both) {
			t.Fatalf("编辑改写了图层 %s 的源填充字段", id)
		}
	}
}

func TestGridInstanceFillRequiresExactSavedEvidence(t *testing.T) {
	for _, tc := range []struct {
		name, want string
		change     func(map[string]any)
	}{
		{name: "合法"},
		{name: "未知扩张比例", want: "扩张比例未支持", change: func(p map[string]any) { p["stackChildPrimaryGrow"] = float32(2) }},
		{name: "缺锚点", want: "缺少显式轨道锚点", change: func(p map[string]any) { delete(p, "gridColumnAnchor") }},
		{name: "错误锚点", want: "找不到锚定轨道", change: func(p map[string]any) { p["gridColumnAnchor"] = encodeID(ID{99, 99}) }},
		{name: "冲突的对齐", want: "组合未支持", change: func(p map[string]any) { p["gridChildHorizontalAlign"] = "CENTER" }},
		{name: "未知缓存版本", want: "布局缓存版本或缩放未支持", change: func(p map[string]any) {
			p["derivedSymbolDataLayoutVersion"] = int32(9)
		}},
		{name: "缺根缓存", want: "缺少根尺寸缓存", change: func(p map[string]any) { delete(p, "derivedSymbolData") }},
		{name: "旧根缓存", want: "缓存或覆盖与源尺寸不符", change: func(p map[string]any) {
			p["derivedSymbolData"].([]any)[0].(map[string]any)["size"] = map[string]any{"x": float32(99), "y": float32(80)}
		}},
		{name: "旧保存坐标", want: "保存位置或尺寸", change: func(p map[string]any) {
			p["transform"] = encodeMatrix([6]float32{1, 0, 2, 0, 1, 0})
		}},
		{name: "旧保存高度", want: "保存位置或尺寸", change: func(p map[string]any) { p["size"] = map[string]any{"x": float32(100), "y": float32(79)} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			doc, err := NewDocument(ctx, "实例锚点")
			if err != nil {
				t.Fatal(err)
			}
			page := doc.Pages()[0]
			master := occurrenceTestLayer(t, doc, page, "SYMBOL", 25, 20, 0, 0, nil)
			col, top, bottom := ID{7, 1}, ID{7, 2}, ID{7, 3}
			columns, columnSizes := gridFillTestTracks(col)
			rows, rowSizes := gridFillTestTracks(top, bottom)
			root := occurrenceTestLayer(t, doc, page, "FRAME", 100, 176, 0, 0, map[string]any{
				"stackMode": "GRID", "gridRowGap": float32(16),
				"gridColumns": columns, "gridColumnsSizing": columnSizes, "gridRows": rows, "gridRowsSizing": rowSizes,
			})
			patch := map[string]any{
				"gridColumnAnchor": encodeID(col), "gridRowAnchor": encodeID(top), "stackChildPrimaryGrow": float32(1),
				"stackChildAlignSelf":            "STRETCH",
				"symbolData":                     map[string]any{"symbolID": encodeID(master)},
				"derivedSymbolDataLayoutVersion": int32(1),
				"derivedSymbolData":              []any{map[string]any{"guidPath": occurrenceTestPath(master), "size": map[string]any{"x": float32(100), "y": float32(80)}}},
			}
			if tc.change != nil {
				tc.change(patch)
			}
			instance := occurrenceTestLayer(t, doc, root, "INSTANCE", 100, 80, 0, 0, patch)
			doc = reopenOccurrenceTest(t, doc)
			err = doc.CheckGridLayout(ctx, root)
			if tc.want != "" {
				if err == nil || !strings.Contains(err.Error(), tc.want) {
					t.Fatalf("期望 %q，实际 %v", tc.want, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			before := slices.Clone(doc.records)
			for _, change := range []GeometryChange{{Width: new(float32(130))}, {Height: new(float32(200))}} {
				err := doc.SetGeometry(ctx, root, change)
				if err == nil || !strings.Contains(err.Error(), "需要重算组件布局缓存") {
					t.Fatalf("保存的根缓存不能证明实例能随网格伸缩: %v", err)
				}
				if !slices.EqualFunc(before, doc.records, bytes.Equal) {
					t.Fatal("网格重新计算失败后改写了源记录")
				}
				assertGridBox(t, doc, instance, [4]float32{0, 0, 100, 80})
				assertGridBox(t, doc, root, [4]float32{0, 0, 100, 176})
			}
		})
	}
}
