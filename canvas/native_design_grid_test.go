package canvas

import (
	"encoding/json/jsontext"
	"fmt"
	"math"
	"reflect"
	"slices"
	"strings"
	"testing"

	figcodec "github.com/godeps/gofig/codec"
)

func TestNativeDesignGridSavedTrackAndJSXRoundTrip(t *testing.T) {
	s := newDesignTestSession(t, Native{})
	id := renderDesignTest(t, s, `
		<Frame name="Grid" grid width={210} height={150} columns="40px minmax(0, 1fr)" rows="auto 1fr"
		  p={4} columnGap={10} rowGap={8}>
		  <Rectangle name="Header" col={1} row={1} colSpan={2} w="fill" h={24} bg="#4f73aa" />
		  <Rectangle name="Right" colStart={2} col={1} rowStart={2} row={1} w="fill" h="fill" />
		  <Rectangle name="Auto placed" w={12} h={13} />
		</Frame>`)[0]
	s.doc, s.layout = reopenDesignTest(t, s.doc), nil
	grid := assertNativeDesignGrid(t, s.doc, id, [][4]float32{
		{4, 4, 202, 24}, {54, 36, 152, 110}, {4, 36, 12, 13},
	})
	rootFields := readAuthoredFigJamFields(t, s.doc, id)
	if rootFields["stackMode"] != "GRID" || rootFields["gridColumnGap"] != float32(10) || rootFields["gridRowGap"] != float32(8) {
		t.Fatalf("Kiwi 网格模式或间距有误: %v", rootFields)
	}
	cols := assertDesignGridTrackFields(t, rootFields, "gridColumns", []figcodec.GridTrack{
		{Sizing: "FIXED", Value: 40}, {Sizing: "FLEX", Value: 1, IntrinsicMin: true},
	})
	rows := assertDesignGridTrackFields(t, rootFields, "gridRows", []figcodec.GridTrack{
		{Sizing: "HUG"}, {Sizing: "FLEX", Value: 1, IntrinsicMin: true},
	})
	allTracks := append(slices.Clone(cols), rows...)
	for i, track := range allTracks {
		if slices.Contains(allTracks[:i], track) {
			t.Fatalf("轨道 GUID 重复: %s", track)
		}
	}
	for i, anchors := range [][2]figcodec.ID{{cols[0], rows[0]}, {cols[1], rows[1]}} {
		fields := readAuthoredFigJamFields(t, s.doc, grid.Children[i])
		for axis, key := range [...]string{"gridColumnAnchor", "gridRowAnchor"} {
			got, ok := figcodec.ComponentPropertyID(fields[key])
			if !ok || got != anchors[axis] {
				t.Fatalf("子项 %d 的 %s 锚点为 %v，期望 %v", i, key, got, anchors[axis])
			}
		}
		if i == 0 && fields["gridColumnSpan"] != uint32(2) {
			t.Fatalf("Kiwi 横向跨度有误: %v", fields)
		}
	}
	automatic := readAuthoredFigJamFields(t, s.doc, grid.Children[2])
	if automatic["gridColumnAnchor"] != nil || automatic["gridRowAnchor"] != nil ||
		automatic["gridChildHorizontalAlign"] != "MIN" || automatic["gridChildVerticalAlign"] != "MIN" {
		t.Fatalf("Kiwi 自动放置或对齐有误: %v", automatic)
	}

	args := jsontext.Value(fmt.Sprintf(`{"id":%q,"width":280,"height":180}`, id.String()))
	if _, err := s.tool("resize_node", args); err != nil {
		t.Fatal(err)
	}
	s.doc, s.layout = reopenDesignTest(t, s.doc), nil
	want := [][4]float32{{4, 4, 272, 24}, {54, 36, 222, 140}, {4, 36, 12, 13}}
	assertNativeDesignGrid(t, s.doc, id, want)
	args = jsontext.Value(fmt.Sprintf(`{"id":%q,"width":272,"height":36}`, grid.Children[0].String()))
	if _, err := s.tool("resize_node", args); err != nil {
		t.Fatal(err)
	}
	s.doc, s.layout = reopenDesignTest(t, s.doc), nil
	want = [][4]float32{{4, 4, 272, 36}, {54, 48, 222, 128}, {4, 48, 12, 13}}
	assertNativeDesignGrid(t, s.doc, id, want)
	after := readAuthoredFigJamFields(t, s.doc, id)
	for _, field := range [...]string{"gridColumns", "gridRows", "gridColumnsSizing", "gridRowsSizing"} {
		if !reflect.DeepEqual(rootFields[field], after[field]) {
			t.Fatalf("重排改写了 %s", field)
		}
	}

	exported := readNativeJSXTest(t, s, id.String()).JSX
	parsed, err := parseDesignJSX(exported)
	if err != nil {
		t.Fatal(err)
	}
	if parsed.props["grid"] != true || parsed.props["columns"] != "40px 1fr" || parsed.props["rows"] != "auto 1fr" ||
		parsed.children[0].props["colSpan"] != float64(2) || parsed.children[2].props["x"] != nil {
		t.Fatalf("网格 JSX 属性有误: %s", exported)
	}
	copied := renderDesignTest(t, s, exported)[0]
	s.doc, s.layout = reopenDesignTest(t, s.doc), nil
	assertNativeDesignGrid(t, s.doc, copied, want)
	if copiedJSX := readNativeJSXTest(t, s, copied.String()).JSX; copiedJSX != exported {
		t.Fatalf("重新导入改变了网格 JSX:\n%s\n%s", exported, copiedJSX)
	}
}

