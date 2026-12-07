package canvas

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"math"
	"reflect"
	"testing"

	figcodec "github.com/godeps/gofig/codec"
	"github.com/godeps/gofig/codec/kiwi"
)

func TestNativeFigJamAuthoringRoundTrip(t *testing.T) {
	tests := []struct {
		name, jsx, kind, label string
		bounds                 figcodec.Bounds
		paintField             string
		color                  [3]float32
		labelIDs               []any
	}{
		{
			name: "Sticky", kind: "STICKY", label: "A😀 note",
			jsx:        `<Sticky name="Sticky" x={12} y={34} color="yellow" author="Ada" authorVisible={false} wide scale={1.5} textSize="medium" typeface="technical">A<Span weight={700}>😀</Span> note</Sticky>`,
			bounds:     figcodec.Bounds{X: 12, Y: 34, Width: 624, Height: 360},
			paintField: "fillPaints", color: [3]float32{1, 226.0 / 255, 153.0 / 255},
			labelIDs: []any{uint32(0), uint32(1), uint32(1), uint32(0), uint32(0), uint32(0), uint32(0), uint32(0)},
		},
		{
			name: "Shape", kind: "SHAPE_WITH_TEXT", label: "Decide",
			jsx:        `<Shape name="Shape" x={30} y={40} w={180} h={120} kind="diamond" bg="#336699" stroke="#ffffff" strokeWidth={2} truncate><Span italic>Decide</Span></Shape>`,
			bounds:     figcodec.Bounds{X: 30, Y: 40, Width: 180, Height: 120},
			paintField: "fillPaints", color: [3]float32{.2, .4, .6},
			labelIDs: []any{uint32(1), uint32(1), uint32(1), uint32(1), uint32(1), uint32(1)},
		},
		{
			name: "Connector", kind: "CONNECTOR", label: "Next",
			jsx:        `<><Rectangle name="Start" x={30} y={20} w={50} h={30}/><Connector name="Connector" from="Start" fromSide="right" to={{x:200,y:85}} line="curved" startCap="round" endCap="arrow_lines" stroke="#ff0000" strokeWidth={3} dashPattern={[6,2]}><Span color="#00ff00">Next</Span></Connector></>`,
			bounds:     figcodec.Bounds{X: 84.75, Y: 35, Width: 115.25, Height: 50},
			paintField: "strokePaints", color: [3]float32{1, 0, 0},
			labelIDs: []any{uint32(1), uint32(1), uint32(1), uint32(1)},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			s := figJamTestSession(t)
			if err := renderFigJamTest(t, &s, test.jsx); err != nil {
				t.Fatal(err)
			}
			if s.revision != 1 {
				t.Fatalf("创建后版本应为 1，实际 %d", s.revision)
			}
			doc := reopenAuthoredFigJam(t, s.doc)
			page, _ := doc.Node(doc.Pages()[0])
			id := page.Children[len(page.Children)-1]
			node, _ := doc.Node(id)
			bounds := figcodec.Bounds{X: node.Transform[2], Y: node.Transform[5], Width: node.Width, Height: node.Height}
			if node.Kind != test.kind || node.Name != test.name || bounds != test.bounds || len(node.Children) != 0 {
				t.Fatalf("重开的节点类型、名称、尺寸或层级不符: %s %q %+v %v", node.Kind, node.Name, bounds, node.Children)
			}
			fields := readAuthoredFigJamFields(t, doc, id)
			overrides := fields["nodeGenerationData"].(map[string]any)["overrides"].([]any)
			for i, item := range overrides {
				slot := item.(map[string]any)["guidPath"].(map[string]any)["guids"].([]any)
				if !reflect.DeepEqual(slot, []any{figJamTestGUID(figcodec.ID{Session: 40_000_000, Local: uint32(i)})}) {
					t.Fatalf("生成槽 %d 的 GUID 路径不符: %v", i, slot)
				}
			}
			background, label := overrides[0].(map[string]any), overrides[1].(map[string]any)
			paint := background[test.paintField].([]any)[0].(map[string]any)
			color := paint["color"].(map[string]any)
			if paint["type"] != "SOLID" || color["r"] != test.color[0] || color["g"] != test.color[1] || color["b"] != test.color[2] {
				t.Fatalf("重开后生成槽的颜料不符: %v", paint)
			}
			text := label["textData"].(map[string]any)
			if text["characters"] != test.label || !reflect.DeepEqual(text["characterStyleIDs"], test.labelIDs) || len(figcodec.TextStyleTable(text)) != 1 {
				t.Fatalf("重开后生成槽的 UTF-16 文字样式不符: %v", text)
			}
			switch test.kind {
			case "STICKY":
				author := overrides[2].(map[string]any)
				if author["textData"].(map[string]any)["characters"] != "Ada" || author["visible"] != false || author["fontSize"] != float32(18) ||
					label["fontSize"] != float32(24) || label["fontName"].(map[string]any)["family"] != "Roboto Mono" {
					t.Fatalf("便签署名或字体预设不符: %v %v", author, label)
				}
			case "SHAPE_WITH_TEXT":
				if fields["shapeWithTextType"] != "DIAMOND" || fields["shapeUserHeight"] != float32(120) || fields["shapeTruncates"] != true ||
					background["strokeWeight"] != float32(2) || label["textAlignHorizontal"] != "CENTER" {
					t.Fatalf("带文字形状的类型、描边或对齐不符: %v %v %v", fields, background, label)
				}
			case "CONNECTOR":
				checkFigJamTestEndpoint(t, fields["connectorStart"], page.Children[0], "RIGHT", 0, 0)
				free := figcodec.ID{Session: math.MaxUint32, Local: math.MaxUint32}
				checkFigJamTestEndpoint(t, fields["connectorEnd"], free, "NONE", 200, 85)
				if fields["connectorLineStyle"] != "CURVED" || fields["connectorStartCap"] != "ROUND" || fields["connectorEndCap"] != "ARROW_LINES" ||
					background["strokeWeight"] != float32(3) || !reflect.DeepEqual(background["dashPattern"], []any{float32(6), float32(2)}) {
					t.Fatalf("连接线的线型、端帽或描边不符: %v %v", fields, background)
				}
			}
		})
	}
}

