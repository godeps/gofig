package codec

import (
	"bytes"
	"encoding/base64"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"math"
	"os"
	"strings"
	"testing"
)

func TestLiveConnectorRouteOracles(t *testing.T) {
	t.Parallel()
	type endpoint struct {
		Box     *[4]float64
		Point   [2]float64
		Magnet  string
		Outline float64
	}
	type scenario struct {
		Name, LineType, StartCap, EndCap string
		Weight                           float64
		Start, End                       endpoint
		Vertices                         [][2]float64
		Curve                            [][2]float64
		Segments                         [][]jsontext.Value
		Controls                         []struct{ Position, Axis [2]float64 }
		Label                            *struct{}
	}
	for _, filename := range []string{"figma-routes.json", "figma-control-routes.json"} {
		data, err := os.ReadFile("../testdata/connectors/" + filename)
		if err != nil {
			t.Fatal(err)
		}
		var cases []scenario
		if err := json.Unmarshal(data, &cases, json.MatchCaseInsensitiveNames(true)); err != nil {
			t.Fatal(err)
		}
		for _, c := range cases {
			if c.Label != nil {
				continue // 上游标签用例中的顶点已被切割。
			}
			t.Run(c.Name, func(t *testing.T) {
				source := liveConnectorSource{line: c.LineType, weight: c.Weight, caps: [2]string{c.StartCap, c.EndCap}}
				if filename == "figma-control-routes.json" {
					source.weight, source.caps = 4, [2]string{"ROUND", "ARROW_LINES"}
				}
				for _, p := range c.Controls {
					source.elbow = append(source.elbow, connectorControl{point: VectorPoint{X: p.Position[0], Y: p.Position[1]}, horizontal: p.Axis[0] != 0})
				}
				for _, p := range c.Curve {
					source.bezier = append(source.bezier, connectorControl{point: VectorPoint{X: p[0], Y: p[1]}})
				}
				var ends [2]connectorRouteEnd
				for i, e := range [2]endpoint{c.Start, c.End} {
					ends[i] = connectorRouteEnd{magnet: e.Magnet, outline: e.Outline, point: VectorPoint{X: e.Point[0], Y: e.Point[1]}}
					if e.Box != nil {
						x, y, width, height := e.Box[0], e.Box[1], e.Box[2], e.Box[3]
						ends[i].box = &connectorBox{
							min: VectorPoint{X: x, Y: y}, max: VectorPoint{X: x + width, Y: y + height},
						}
					}
				}
				route, err := routeLiveConnector(source, ends)
				if err != nil {
					t.Fatal(err)
				}
				network, _, err := route.network([6]float32{1, 0, 0, 0, 1, 0})
				if err != nil {
					t.Fatal(err)
				}
				if len(network.Vertices) != len(c.Vertices) {
					t.Fatalf("顶点数 %d，预期 %d: %+v", len(network.Vertices), len(c.Vertices), route.points)
				}
				tolerance := 0.01001
				if c.StartCap == "ARROW_EQUILATERAL" || c.EndCap == "ARROW_EQUILATERAL" {
					tolerance = 0.05
				}
				for i, p := range c.Vertices {
					assertConnectorPoint(t, network.Vertices[i].VectorPoint, VectorPoint{X: p[0], Y: p[1]}, tolerance)
				}
				if c.Segments != nil {
					if len(network.Segments) != len(c.Segments) {
						t.Fatalf("线段数 %d，预期 %d", len(network.Segments), len(c.Segments))
					}
					for i, seg := range c.Segments {
						var start, end [2]float64
						if err := json.Unmarshal(seg[2], &start); err != nil {
							t.Fatal(err)
						}
						if err := json.Unmarshal(seg[3], &end); err != nil {
							t.Fatal(err)
						}
						assertConnectorPoint(t, network.Segments[i].TangentStart, VectorPoint{X: start[0], Y: start[1]}, tolerance)
						assertConnectorPoint(t, network.Segments[i].TangentEnd, VectorPoint{X: end[0], Y: end[1]}, tolerance)
					}
				}
			})
		}
	}
}