func TestNativeDesignGridNumericAxesAndRenderIntoGrid(t *testing.T) {
	s := newDesignTestSession(t, Native{})
	id := renderDesignTest(t, s, `<Frame grid columns={2} rows="repeat(2, 1fr)" w={110} h={110} gap={10} columnGap={22} rowGap={33}>
		<Rectangle colStart={2} rowStart={1} rowSpan={2} w="fill" h="fill" />
	</Frame>`)[0]
	children := `<Rectangle colSpan={1} w={20} h={18}/><Rectangle w={25} h={23}/>`
	args := jsontext.Value(fmt.Sprintf(`{"parent_id":%q,"jsx":%q}`, id.String(), children))
	if _, err := s.tool("render", args); err != nil {
		t.Fatal(err)
	}
	s.doc, s.layout = reopenDesignTest(t, s.doc), nil
	grid := assertNativeDesignGrid(t, s.doc, id, [][4]float32{{60, 0, 50, 110}, {0, 0, 20, 18}, {0, 60, 25, 23}})
	fields := readAuthoredFigJamFields(t, s.doc, grid.Children[0])
	if fields["gridRowSpan"] != uint32(2) {
		t.Fatalf("Kiwi 纵向跨度有误: %v", fields)
	}
	args = jsontext.Value(fmt.Sprintf(
		`{"replace_id":%q,"jsx":"<Rectangle col={1} row={2} w={40} h={24} />"}`, grid.Children[2].String(),
	))
	if _, err := s.tool("render", args); err != nil {
		t.Fatal(err)
	}
	assertNativeDesignGrid(t, s.doc, id, [][4]float32{{60, 0, 50, 110}, {0, 0, 20, 18}, {0, 60, 40, 24}})
}

func TestNativeDesignGridSpanContributesToSingleAutoTrack(t *testing.T) {
	s := newDesignTestSession(t, Native{})
	// 第三个轨道的起点表明跨列子项为 auto 列贡献了 50 像素。
	id := renderDesignTest(t, s, `<Frame grid columns="40px auto 1fr" rows={2} w={200} h={100} columnGap={10}>
		<Rectangle col={1} row={1} colSpan={2} w={100} h={20} />
		<Rectangle col={3} row={2} w="fill" h={10} />
	</Frame>`)[0]
	assertNativeDesignGrid(t, s.doc, id, [][4]float32{{0, 0, 100, 20}, {110, 50, 90, 10}})
}

