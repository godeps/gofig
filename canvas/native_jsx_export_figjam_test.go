package canvas

import (
	"bytes"
	"encoding/base64"
	"math"
	"os"
	"reflect"
	"slices"
	"testing"

	figcodec "github.com/godeps/gofig/codec"
)

func TestNativeGetJSXFigJamClipboard(t *testing.T) {
	html, err := os.ReadFile("../testdata/fixtures/clipboard/figjam-connectors.html")
	if err != nil {
		t.Fatal(err)
	}
	_, payload, start := bytes.Cut(html, []byte("(figma)"))
	payload, _, end := bytes.Cut(payload, []byte("(/figma)"))
	if !start || !end {
		t.Fatal("剪贴板缺少 FIG 数据")
	}
	raw, err := base64.StdEncoding.DecodeString(string(payload))
	if err != nil {
		t.Fatal(err)
	}
	archive, err := figcodec.OpenArchive(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		t.Fatal(err)
	}
	source, err := figcodec.OpenDocument(t.Context(), archive)
	if err != nil {
		t.Fatal(err)
	}

	// 来自 FigJam 剪贴板的节点，而非用 Go 模板生成的记录。
	for _, test := range []struct {
		id, name, tag, kind string
		props               map[string]any
	}{
		{"2:71", "c-A", "Sticky", "STICKY", map[string]any{
			"y": 3000.0, "color": "#AFBCCF", "author": "Danila Poyarkov",
		}},
		{"2:79", "c-shape", "Shape", "SHAPE_WITH_TEXT", map[string]any{
			"y": 3700.0, "kind": "ellipse", "bg": "#ffffff", "stroke": "#757575",
			"strokeWidth": 4.0, "strokeAlign": "center", "strokeCap": "round",
		}},
		{"2:86", "c-straight-magnets", "Connector", "CONNECTOR", map[string]any{
			"line": "straight", "startCap": "round", "endCap": "arrow_equilateral", "dashPattern": []any{10.0, 6.0},
		}},
		{"2:90", "c-curved-free", "Connector", "CONNECTOR", map[string]any{
			"line": "curved", "startCap": "round", "from": map[string]any{"x": 1046.0, "y": 3720.0},
			"to": map[string]any{"x": 1200.0, "y": 3000.0},
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			id, err := figcodec.ParseID(test.id)
			if err != nil {
				t.Fatal(err)
			}
			node, found := source.Node(id)
			if !found {
				t.Fatalf("缺少剪贴板图层 %s", id)
			}
			parent, _ := source.Node(node.Parent)
			parentFields := readAuthoredFigJamFields(t, source, parent.ID)
			page := parent
			for page.HasParent && page.Kind != "CANVAS" {
				page, _ = source.Node(page.Parent)
			}
			read := nativeSession{ctx: t.Context(), doc: source, page: page.ID}
			got := readNativeJSXTest(t, &read, test.id)
			element, err := parseDesignJSX(got.JSX)
			if err != nil || got.Truncated || element.tag != test.tag || element.props["name"] != test.name {
				t.Fatalf("剪贴板 JSX %s: %s (%v)", test.id, got.JSX, err)
			}
			for key, want := range test.props {
				if !reflect.DeepEqual(element.props[key], want) {
					t.Errorf("%s = %v，期望 %v (%s)", key, element.props[key], want, got.JSX)
				}
			}

			if test.id == "2:86" {
				points, err := source.LiveConnectorEnds(t.Context(), id)
				if err != nil {
					t.Fatal(err)
				}
				for i, key := range [...]string{"from", "to"} {
					if !reflect.DeepEqual(element.props[key], figJamJSXPoint(points[i])) ||
						element.props[key+"Side"] != nil || points[i].Y < 3200 {
						t.Fatalf("连接线应使用父层中的原生中心线端点: %s (%v)", got.JSX, points)
					}
				}
			}
			dest := figJamTestSession(t)
			copyID := renderNativeJSXTest(t, &dest, got.JSX)
			dest.doc, dest.layout = writeReopenNativeJSXTest(t, dest.doc), nil
			copy := assertFigJamJSXLayer(t, dest.doc, copyID, test.kind, test.name)
			if copy.Parent != dest.page {
				t.Fatalf("重新导入的父节点为 %s", copy.Parent)
			}
			again := readNativeJSXTest(t, &dest, copyID)
			if test.id == "2:86" {
				// 从双精度中心线写回 FIG 的自由端时，记录坐标为 float32。
				for _, key := range [...]string{"from", "to"} {
					first := element.props[key].(map[string]any)
					element.props[key] = map[string]any{
						"x": float64(float32(first["x"].(float64))), "y": float64(float32(first["y"].(float64))),
					}
				}
			}
			roundTrip, err := parseDesignJSX(again.JSX)
			if err != nil || !reflect.DeepEqual(roundTrip, element) {
				t.Fatalf("重开后 JSX 变化: %s -> %s (%v)", got.JSX, again.JSX, err)
			}

			after, _ := source.Node(parent.ID)
			if !reflect.DeepEqual(parent, after) ||
				!reflect.DeepEqual(parentFields, readAuthoredFigJamFields(t, source, parent.ID)) {
				t.Fatalf("共享源父节点 %s 变化", parent.ID)
			}
		})
	}
}