func TestLiveConnectorClipboard(t *testing.T) {
	t.Parallel()
	doc := openLiveConnectorClipboard(t, "figjam-connectors.html")
	for _, test := range []struct {
		name       string
		id         ID
		start, end VectorPoint
		segments   int
	}{
		{"auto elbow", ID{Session: 2, Local: 82}, VectorPoint{X: 246, Y: 3120}, VectorPoint{X: 793.5, Y: 3720}, 3},
		{"centre straight", ID{Session: 2, Local: 86}, VectorPoint{X: 113.9644, Y: 3245.9932}, VectorPoint{X: 92.4711, Y: 3694.6661}, 1},
		{"curved to free point", ID{Session: 2, Local: 90}, VectorPoint{X: 1046, Y: 3720}, VectorPoint{X: 1200, Y: 3000}, 1},
		{"points pinned in target axes", ID{Session: 2, Local: 94}, VectorPoint{X: 240, Y: 3060}, VectorPoint{X: 800, Y: 3720}, 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			n, _, err := doc.LiveConnectorNetwork(t.Context(), test.id)
			if err != nil {
				t.Fatal(err)
			}
			if len(n.Segments) != test.segments || len(n.Vertices) != test.segments+1 {
				t.Fatalf("路径结构: %+v", n)
			}
			assertConnectorPoint(t, connectorParentVertex(t, doc, test.id, 0), test.start, 0.06)
			assertConnectorPoint(t, connectorParentVertex(t, doc, test.id, -1), test.end, 0.06)
			for _, vertex := range n.Vertices {
				if vertex.StrokeCap != "" || vertex.CornerRadius != nil {
					t.Fatalf("编辑中心线上出现装饰: %+v", vertex)
				}
			}
		})
	}
}

func TestLiveConnectorEditAndReopen(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	doc := openLiveConnectorClipboard(t, "figjam-connectors.html")
	target, connector, unrelated := ID{Session: 2, Local: 71}, ID{Session: 2, Local: 82}, ID{Session: 2, Local: 90}
	initial, _ := doc.Node(target)
	originalConnector := bytes.Clone(doc.records[doc.nodes[connector].recordIndex])
	originalUnrelated := bytes.Clone(doc.records[doc.nodes[unrelated].recordIndex])
	if err := doc.EditWithConnectorRouting(ctx, func(id ID) bool { return id == target }, func(draft *Document) error {
		return draft.SetGeometry(ctx, target, GeometryChange{X: new(float32(25))})
	}); err == nil || !strings.Contains(err.Error(), "outside the selected layers") {
		t.Fatalf("未拒绝越过选区改线: %v", err)
	}
	unchanged, _ := doc.Node(target)
	if unchanged.Transform != initial.Transform || !bytes.Equal(doc.records[doc.nodes[connector].recordIndex], originalConnector) {
		t.Fatal("选区错误未完整回滚")
	}
	if err := doc.SetGeometry(ctx, target, GeometryChange{X: new(float32(25)), Width: new(float32(260))}); err != nil {
		t.Fatal(err)
	}
	assertConnectorPoint(t, connectorParentVertex(t, doc, connector, 0), VectorPoint{X: 291, Y: 3120}, 1e-6)
	if !bytes.Equal(doc.records[doc.nodes[unrelated].recordIndex], originalUnrelated) {
		t.Fatal("无关连接线被改写")
	}
	newParent, err := doc.AddLayer(ctx, LayerSpec{Parent: initial.Parent, Kind: "FRAME", Name: "container",
		Bounds: Bounds{X: 100, Y: 70, Width: 1000, Height: 1000}})
	if err != nil {
		t.Fatal(err)
	}
	if err := doc.AppendLayerTo(ctx, target, newParent); err != nil {
		t.Fatal(err)
	}
	point := connectorParentVertex(t, doc, connector, 0)
	assertConnectorPoint(t, point, VectorPoint{X: 391, Y: 3190}, 1e-6)
	if err := doc.Delete(ctx, target); err != nil {
		t.Fatal(err)
	}
	var saved bytes.Buffer
	if err := doc.Write(ctx, &saved); err != nil {
		t.Fatal(err)
	}
	reopened := openConnectorData(t, saved.Bytes())
	source, err := reopened.readLiveConnector(ctx, connector)
	if err != nil {
		t.Fatal(err)
	}
	if source.derived.raw != nil || source.ends[0].bound || !source.ends[1].bound {
		t.Fatalf("缓存或端点绑定失效不符: %+v", source.ends)
	}
	assertConnectorPoint(t, source.ends[0].position, point, 1e-6)
	assertConnectorPoint(t, connectorParentVertex(t, reopened, connector, 0), point, 1e-6)
	_, bounds, err := reopened.LiveConnectorNetwork(ctx, connector)
	if err != nil {
		t.Fatal(err)
	}
	node, _ := reopened.Node(connector)
	if bounds != (Bounds{X: node.Transform[2], Y: node.Transform[5], Width: node.Width, Height: node.Height}) {
		t.Fatalf("缓存包围盒 %v 与当前路由 %v 不符", node.Transform, bounds)
	}
}