func TestNativeDesignGridUnreproducibleVariantsAreAtomic(t *testing.T) {
	for _, tc := range []struct {
		name, jsx, want string
	}{
		{name: "adaptive repeat", jsx: `<Frame grid columns="repeat(auto-fit, 1fr)" rows={2}/>`, want: "unsupported grid track"},
		{name: "too many implicit tracks", jsx: `<Frame grid columns={2}><Rectangle col={1024} row={1} colSpan={2}/></Frame>`, want: "数量超出范围"},
		{name: "fractional index", jsx: `<Frame grid columns={2} rows={2}><Rectangle col={1.5}/></Frame>`, want: "colStart"},
		{name: "outside grid", jsx: `<Frame><Rectangle colStart={1}/></Frame>`, want: "requires a grid parent"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newDesignTestSession(t, Native{})
			before := slices.Clone(s.doc.Nodes())
			args := jsontext.Value(fmt.Sprintf(`{"jsx":%q}`, tc.jsx))
			if _, err := s.tool("render", args); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("render = %v, 期望 %q", err, tc.want)
			}
			if !slices.Equal(before, s.doc.Nodes()) {
				t.Fatal("失败的网格创建改写了文档")
			}
		})
	}
}

func assertNativeDesignGrid(t *testing.T, doc *figcodec.Document, id figcodec.ID, boxes [][4]float32) figcodec.Node {
	t.Helper()
	grid, ok := doc.Node(id)
	if !ok || grid.Kind != "FRAME" || grid.Stack.Direction != "GRID" || len(grid.Children) != len(boxes) {
		t.Fatalf("网格容器有误: %+v", grid)
	}
	if err := doc.CheckGridLayout(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	for i, child := range grid.Children {
		layer, _ := doc.Node(child)
		got := [4]float32{layer.Transform[2], layer.Transform[5], layer.Width, layer.Height}
		for axis, coordinate := range got {
			if layer.Kind != "RECTANGLE" || math.Abs(float64(coordinate-boxes[i][axis])) > 0.001 {
				t.Fatalf("网格子项 %d 为 %s %v，期望 %v", i, layer.Kind, got, boxes[i])
			}
		}
	}
	return grid
}

func assertDesignGridTrackFields(t *testing.T, fields map[string]any, key string, want []figcodec.GridTrack) []figcodec.ID {
	t.Helper()
	order, _ := fields[key].(map[string]any)
	sizing, _ := fields[key+"Sizing"].(map[string]any)
	positions, _ := order["entries"].([]any)
	sizes, _ := sizing["entries"].([]any)
	if len(positions) != len(want) || len(sizes) != len(want) {
		t.Fatalf("%s 轨道顺序或尺寸记录有误: %v / %v", key, positions, sizes)
	}
	ids := make([]figcodec.ID, len(want))
	var last string
	for i, track := range want {
		position := positions[i].(map[string]any)
		size := sizes[i].(map[string]any)
		id, ok := figcodec.ComponentPropertyID(position["id"])
		sizingID, hasID := figcodec.ComponentPropertyID(size["id"])
		index, ordered := position["position"].(string)
		if !ok || !hasID || id == (figcodec.ID{}) || id != sizingID || !ordered || index <= last {
			t.Fatalf("%s[%d] 的 GUID 或顺序键有误: %v / %v", key, i, position, size)
		}
		wantRule := map[string]any{"type": track.Sizing, "value": track.Value}
		wantMin := wantRule
		if track.IntrinsicMin {
			wantMin = map[string]any{"type": "HUG", "value": float32(0)}
		}
		rules := size["trackSize"].(map[string]any)
		if !reflect.DeepEqual(rules["minSizing"], wantMin) || !reflect.DeepEqual(rules["maxSizing"], wantRule) {
			t.Fatalf("%s[%d] 的 Kiwi 尺寸有误: %v", key, i, rules)
		}
		ids[i], last = id, index
	}
	return ids
}

func TestNativeDesignGridImplicitTracksReopenAndReflow(t *testing.T) {
	s := newDesignTestSession(t, Native{})
	id := renderDesignTest(t, s, `<Frame name="Grid" grid columns={2} w={310} columnGap={10} rowGap={8} p={4}>
	  <Rectangle name="First" w={30} h={20} /><Rectangle w={30} h={20} />
	  <Rectangle w={30} h={20} /><Rectangle w={30} h={20} /><Rectangle w={30} h={20} />
	</Frame>`)[0]
	s.doc, s.layout = reopenDesignTest(t, s.doc), nil
	boxes := [][4]float32{{4, 4, 30, 20}, {160, 4, 30, 20}, {4, 32, 30, 20}, {160, 32, 30, 20}, {4, 60, 30, 20}}
	grid := assertNativeDesignGrid(t, s.doc, id, boxes)
	fields := readAuthoredFigJamFields(t, s.doc, id)
	if grid.Height != 84 || fields["stackCounterSizing"] != "RESIZE_TO_FIT" {
		t.Fatalf("内容高度 = %g，保存规则 = %v", grid.Height, fields["stackCounterSizing"])
	}
	assertDesignGridTrackFields(t, fields, "gridRows", []figcodec.GridTrack{
		{Sizing: "HUG"}, {Sizing: "HUG"}, {Sizing: "HUG"},
	})
	if err := s.doc.Resize(t.Context(), grid.Children[0], figcodec.GeometryChange{Height: new(float32(40))}, false, nil); err != nil {
		t.Fatal(err)
	}
	s.doc, s.layout = reopenDesignTest(t, s.doc), nil
	boxes = [][4]float32{{4, 4, 30, 40}, {160, 4, 30, 20}, {4, 52, 30, 20}, {160, 52, 30, 20}, {4, 80, 30, 20}}
	if grid = assertNativeDesignGrid(t, s.doc, id, boxes); grid.Height != 104 {
		t.Fatalf("编辑后的内容高度为 %g", grid.Height)
	}
	after := readAuthoredFigJamFields(t, s.doc, id)
	if !reflect.DeepEqual(fields["gridRows"], after["gridRows"]) {
		t.Fatal("内容高度重排改写了行 GUID")
	}
	exported := readNativeJSXTest(t, s, id.String()).JSX
	if !strings.Contains(exported, `rows="auto auto auto"`) || !strings.Contains(exported, `h="hug"`) {
		t.Fatalf("隐式行没有以原生轨道导出: %s", exported)
	}
	copyID := renderDesignTest(t, s, exported)[0]
	s.doc, s.layout = reopenDesignTest(t, s.doc), nil
	if copy := assertNativeDesignGrid(t, s.doc, copyID, boxes); copy.Height != grid.Height {
		t.Fatalf("重新导入后的内容高度为 %g", copy.Height)
	}
}

func TestNativeDesignGridExtendedPlacementAndSizing(t *testing.T) {
	flex := figcodec.GridTrack{Sizing: "FLEX", Value: 1, IntrinsicMin: true}
	auto := figcodec.GridTrack{Sizing: "HUG"}
	for _, tc := range []struct {
		name, jsx     string
		width, height float32
		columns, rows []figcodec.GridTrack
		boxes         [][4]float32
	}{
		{
			name: "超出模板的列锚点",
			jsx: `<Frame grid columns={2} rows={3} w={310} h={190} columnGap={10} rowGap={8} p={4}>
			  <Rectangle col={4} row={2} w={38} h={22} />
			  <Rectangle w={30} h={20} /><Rectangle w={30} h={20} /><Rectangle w={30} h={20} />
			  <Rectangle w={30} h={20} /><Rectangle w={30} h={20} />
			</Frame>`,
			width: 310, height: 190,
			columns: []figcodec.GridTrack{flex, flex, auto, auto},
			boxes: [][4]float32{{268, 67.33333, 38, 22}, {4, 4, 30, 20}, {116, 4, 30, 20},
				{228, 4, 30, 20}, {268, 4, 30, 20}, {4, 67.33333, 30, 20}},
		},
		{
			name: "隐式列和额外行",
			jsx: `<Frame grid rows={1} w={310} h={190} columnGap={10} rowGap={8} p={4}>
			  <Rectangle w={30} h={20} /><Rectangle w={30} h={20} /><Rectangle w={30} h={20} />
			</Frame>`,
			width: 310, height: 190,
			columns: []figcodec.GridTrack{auto}, rows: []figcodec.GridTrack{flex, auto, auto},
			boxes: [][4]float32{{4, 4, 30, 20}, {4, 138, 30, 20}, {4, 166, 30, 20}},
		},
		{
			name: "单轴起点保存前置隐式轨道",
			jsx: `<Frame grid columns={2} rows={2} w={310} h={190} columnGap={10} rowGap={8} p={4}>
			  <Rectangle row={1} w={30} h={20} /><Rectangle row={1} w={30} h={20} />
			  <Rectangle row={1} w={30} h={20} /><Rectangle w={30} h={20} />
			</Frame>`,
			width: 310, height: 190,
			columns: []figcodec.GridTrack{auto, flex, flex},
			boxes:   [][4]float32{{4, 4, 30, 20}, {4, 4, 30, 20}, {4, 4, 30, 20}, {44, 4, 30, 20}},
		},
		{
			name: "份额和小于一时保留未分配空间",
			jsx: `<Frame grid columns="0.25fr 0.25fr" rows={1} w={310} h={190} columnGap={10} rowGap={8} p={4}>
			  <Rectangle w="fill" h={20} /><Rectangle w="fill" h={20} />
			</Frame>`,
			width: 310, height: 190,
			columns: []figcodec.GridTrack{
				{Sizing: "FLEX", Value: 0.25, IntrinsicMin: true}, {Sizing: "FLEX", Value: 0.25, IntrinsicMin: true},
			},
			boxes: [][4]float32{{4, 4, 73, 20}, {87, 4, 73, 20}},
		},
		{
			name: "重叠锚点保留自动放置",
			jsx: `<Frame grid columns={2} rows={2} w={310} h={190} columnGap={10} rowGap={8} p={4}>
			  <Rectangle col={1} row={1} w={30} h={20} /><Rectangle col={1} row={1} w={70} h={35} />
			  <Rectangle w={30} h={20} /><Rectangle w={30} h={20} />
			</Frame>`,
			width: 310, height: 190,
			columns: []figcodec.GridTrack{flex, flex},
			boxes:   [][4]float32{{4, 4, 30, 20}, {4, 4, 70, 35}, {160, 4, 30, 20}, {4, 99, 30, 20}},
		},
		{
			name: "跨两个内容轨道和单轨贡献",
			jsx: `<Frame grid columns="auto auto 1fr" rows={3} w={310} h={190} columnGap={10} rowGap={8} p={4}>
			  <Rectangle col={1} row={1} colSpan={2} w={100} h={20} />
			  <Rectangle col={2} row={2} w={20} h={20} /><Rectangle col={3} row={2} w={20} h={20} />
			</Frame>`,
			width: 310, height: 190,
			columns: []figcodec.GridTrack{auto, auto, flex},
			boxes:   [][4]float32{{4, 4, 100, 20}, {84, 67.33333, 20, 20}, {114, 67.33333, 20, 20}},
		},
		{
			name: "跨内容轨道和份额轨道溢出",
			jsx: `<Frame grid columns="auto 1fr 50px" rows={2} w={310} h={190} columnGap={10} rowGap={8} p={4}>
			  <Rectangle col={1} row={1} colSpan={2} w={400} h={20} />
			  <Rectangle col={2} row={2} w="fill" h={20} /><Rectangle col={3} row={2} w={30} h={20} />
			</Frame>`,
			width: 310, height: 190,
			columns: []figcodec.GridTrack{auto, flex, {Sizing: "FIXED", Value: 50}},
			boxes:   [][4]float32{{4, 4, 400, 20}, {14, 99, 390, 20}, {414, 99, 30, 20}},
		},
		{
			name: "minmax 使用生效上限",
			jsx: `<Frame grid columns="minmax(140px, 60px) minmax(180px, 1fr) minmax(140px, auto)"
			   rows="repeat(2, 32px)" w={310} h={190} columnGap={10} rowGap={8} p={4}>
			  <Rectangle w={30} h={20}/><Rectangle w={30} h={20}/><Rectangle w={30} h={20}/>
			</Frame>`,
			width: 310, height: 190,
			columns: []figcodec.GridTrack{{Sizing: "FIXED", Value: 60}, flex, auto},
			rows:    []figcodec.GridTrack{{Sizing: "FIXED", Value: 32}, {Sizing: "FIXED", Value: 32}},
			boxes:   [][4]float32{{4, 4, 30, 20}, {74, 4, 30, 20}, {276, 4, 30, 20}},
		},
		{
			name: "内容轨道填充取固定兄弟尺寸",
			jsx: `<Frame grid columns="auto 1fr" rows={2} w={310} h={190} columnGap={10} rowGap={8} p={4}>
			  <Rectangle w="fill" h={20} /><Rectangle col={1} row={2} w={65} h={20} /><Rectangle w={30} h={20} />
			</Frame>`,
			width: 310, height: 190, columns: []figcodec.GridTrack{auto, flex},
			boxes: [][4]float32{{4, 4, 65, 20}, {4, 99, 65, 20}, {79, 4, 30, 20}},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newDesignTestSession(t, Native{})
			id := renderDesignTest(t, s, tc.jsx)[0]
			s.doc, s.layout = reopenDesignTest(t, s.doc), nil
			grid := assertNativeDesignGrid(t, s.doc, id, tc.boxes)
			if grid.Width != tc.width || grid.Height != tc.height {
				t.Fatalf("容器尺寸为 %g × %g", grid.Width, grid.Height)
			}
			fields := readAuthoredFigJamFields(t, s.doc, id)
			assertDesignGridTrackFields(t, fields, "gridColumns", tc.columns)
			if tc.rows != nil {
				assertDesignGridTrackFields(t, fields, "gridRows", tc.rows)
			}
			exported := readNativeJSXTest(t, s, id.String()).JSX
			copyID := renderDesignTest(t, s, exported)[0]
			s.doc, s.layout = reopenDesignTest(t, s.doc), nil
			copied := assertNativeDesignGrid(t, s.doc, copyID, tc.boxes)
			if copied.Width != tc.width || copied.Height != tc.height {
				t.Fatalf("重新导入后的容器尺寸为 %g × %g", copied.Width, copied.Height)
			}
			layout, items, err := s.doc.GridRecords(t.Context(), id)
			if err != nil {
				t.Fatal(err)
			}
			copiedLayout, copiedItems, err := s.doc.GridRecords(t.Context(), copyID)
			if err != nil || !reflect.DeepEqual(layout, copiedLayout) {
				t.Fatalf("轨道记录重新导入为 %+v: %v", copiedLayout, err)
			}
			for i, childID := range grid.Children {
				if items[childID] != copiedItems[copied.Children[i]] {
					t.Fatalf("子项 %d 的锚点或填充规则在重新导入后变化", i)
				}
			}
		})
	}
}

