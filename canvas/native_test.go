package canvas

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"math"
	"os"
	"testing"

	figcodec "github.com/godeps/gofig/codec"
)

func TestPreviewRoundsPixelExtentsWithoutStretchingScene(t *testing.T) {
	for _, tc := range []struct {
		width, height        float32
		edge, pixelW, pixelH int
		scale                float64
	}{
		{1270, 760, 1024, 1024, 613, 1024.0 / 1270},
		{7.2, 12.3, 40, 7, 12, 1},
		{.1, 100, 5, 1, 5, .05},
	} {
		bounds := figcodec.Bounds{X: -1.75, Y: 8.5, Width: tc.width, Height: tc.height}
		view := previewViewport(bounds, tc.edge)
		xScale, yScale := float64(view.Width)/float64(view.Bounds.Width), float64(view.Height)/float64(view.Bounds.Height)
		if view.Width != tc.pixelW || view.Height != tc.pixelH || view.Bounds.X != bounds.X || view.Bounds.Y != bounds.Y ||
			math.Abs(xScale-tc.scale) > 1e-6 || math.Abs(yScale-tc.scale) > 1e-6 {
			t.Errorf("%gx%g -> %+v, scales %g, %g", tc.width, tc.height, view, xScale, yScale)
		}
	}
}

func TestNativeUpdatesAndReopensGoldSourceCorners(t *testing.T) {
	ctx := t.Context()
	source, err := os.ReadFile("../testdata/fixtures/gold-preview.fig")
	if err != nil {
		t.Fatal(err)
	}
	open := func(data []byte) *figcodec.Document {
		t.Helper()
		archive, err := figcodec.OpenArchive(bytes.NewReader(data), int64(len(data)))
		if err != nil {
			t.Fatal(err)
		}
		doc, err := figcodec.OpenDocument(ctx, archive)
		if err != nil {
			t.Fatal(err)
		}
		return doc
	}
	doc := open(source)
	id := figcodec.ID{Session: 1, Local: 77}
	node, found := doc.Node(id)
	if !found || node.Kind != "SYMBOL" || !node.IndependentCorners || node.ResolvedCornerRadii() != [4]float32{6, 6, 6, 6} {
		t.Fatalf("Gold 1:77 的源圆角不符: %+v", node)
	}
	page := node
	for page.HasParent && page.Kind != "CANVAS" {
		page, _ = doc.Node(page.Parent)
	}
	s := nativeSession{ctx: ctx, doc: doc, page: page.ID, selection: []figcodec.ID{id}, spec: Spec{SelectionIDs: []string{id.String()}}}
	_, err = s.tool("update_node", jsontext.Value(`{"id":"1:77","top_left_radius":3,"corner_smoothing":1.5}`))
	unchanged, _ := doc.Node(id)
	if err == nil || s.revision != 0 || unchanged.CornerRadii != node.CornerRadii || unchanged.CornerSmoothing != node.CornerSmoothing {
		t.Fatal("无效的平滑度未按原子操作拒绝")
	}
	reply, err := s.tool("update_node", jsontext.Value(`{"id":"1:77","top_left_radius":0,"bottom_right_radius":9,"corner_smoothing":0.75}`))
	if err != nil {
		t.Fatal(err)
	}
	var info nativeNodeInfo
	if err := json.Unmarshal([]byte(reply.Text), &info); err != nil || info.Corners == nil ||
		*info.Corners != (nativeCorners{TopRightRadius: 6, BottomRightRadius: 9, BottomLeftRadius: 6, IndependentCorners: true, Smoothing: .75}) {
		t.Fatalf("原生工具返回的圆角不符: %+v, %v", info.Corners, err)
	}
	var saved bytes.Buffer
	if err := doc.Write(ctx, &saved); err != nil {
		t.Fatal(err)
	}
	reopened, _ := open(saved.Bytes()).Node(id)
	if !reopened.IndependentCorners || reopened.CornerSmoothing != .75 ||
		reopened.CornerRadiiSet != [4]bool{true, true, true, true} || reopened.ResolvedCornerRadii() != [4]float32{0, 6, 9, 6} {
		t.Fatalf("重开的 Gold 1:77 圆角不符: %+v", reopened)
	}
}

func TestStaticDesignJSXUsesOnlyLiteralContent(t *testing.T) {
	design, err := parseDesignJSX(`<Frame w={320} h={180}><Rectangle fills={[{type:"IMAGE",imageHash:"test"}]}/>
		<Text x={-2.5} y={20}>可编辑 &amp; {"文字"}</Text></Frame>`)
	if err != nil {
		t.Fatal(err)
	}
	if design.tag != "Frame" || len(design.children) != 2 ||
		design.children[1].text != "可编辑 & 文字" || design.children[1].props["x"] != -2.5 {
		t.Fatalf("解析的静态图层不符: %+v", design)
	}
	for _, invalid := range []string{
		`<Frame w={2 + 2}/>`, `<Rectangle {...props}/>`, `<Text>{getText()}</Text>`,
		`<Frame style={{["x"]: 1}}/>`, `<Frame w={Infinity}/>`, `<Text></Frame>`,
		`<Frame w={100} w={100}/>`,
	} {
		if _, err := parseDesignJSX(invalid); err == nil {
			t.Fatalf("接受了非法的 Design JSX %s", invalid)
		}
	}
}

func TestNativeArithmetic(t *testing.T) {
	for expr, expected := range map[string]float64{
		"2**3**2": 512, "max(-2, round(2.5), pow(2,3))": 8, "floor((390 - 2)/3)": 129,
		"2e-2 + 3": 3.02, "2 + 3*4": 14,
	} {
		got := calculateExpression(expr)
		if got.Result == nil || *got.Result != expected {
			t.Fatalf("%q = %+v, expected %v", expr, got, expected)
		}
	}
	for _, expr := range []string{"1/0", "7 *", "constructor(4)", "([35])", "1 == 1"} {
		if got := calculateExpression(expr); got.Error == "" {
			t.Fatalf("%q was accepted", expr)
		}
	}
}

func TestDeletingLastSelectionDoesNotWidenScope(t *testing.T) {
	doc, err := figcodec.NewDocument(t.Context(), "Page")
	if err != nil {
		t.Fatal(err)
	}
	page := doc.Pages()[0]
	layer := figcodec.LayerSpec{Parent: page, Kind: "RECTANGLE", Bounds: figcodec.Bounds{Width: 80, Height: 40}}
	selected, err := doc.AddLayer(t.Context(), layer)
	if err != nil {
		t.Fatal(err)
	}
	other, err := doc.AddLayer(t.Context(), layer)
	if err != nil {
		t.Fatal(err)
	}
	session := nativeSession{ctx: t.Context(), spec: Spec{SelectionIDs: []string{selected.String()}},
		doc: doc, page: page, selection: []figcodec.ID{selected}}
	if _, err := session.modifyLayer("delete_node", jsontext.Value(`{"id":"1:1"}`)); err != nil {
		t.Fatal(err)
	}
	if session.canEdit(other) {
		t.Fatal("dropping the last selection widened the edit scope")
	}
}