func connectorParentVertex(t *testing.T, doc *Document, id ID, index int) VectorPoint {
	t.Helper()
	network, _, err := doc.LiveConnectorNetwork(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if index < 0 {
		index += len(network.Vertices)
	}
	return connectorMapPoint(doc.nodes[id].Transform, network.Vertices[index].VectorPoint)
}

func openLiveConnectorClipboard(t *testing.T, filename string) *Document {
	t.Helper()
	html, err := os.ReadFile("../testdata/fixtures/clipboard/" + filename)
	if err != nil {
		t.Fatal(err)
	}
	_, payload, found := bytes.Cut(html, []byte("(figma)"))
	if !found {
		t.Fatal("剪贴板缺少画布起始标记")
	}
	payload, _, found = bytes.Cut(payload, []byte("(/figma)"))
	if !found {
		t.Fatal("剪贴板缺少画布结束标记")
	}
	data, err := base64.StdEncoding.DecodeString(string(payload))
	if err != nil {
		t.Fatal(err)
	}
	return openConnectorData(t, data)
}

func openConnectorData(t *testing.T, data []byte) *Document {
	t.Helper()
	archive, err := OpenArchive(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	doc, err := OpenDocument(t.Context(), archive)
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

func assertConnectorPoint(t *testing.T, got, want VectorPoint, tolerance float64) {
	t.Helper()
	if math.Abs(got.X-want.X) > tolerance || math.Abs(got.Y-want.Y) > tolerance {
		t.Fatalf("坐标 %+v，预期 %+v（误差范围 %v）", got, want, tolerance)
	}
}

func TestLiveConnectorClipboardManualControls(t *testing.T) {
	t.Parallel()
	doc := openLiveConnectorClipboard(t, "figjam-connector-controls.html")
	elbow := ID{Session: 39, Local: 6396}
	network, _, err := doc.LiveConnectorNetwork(t.Context(), elbow)
	if err != nil {
		t.Fatal(err)
	}
	if len(network.Segments) != 5 {
		t.Fatalf("手动正交路由: %+v", network)
	}
	assertConnectorPoint(t, network.Vertices[2].VectorPoint, VectorPoint{X: 40}, 1e-6)
	curve := ID{Session: 39, Local: 6400}
	source, err := doc.readLiveConnector(t.Context(), curve)
	if err != nil {
		t.Fatal(err)
	}
	network, bounds, err := doc.LiveConnectorNetwork(t.Context(), curve)
	if err != nil {
		t.Fatal(err)
	}
	if len(source.bezier) != 2 || len(network.Segments) != 1 {
		t.Fatalf("手动贝塞尔路由: %+v", network)
	}
	segment := network.Segments[0]
	node, _ := doc.Node(curve)
	for i, tangent := range [2]VectorPoint{segment.TangentStart, segment.TangentEnd} {
		handle := connectorAlong(network.Vertices[i].VectorPoint, tangent, 1)
		assertConnectorPoint(t, connectorMapPoint(node.Transform, handle), source.bezier[i].point, 1e-5)
	}
	if bounds.Width <= float32(network.Vertices[1].X-network.Vertices[0].X) {
		t.Fatalf("包围盒未包含曲线内部的极值: %v", bounds)
	}
	target := source.ends[1].target
	shape, _ := doc.Node(target)
	if err := doc.SetGeometry(t.Context(), target, GeometryChange{X: new(shape.Transform[2] + 32)}); err != nil {
		t.Fatal(err)
	}
	updated, err := doc.readLiveConnector(t.Context(), curve)
	if err != nil {
		t.Fatal(err)
	}
	for i := range source.bezier {
		if updated.bezier[i] != source.bezier[i] {
			t.Fatal("移动绑定目标改变了作者记录的贝塞尔把手")
		}
	}
}

func TestLiveConnectorUnsupportedInput(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name, field, message string
		value                any
	}{
		{"version", "connectorVersion", "连接线版本", int32(2)},
		{"diagram", "connectorType", "连接线类型", "DIAGRAM"},
		{"edge", "connectorStart", "端点磁点", map[string]any{
			"endpointNodeID": encodeID(ID{Session: 2, Local: 71}), "magnet": "EDGE",
		}},
		{"relative position", "connectorStart", "relativePosition", map[string]any{
			"endpointNodeID": encodeID(ID{Session: 2, Local: 71}), "magnet": "RIGHT",
			"relativePosition": map[string]any{"x": float32(0.6), "y": float32(0.2)},
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			doc := openLiveConnectorClipboard(t, "figjam-connectors.html")
			id := ID{Session: 2, Local: 82}
			if err := doc.patchFields(t.Context(), doc.nodes[id], map[string]any{test.field: test.value}); err != nil {
				t.Fatal(err)
			}
			if _, _, err := doc.LiveConnectorNetwork(t.Context(), id); err == nil || !strings.Contains(err.Error(), test.message) {
				t.Fatalf("不支持的字段未明确报告: %v", err)
			}
			initial, _ := doc.Node(ID{Session: 2, Local: 71})
			err := doc.SetGeometry(t.Context(), initial.ID, GeometryChange{Y: new(float32(3050))})
			if err == nil || !strings.Contains(err.Error(), test.message) || doc.nodes[initial.ID].Transform != initial.Transform {
				t.Fatalf("不支持的路由变更未回滚: %v", err)
			}
		})
	}
}

func TestLiveConnectorAffineCoordinates(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	doc, err := NewDocument(ctx, "坐标")
	if err != nil {
		t.Fatal(err)
	}
	page := doc.Pages()[0]
	frame, err := doc.AddLayer(ctx, LayerSpec{
		Parent: page, Kind: "FRAME", Bounds: Bounds{X: 100, Y: 200, Width: 100, Height: 200}, Visual: LayerVisual{Rotation: 90},
	})
	if err != nil {
		t.Fatal(err)
	}
	target, err := doc.AddLayer(ctx, LayerSpec{
		Parent: frame, Kind: "RECTANGLE", Bounds: Bounds{X: 10, Y: 20, Width: 30, Height: 40},
	})
	if err != nil {
		t.Fatal(err)
	}
	id, err := doc.allocateID()
	if err != nil {
		t.Fatal(err)
	}
	fields := rootFields(Node{ID: id, Kind: "CONNECTOR", Visible: true})
	fields["parentIndex"] = encodeParent(page, nextPosition(doc, doc.nodes[page]))
	fields["transform"] = encodeMatrix([6]float32{0, -1, 40, 1, 0, 50})
	fields["connectorStart"] = encodeConnectorEndpoint(liveConnectorEndpoint{
		bound: true, target: target, magnet: "NONE", position: VectorPoint{X: 5, Y: 6},
	})
	fields["connectorEnd"] = encodeConnectorEndpoint(liveConnectorEndpoint{
		magnet: "NONE", position: VectorPoint{X: 300, Y: 400},
	})
	fields["connectorLineStyle"] = "STRAIGHT"
	if err := doc.appendCreatedLayer(ctx, id, fields); err != nil {
		t.Fatal(err)
	}
	doc.nodes[page].Children = append(doc.nodes[page].Children, id)
	line, bounds, err := doc.LiveConnectorNetwork(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	assertConnectorPoint(t, line.Vertices[0].VectorPoint, VectorPoint{X: 215, Y: -184}, 1e-6)
	assertConnectorPoint(t, line.Vertices[1].VectorPoint, VectorPoint{X: 350, Y: -260}, 1e-6)
	if bounds != (Bounds{X: 224, Y: 265, Width: 76, Height: 135}) {
		t.Fatalf("父层坐标包围盒不符: %+v", bounds)
	}
	if err := doc.Reparent(ctx, target, page); err != nil {
		t.Fatal(err)
	}
	moved, gotBounds, err := doc.LiveConnectorNetwork(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if gotBounds != bounds || moved.Vertices[0].VectorPoint != line.Vertices[0].VectorPoint {
		t.Fatalf("维持世界位置的换父层改变了连接线: %+v %+v", gotBounds, moved.Vertices)
	}
}