func TestNativeGetJSXFigJamAuthoredGroup(t *testing.T) {
	s := figJamTestSession(t)
	groupID := renderNativeJSXTest(t, &s, `<Group name="Board group" x={50} y={70} w={640} h={380}>
		<Sticky name="Note" x={10} y={20} color="yellow" author="Ada" authorVisible={false} wide scale={1.5} textSize="medium" typeface="technical">A<Span weight={700}>😀</Span> note</Sticky>
		<Shape name="Choice" x={680} y={40} w={180} h={120} kind="diamond" bg="#336699" stroke="#ffffff" strokeWidth={2} truncate><Span italic>Go</Span></Shape>
		<Connector name="Named" from="Note" fromSide="right" to="Choice" toSide="left" line="curved" startCap="round" endCap="triangle_filled" stroke="#ff0000" strokeWidth={3} dashPattern={[6,2]}><Span color="#00ff00">Next</Span></Connector>
		<Connector name="Mixed" from="Choice" fromSide="bottom" to={{x:810,y:300}}/>
	</Group>`)
	s.doc, s.layout = writeReopenNativeJSXTest(t, s.doc), nil
	group := assertFigJamJSXLayer(t, s.doc, groupID, "GROUP", "Board group")
	sourceFields := readAuthoredFigJamFields(t, s.doc, group.ID)
	named := group.Children[2]
	mixed := group.Children[3]
	leaf := readNativeJSXTest(t, &s, named.String())
	element, err := parseDesignJSX(leaf.JSX)
	if err != nil {
		t.Fatal(err)
	}
	route, err := s.doc.LiveConnectorEnds(t.Context(), named)
	if err != nil || route[0].X <= 634 || route[1].X >= 680 || route[0].Y != 200 || route[1].Y != 100 {
		t.Fatalf("Go 中心线未跟随命名图层: %v (%v)", route, err)
	}
	if !reflect.DeepEqual(element.props["from"], figJamJSXPoint(route[0])) ||
		!reflect.DeepEqual(element.props["to"], figJamJSXPoint(route[1])) ||
		element.props["fromSide"] != nil || element.props["toSide"] != nil {
		t.Fatalf("单独导出的连接线错误地引用外部图层: %s", leaf.JSX)
	}

	export := readNativeJSXTest(t, &s, groupID)
	tree, err := parseDesignJSX(export.JSX)
	if err != nil || len(tree.children) != 4 {
		t.Fatalf("编组 JSX %s (%v)", export.JSX, err)
	}
	for _, check := range []struct {
		props map[string]any
		want  map[string]any
	}{
		{tree.children[2].props, map[string]any{
			"from": "Note", "fromSide": "right", "to": "Choice", "toSide": "left",
			"line": "curved", "startCap": "round", "endCap": "triangle_filled",
			"stroke": "#FF0000", "strokeWidth": 3.0, "dashPattern": []any{6.0, 2.0},
		}},
		{tree.children[3].props, map[string]any{"from": "Choice", "fromSide": "bottom", "to": map[string]any{"x": 810.0, "y": 300.0}}},
	} {
		for key, value := range check.want {
			if !reflect.DeepEqual(check.props[key], value) {
				t.Errorf("%s 的值是 %v，期望 %v", key, check.props[key], value)
			}
		}
	}
	copyID := renderNativeJSXTest(t, &s, export.JSX)
	leafID := renderNativeJSXTest(t, &s, leaf.JSX)
	s.doc, s.layout = writeReopenNativeJSXTest(t, s.doc), nil
	copy := assertFigJamJSXLayer(t, s.doc, copyID, "GROUP", group.Name)
	for i, want := range [...]struct{ kind, name, label string }{
		{"STICKY", "Note", "A😀 note"},
		{"SHAPE_WITH_TEXT", "Choice", "Go"},
		{"CONNECTOR", "Named", "Next"},
		{"CONNECTOR", "Mixed", ""},
	} {
		id := copy.Children[i]
		node := assertFigJamJSXLayer(t, s.doc, id.String(), want.kind, want.name)
		if node.Parent != copy.ID {
			t.Fatalf("新图层 %s 的父级 %s", id, node.Parent)
		}
		before, err := s.doc.GeneratedFrame(t.Context(), group.Children[i])
		if err != nil {
			t.Fatal(err)
		}
		after, err := s.doc.GeneratedFrame(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		label, _ := after.Slots[1].Authored["textData"].(map[string]any)
		if label["characters"] != want.label || !reflect.DeepEqual(before.Slots, after.Slots) {
			t.Fatalf("重开后生成槽（含正文和富文本样式）变化: %v -> %v", before.Slots, after.Slots)
		}
	}
	fields := readAuthoredFigJamFields(t, s.doc, copy.Children[2])
	checkFigJamTestEndpoint(t, fields["connectorStart"], copy.Children[0], "RIGHT", 0, 0)
	checkFigJamTestEndpoint(t, fields["connectorEnd"], copy.Children[1], "LEFT", 0, 0)
	fields = readAuthoredFigJamFields(t, s.doc, copy.Children[3])
	checkFigJamTestEndpoint(t, fields["connectorStart"], copy.Children[1], "BOTTOM", 0, 0)
	free := figcodec.ID{Session: math.MaxUint32, Local: math.MaxUint32}
	checkFigJamTestEndpoint(t, fields["connectorEnd"], free, "NONE", 810, 300)
	leafCopy := assertFigJamJSXLayer(t, s.doc, leafID, "CONNECTOR", "Named")
	fields = readAuthoredFigJamFields(t, s.doc, leafCopy.ID)
	checkFigJamTestEndpoint(t, fields["connectorStart"], free, "NONE", float32(route[0].X), float32(route[0].Y))
	checkFigJamTestEndpoint(t, fields["connectorEnd"], free, "NONE", float32(route[1].X), float32(route[1].Y))

	after, _ := s.doc.Node(group.ID)
	if !slices.Equal(after.Children, group.Children) ||
		!reflect.DeepEqual(sourceFields, readAuthoredFigJamFields(t, s.doc, group.ID)) {
		t.Fatal("重新导入改写了共享源组")
	}
	fields = readAuthoredFigJamFields(t, s.doc, named)
	checkFigJamTestEndpoint(t, fields["connectorStart"], group.Children[0], "RIGHT", 0, 0)
	checkFigJamTestEndpoint(t, fields["connectorEnd"], group.Children[1], "LEFT", 0, 0)
	fields = readAuthoredFigJamFields(t, s.doc, mixed)
	checkFigJamTestEndpoint(t, fields["connectorStart"], group.Children[1], "BOTTOM", 0, 0)
}

func assertFigJamJSXLayer(t *testing.T, doc *figcodec.Document, id, kind, name string) figcodec.Node {
	t.Helper()
	guid, err := figcodec.ParseID(id)
	if err != nil {
		t.Fatal(err)
	}
	node, found := doc.Node(guid)
	if !found || node.Kind != kind || node.Name != name || kind != "GROUP" && len(node.Children) != 0 {
		t.Fatalf("FIG 图层 %s 期望为 %s %q，实际 %s %q (%v)", id, kind, name, node.Kind, node.Name, node.Children)
	}
	return node
}

func figJamJSXPoint(point figcodec.VectorPoint) map[string]any {
	return map[string]any{"x": point.X, "y": point.Y}
}
