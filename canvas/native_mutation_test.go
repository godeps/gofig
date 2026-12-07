package canvas

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"math"
	"os"
	"slices"
	"testing"

	figcodec "github.com/godeps/gofig/codec"
)

func openMutationSource(t *testing.T) *nativeSession {
	t.Helper()
	data, err := os.ReadFile("../testdata/fixtures/gold-preview.fig")
	if err != nil {
		t.Fatal(err)
	}
	doc := openMutationFIG(t, data)
	page := figcodec.ID{Local: 1}
	root := figcodec.ID{Session: 1, Local: 3461}
	if !doc.Within(page, root) {
		t.Fatal("原稿中的封面图层不在预期页面")
	}
	return &nativeSession{
		ctx: t.Context(), doc: doc, page: page,
		spec: Spec{SelectionIDs: []string{root.String()}}, selection: []figcodec.ID{root},
	}
}

func openMutationFIG(t *testing.T, data []byte) *figcodec.Document {
	t.Helper()
	archive, err := figcodec.OpenArchive(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	doc, err := figcodec.OpenDocument(t.Context(), archive)
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

func writeMutationFIG(t *testing.T, s *nativeSession) []byte {
	t.Helper()
	var saved bytes.Buffer
	if err := s.doc.Write(t.Context(), &saved); err != nil {
		t.Fatal(err)
	}
	return saved.Bytes()
}

func runMutation(t *testing.T, s *nativeSession, name, args string) map[string]any {
	t.Helper()
	reply, err := s.tool(name, jsontext.Value(args))
	if err != nil || reply.Error != "" {
		t.Fatalf("%s %s: %v %s", name, args, err, reply.Error)
	}
	var result map[string]any
	if err := json.Unmarshal([]byte(reply.Text), &result); err != nil {
		t.Fatalf("%s 返回 %q: %v", name, reply.Text, err)
	}
	return result
}

func rejectMutation(t *testing.T, s *nativeSession, name, args string) {
	t.Helper()
	before, revision := writeMutationFIG(t, s), s.revision
	selection := slices.Clone(s.selection)
	if _, err := s.tool(name, jsontext.Value(args)); err == nil {
		t.Fatalf("%s 接受了无效参数 %s", name, args)
	}
	if s.revision != revision || !slices.Equal(selection, s.selection) || !bytes.Equal(before, writeMutationFIG(t, s)) {
		t.Fatalf("%s 拒绝操作后修改了文档、选区或修订号", name)
	}
}

func mutationLayer(t *testing.T, s *nativeSession, parent figcodec.ID, kind, name string, bounds figcodec.Bounds) figcodec.ID {
	t.Helper()
	layer := figcodec.LayerSpec{Parent: parent, Kind: kind, Name: name, Bounds: bounds}
	if kind == "TEXT" {
		layer.Text, layer.FontFamily, layer.FontStyle, layer.FontSize = "Before", "Inter", "Regular", 14
	}
	id, err := s.doc.AddLayer(t.Context(), layer)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestNativeMutationTypographyAndPaintRoundTrip(t *testing.T) {
	s := openMutationSource(t)
	root := s.selection[0]
	original, _ := s.doc.Node(root)
	id := mutationLayer(t, s, root, "TEXT", "Before", figcodec.Bounds{Width: 160, Height: 40})
	args := func(fields string) string { return fmt.Sprintf(`{"id":%q,%s}`, id.String(), fields) }
	rejectMutation(t, s, "update_node", args(`"name":"should roll back","x":51,"text":"also rolls back","font_weight":910`))
	rejectMutation(t, s, "update_node", args(`"name":"should roll back","color":"invalid paint"`))
	rejectMutation(t, s, "set_text_properties", args(`"align_horizontal":"RIGHT","direction":"invalid"`))
	rejectMutation(t, s, "set_text", args(`"text":"# Heading","markdown":"not a boolean"`))
	reply := runMutation(t, s, "update_node", args(`"name":"Edited text","x":" 12.5 ","y":"0x10","width":"140","height":48,"opacity":"0.75","text":"New 😀","text_direction":"RTL","font_size":"22","font_weight":"700","color":"rgba(25, 80, 240, 0.5)"`))
	if reply["name"] != "Edited text" || reply["x"] != 12.5 || reply["id"] != id.String() {
		t.Fatalf("编辑返回了错误图层: %+v", reply)
	}
	var names []string
	for _, name := range reply["updated"].([]any) {
		names = append(names, name.(string))
	}
	wantNames := []string{"x", "y", "size", "opacity", "name", "text", "textDirection", "fontSize", "fontWeight", "color"}
	if !slices.Equal(names, wantNames) {
		t.Fatalf("更新字段 %v，期望 %v", names, wantNames)
	}
	runMutation(t, s, "set_text", args(`"text":"Final 😀","markdown":false`))
	runMutation(t, s, "set_text_properties", args(`"align_horizontal":"CENTER","align_vertical":"BOTTOM","auto_resize":"TRUNCATE","direction":"LTR","text_decoration":"UNDERLINE","text_case":"UPPER"`))

	saved := openMutationFIG(t, writeMutationFIG(t, s))
	text, _ := saved.Node(id)
	if text.Name != "Edited text" || text.Text != "Final 😀" || text.FontSize != 22 || text.FontStyle != "Bold" ||
		text.Width != 140 || text.Height != 48 || text.Transform[2] != 12.5 || text.Transform[5] != 16 || text.Opacity != .75 {
		t.Fatalf("重开 FIG 后文字内容、字体或几何值不符: %+v", text)
	}
	if text.TextFormat != (figcodec.TextFormat{
		Horizontal: "CENTER", Vertical: "BOTTOM", AutoResize: "NONE", Direction: "LTR",
		Decoration: "UNDERLINE", Case: "UPPER", Truncate: true,
	}) {
		t.Fatalf("重开 FIG 后文字排版不符: %+v", text.TextFormat)
	}
	fills, err := saved.Fills(t.Context(), id)
	wantColor := figcodec.Color{R: 25.0 / 255, G: 80.0 / 255, B: 240.0 / 255, A: 1}
	if err != nil || len(fills) != 1 || fills[0].Color != wantColor || fills[0].Opacity != .5 {
		t.Fatalf("重开 FIG 后文字颜料不符: %+v %v", fills, err)
	}
	parent, _ := saved.Node(root)
	if parent.Transform != original.Transform || !slices.Equal(parent.Children[:len(original.Children)], original.Children) {
		t.Fatal("封面图层或现有子项被意外改动")
	}
}

func TestNativeMutationPaintVariantsRoundTrip(t *testing.T) {
	s := openMutationSource(t)
	id := mutationLayer(t, s, s.selection[0], "RECTANGLE", "Paint", figcodec.Bounds{Width: 120, Height: 80})
	call := func(name, fields string) map[string]any {
		t.Helper()
		return runMutation(t, s, name, fmt.Sprintf(`{"id":%q,%s}`, id.String(), fields))
	}
	for _, tc := range []struct {
		direction string
		matrix    [6]float32
	}{
		{"top-bottom", [6]float32{0, 1, 0, -1, 0, 1}},
		{"bottom-top", [6]float32{0, -1, 1, 1, 0, 0}},
		{"left-right", [6]float32{1, 0, 0, 0, 1, 0}},
		{"right-left", [6]float32{-1, 0, 1, 0, -1, 1}},
	} {
		call("set_fill", fmt.Sprintf(`"color":"hsl(240deg 100%% 50%% / 40%%)","color_end":"#F008","gradient":%q`, tc.direction))
		saved := openMutationFIG(t, writeMutationFIG(t, s))
		fills, err := saved.Fills(t.Context(), id)
		if err != nil || len(fills) != 1 || fills[0].Kind != "GRADIENT_LINEAR" || fills[0].Gradient == nil || fills[0].Gradient.Transform != tc.matrix ||
			len(fills[0].Gradient.Stops) != 2 || fills[0].Gradient.Stops[0].Color != (figcodec.Color{B: 1, A: .4}) ||
			fills[0].Gradient.Stops[1].Color != (figcodec.Color{R: 1, A: 8.0 / 15}) {
			t.Fatalf("%s 渐变不符: %+v %v", tc.direction, fills, err)
		}
	}
	rejectMutation(t, s, "set_fill", fmt.Sprintf(`{"id":%q,"color":"red","color_end":"invalid"}`, id.String()))
	call("set_fill", `"color":" #AABBCC00 "`)
	call("set_stroke", `"color":"rebeccapurple","weight":"4","align":"OUTSIDE","cap":"ROUND","join":"BEVEL","side_weights":[2,3,4,5],"dash_pattern":[5,2]`)
	rejectMutation(t, s, "set_stroke", fmt.Sprintf(`{"id":%q,"color":"red","weight":"7","side_weights":[2,3,4,5],"independent":false}`, id.String()))
	reply := call("set_stroke", `"color":"rgb(255 255 0 / 30%)","dash_pattern":[]`)
	if reply["weight"] != float64(4) || reply["independent"] != true {
		t.Fatalf("重新着色没有保留描边尺寸: %+v", reply)
	}
	saved := openMutationFIG(t, writeMutationFIG(t, s))
	fills, err := saved.Fills(t.Context(), id)
	if err != nil || len(fills) != 1 || fills[0].Color != (figcodec.Color{A: 1}) || fills[0].Opacity != 0 {
		t.Fatalf("显式透明填充未存为零颜料不透明度: %+v %v", fills, err)
	}
	strokes, err := saved.Strokes(t.Context(), id)
	if err != nil || len(strokes) != 1 || strokes[0].Color != (figcodec.Color{R: 1, G: 1, A: 1}) ||
		math.Abs(float64(strokes[0].Opacity)-.3) > 1e-6 {
		t.Fatalf("描边颜料不符: %+v %v", strokes, err)
	}
	node, _ := saved.Node(id)
	if node.StrokeWeight != 4 || node.StrokeAlign != "OUTSIDE" || node.StrokeJoin != "BEVEL" || !node.IndependentStrokeWeights {
		t.Fatalf("重开后描边几何不符: %+v", node)
	}
}

func TestNativeMutationSelectedStructureRoundTrip(t *testing.T) {
	s := openMutationSource(t)
	root := s.selection[0]
	left := mutationLayer(t, s, root, "FRAME", "Left", figcodec.Bounds{X: 200, Y: 100, Width: 200, Height: 150})
	right := mutationLayer(t, s, root, "FRAME", "Right", figcodec.Bounds{X: 400, Y: 200, Width: 200, Height: 150})
	layer := mutationLayer(t, s, left, "RECTANGLE", "Move", figcodec.Bounds{X: 5, Y: 8, Width: 70, Height: 50})
	sibling := mutationLayer(t, s, right, "RECTANGLE", "Stay", figcodec.Bounds{Width: 20, Height: 20})
	move := func(id, parent figcodec.ID) string {
		return fmt.Sprintf(`{"id":%q,"parent_id":%q}`, id.String(), parent.String())
	}
	rejectMutation(t, s, "reparent_node", move(layer, s.page))
	rejectMutation(t, s, "reparent_node", move(left, layer))
	rejectMutation(t, s, "delete_node", fmt.Sprintf(`{"id":%q,"parent_id":""}`, layer.String()))
	rejectMutation(t, s, "update_node", `{"id":"1:77","name":"outside"}`)
	runMutation(t, s, "reparent_node", move(layer, right))
	runMutation(t, s, "delete_node", fmt.Sprintf(`{"id":%q}`, left.String()))
	saved := openMutationFIG(t, writeMutationFIG(t, s))
	moved, found := saved.Node(layer)
	parent, _ := saved.Node(right)
	if !found || moved.Parent != right || moved.Transform[2] != 5 || moved.Transform[5] != 8 ||
		!slices.Equal(parent.Children, []figcodec.ID{sibling, layer}) {
		t.Fatalf("重挂载应保留局部变换并追加至末尾: %+v / %v", moved, parent.Children)
	}
	if _, found := saved.Node(left); found {
		t.Fatal("重开后仍包含被删除的图层")
	}
}