func TestNativeDesignGridHeightFillReopensAndResizes(t *testing.T) {
	s := newDesignTestSession(t, Native{})
	id := renderDesignTest(t, s, `<Frame grid columns={2} rows={2} w={310} h={190} columnGap={10} rowGap={8} p={4}>
	  <Rectangle col={2} row={1} w={31} h="fill" /><Rectangle w={32} h="fill" /><Rectangle w="fill" h="fill" />
	</Frame>`)[0]
	s.doc, s.layout = reopenDesignTest(t, s.doc), nil
	grid := assertNativeDesignGrid(t, s.doc, id, [][4]float32{{160, 4, 31, 87}, {4, 4, 32, 87}, {4, 99, 146, 87}})
	for _, childID := range grid.Children[:2] {
		fields := readAuthoredFigJamFields(t, s.doc, childID)
		if fields["stackChildPrimaryGrow"] != float32(0) || fields["stackChildAlignSelf"] != "STRETCH" {
			t.Fatalf("仅填充高度的 Kiwi 字段为 %v", fields)
		}
	}
	if err := s.doc.Resize(t.Context(), id, figcodec.GeometryChange{Width: new(float32(370)), Height: new(float32(250))}, false, nil); err != nil {
		t.Fatal(err)
	}
	s.doc, s.layout = reopenDesignTest(t, s.doc), nil
	want := [][4]float32{{190, 4, 31, 117}, {4, 4, 32, 117}, {4, 129, 176, 117}}
	assertNativeDesignGrid(t, s.doc, id, want)
	exported := readNativeJSXTest(t, s, id.String()).JSX
	if strings.Count(exported, `h="fill"`) != 3 || strings.Count(exported, `w="fill"`) != 1 {
		t.Fatalf("跨轴填充导出有误: %s", exported)
	}
	copied := renderDesignTest(t, s, exported)[0]
	s.doc, s.layout = reopenDesignTest(t, s.doc), nil
	assertNativeDesignGrid(t, s.doc, copied, want)
}