func TestNativeFigJamConnectorResolvesNamesAcrossRoots(t *testing.T) {
	s := figJamTestSession(t)
	if err := renderFigJamTest(t, &s, `<Rectangle name="Tile"/>`); err != nil {
		t.Fatal(err)
	}
	jsx := `<><Connector name="Wire" from="Tile" fromSide="right" to="Missing"/><Frame name="Tiles"><Rectangle name="Tile" w={24}/><Rectangle name="Tile" w={30}/></Frame></>`
	args, _ := json.Marshal(map[string]string{"jsx": jsx})
	reply, err := s.tool("render", jsontext.Value(args))
	if err != nil {
		t.Fatal(err)
	}
	var result struct {
		Warnings []string `json:"warnings"`
	}
	if err := json.Unmarshal([]byte(reply.Text), &result); err != nil || len(result.Warnings) != 2 {
		t.Fatalf("binding warnings %v, %v", result.Warnings, err)
	}
	doc := reopenAuthoredFigJam(t, s.doc)
	p, _ := doc.Node(s.page)
	if len(p.Children) != 3 {
		t.Fatal(p.Children)
	}
	c, _ := doc.Node(p.Children[1])
	tiles, _ := doc.Node(p.Children[2])
	if c.Kind != "CONNECTOR" || tiles.Name != "Tiles" {
		t.Fatal(c.Kind, tiles.Name)
	}
	fields := readAuthoredFigJamFields(t, doc, c.ID)
	checkFigJamTestEndpoint(t, fields["connectorStart"], tiles.Children[0], "RIGHT", 0, 0)
	free := figcodec.ID{Session: math.MaxUint32, Local: math.MaxUint32}
	checkFigJamTestEndpoint(t, fields["connectorEnd"], free, "NONE", 0, 0)
}

func figJamTestSession(t *testing.T) nativeSession {
	t.Helper()
	doc, err := figcodec.NewDocument(t.Context(), "Board")
	if err != nil {
		t.Fatal(err)
	}
	return nativeSession{ctx: t.Context(), doc: doc, page: doc.Pages()[0]}
}

func renderFigJamTest(t *testing.T, s *nativeSession, jsx string) error {
	t.Helper()
	args, err := json.Marshal(map[string]string{"jsx": jsx})
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.tool("render", jsontext.Value(args))
	return err
}

func reopenAuthoredFigJam(t *testing.T, source *figcodec.Document) *figcodec.Document {
	t.Helper()
	var saved bytes.Buffer
	if err := source.Write(t.Context(), &saved); err != nil {
		t.Fatal(err)
	}
	archive, err := figcodec.OpenArchive(bytes.NewReader(saved.Bytes()), int64(saved.Len()))
	if err != nil {
		t.Fatal(err)
	}
	doc, err := figcodec.OpenDocument(t.Context(), archive)
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

func readAuthoredFigJamFields(t *testing.T, doc *figcodec.Document, id figcodec.ID) map[string]any {
	t.Helper()
	fields := make(map[string]any)
	if err := doc.VisitFields(t.Context(), id, func(field *kiwi.Field, raw []byte) error {
		value, err := field.DecodeValue(t.Context(), raw, 1<<20)
		if err == nil {
			fields[field.Name] = value
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return fields
}

func figJamTestGUID(id figcodec.ID) map[string]any {
	return map[string]any{"sessionID": id.Session, "localID": id.Local}
}

func checkFigJamTestEndpoint(t *testing.T, raw any, target figcodec.ID, magnet string, x, y float32) {
	t.Helper()
	end := raw.(map[string]any)
	if !reflect.DeepEqual(end["endpointNodeID"], figJamTestGUID(target)) || end["magnet"] != magnet ||
		!reflect.DeepEqual(end["position"], map[string]any{"x": x, "y": y}) {
		t.Fatalf("重开后的连接线端点不符: %v", end)
	}
}
