package prepare

import (
	"bytes"
	"encoding/base64"
	"encoding/json/v2"
	"math"
	"os"
	"reflect"
	"testing"

	figcodec "github.com/godeps/gofig/codec"
)

func TestFigJamGeneratedFramesMatchImporterOracle(t *testing.T) {
	t.Parallel()
	scene := projectFigJamClipboard(t)
	if got, want := len(scene.nodes), 27; got != want {
		t.Fatalf("投影图层数 = %d，TS oracle = %d", got, want)
	}

	graph := map[string][]string{
		"2:71": {"0:3", "0:4"},
		"2:75": {"0:5", "0:6"},
		"2:79": {"0:7"},
		"2:82": {"0:8", "0:9", "0:10"},
		"2:86": {"0:11", "0:12", "0:13"},
		"2:90": {"0:14", "0:15", "0:16"},
		"2:94": {"0:17", "0:18", "0:19"},
	}
	for source, want := range graph {
		source, want := source, want
		t.Run(source, func(t *testing.T) {
			t.Parallel()
			layer := completedFigJamLayer(t, scene, source)
			if got := layer["childIds"]; !reflect.DeepEqual(got, want) {
				t.Fatalf("childIds = %#v，TS oracle = %#v", got, want)
			}
			for _, child := range want {
				generated := completedFigJamLayer(t, scene, child)
				if got := generated["parentId"]; got != source {
					t.Fatalf("生成层 %s parentId = %#v，期望 %s", child, got, source)
				}
				assertGeneratedOccurrenceSource(t, generated["source"])
			}
		})
	}

	t.Run("sticky", func(t *testing.T) {
		t.Parallel()
		assertFigJamFields(t, completedFigJamLayer(t, scene, "2:71"), `{
			"id":"2:71","type":"STICKY","childIds":["0:3","0:4"],
			"fills":[{"type":"SOLID","color":{"r":0.686274528503418,"g":0.7372549176216125,"b":0.8117647171020508,"a":1},"opacity":1,"visible":true,"blendMode":"NORMAL"}],
			"layoutMode":"VERTICAL","primaryAxisAlign":"SPACE_BETWEEN","counterAxisAlign":"MIN",
			"primaryAxisSizing":"HUG","counterAxisSizing":"FIXED","itemSpacing":16,
			"paddingTop":20,"paddingRight":20,"paddingBottom":20,"paddingLeft":20,
			"minHeight":240,"cornerRadius":0,"clipsContent":false
		}`)
		assertFigJamFields(t, completedFigJamLayer(t, scene, "0:3"), `{
			"id":"0:3","type":"TEXT","name":"Text","parentId":"2:71","x":20,"y":20,"width":200,"height":48,
			"text":"","fontSize":16,"fontFamily":"Inter","fontWeight":500,"fontStyle":"Medium",
			"lineHeight":{"value":150,"unit":"PERCENT"},"letterSpacing":{"value":-1.100000023841858,"unit":"PERCENT"},
			"textAlignHorizontal":"LEFT","textAlignVertical":"TOP","textAutoResize":"HEIGHT","layoutAlignSelf":"STRETCH",
			"derivedLayout":{"width":0,"height":0},
			"fills":[{"type":"SOLID","color":{"r":0,"g":0,"b":0,"a":1},"opacity":0.800000011920929,"visible":true,"blendMode":"NORMAL"}]
		}`)
		author := completedFigJamLayer(t, scene, "0:4")
		assertFigJamFields(t, author, `{
			"id":"0:4","type":"TEXT","name":"Author","parentId":"2:71","x":20,"y":204,"width":200,"height":16,
			"text":"Danila Poyarkov","fontSize":12,"fontFamily":"Inter","fontWeight":500,"fontStyle":"Medium",
			"lineHeight":{"value":16,"unit":"PIXELS"},"letterSpacing":{"value":-1.100000023841858,"unit":"PERCENT"},
			"textAutoResize":"HEIGHT","layoutAlignSelf":"STRETCH","derivedLayout":{"width":200,"height":16},
			"fills":[{"type":"SOLID","color":{"r":0,"g":0,"b":0,"a":1},"opacity":0.501960813999176,"visible":true,"blendMode":"NORMAL"}]
		}`)
		if got := len(author["derivedTextGlyphs"].([]map[string]any)); got != 15 {
			t.Fatalf("作者派生字形数 = %d，期望 15", got)
		}
		assertParentGeneratedFieldsOmitted(t, completedFigJamLayer(t, scene, "2:71"), "effects")
	})

	t.Run("shape_with_text", func(t *testing.T) {
		t.Parallel()
		assertFigJamFields(t, completedFigJamLayer(t, scene, "2:79"), `{
			"id":"2:79","type":"SHAPE_WITH_TEXT","childIds":["0:7"],
			"fills":[{"type":"SOLID","color":{"r":1,"g":1,"b":1,"a":1},"opacity":1,"visible":true,"blendMode":"NORMAL"}],
			"strokes":[{"type":"SOLID","color":{"r":0.4588235318660736,"g":0.4588235318660736,"b":0.4588235318660736,"a":1},"opacity":1,"visible":true,"blendMode":"NORMAL","weight":4,"align":"CENTER","cap":"ROUND","join":"MITER","dashPattern":[]}],
			"strokeWeight":4,"strokeAlign":"CENTER","strokeCap":"ROUND","strokeJoin":"MITER","dashPattern":[],
			"cornerRadius":6,"topLeftRadius":0,"topRightRadius":0,"bottomRightRadius":0,"bottomLeftRadius":0,
			"shapeWithTextType":"ELLIPSE","shapeUserHeight":176,"shapeTruncates":false,
			"layoutMode":"VERTICAL","primaryAxisAlign":"CENTER","counterAxisAlign":"CENTER",
			"primaryAxisSizing":"FIXED","counterAxisSizing":"FIXED","itemSpacing":0,
			"paddingTop":25.550020016016013,"paddingRight":26,"paddingBottom":25.55002001601602,"paddingLeft":26,"clipsContent":false
		}`)
		assertFigJamFields(t, completedFigJamLayer(t, scene, "0:7"), `{
			"id":"0:7","type":"TEXT","name":"Text","parentId":"2:79","x":26,"y":76,"width":124,"height":24,
			"text":"","fontSize":16,"fontFamily":"Inter","fontWeight":500,"fontStyle":"Medium",
			"textAlignHorizontal":"CENTER","textAlignVertical":"TOP","textAutoResize":"HEIGHT","layoutAlignSelf":"STRETCH",
			"lineHeight":{"value":150,"unit":"PERCENT"},"letterSpacing":{"value":-1.100000023841858,"unit":"PERCENT"},
			"derivedLayout":{"width":124,"height":24}
		}`)
		assertParentGeneratedFieldsOmitted(t, completedFigJamLayer(t, scene, "2:79"))
	})

	t.Run("connector", func(t *testing.T) {
		t.Parallel()
		assertFigJamFields(t, completedFigJamLayer(t, scene, "2:86"), `{
			"id":"2:86","type":"CONNECTOR","childIds":["0:11","0:12","0:13"],"fills":[],"strokes":[],
			"connectorLineType":"STRAIGHT","connectorStartCap":"ROUND","connectorEndCap":"ARROW_EQUILATERAL",
			"connectorControlPoints":[],"connectorCurveHandles":null,"connectorLabelPosition":null,
			"connectorStart":{"nodeId":"2:71","magnet":"CENTER","position":{"x":0,"y":0}},
			"connectorEnd":{"nodeId":"2:79","magnet":"CENTER","position":{"x":0,"y":0}}
		}`)
		assertFigJamFields(t, completedFigJamLayer(t, scene, "0:11"), `{
			"id":"0:11","type":"VECTOR","name":"Line","parentId":"2:86",
			"x":-0.000003635883331298828,"y":-0.00007334179827012122,"width":21.49958038330078,"height":448.8037414550781,
			"fills":[],"fillGeometry":[],"strokeGeometry":[],"strokeWeight":4,"strokeAlign":"CENTER","strokeCap":"ROUND","strokeJoin":"MITER","dashPattern":[10,6],
			"vectorNetwork":{"vertices":[
				{"x":21.49958038330078,"y":0,"handleMirroring":"NONE","strokeCap":"ROUND"},
				{"x":14.14595890045166,"y":153.50686645507812,"handleMirroring":"NONE"},
				{"x":12.18188762664795,"y":194.50686645507812,"handleMirroring":"NONE"},
				{"x":0,"y":448.8037414550781,"handleMirroring":"NONE","strokeCap":"ARROW_EQUILATERAL"}],
				"segments":[
					{"start":0,"end":1,"tangentStart":{"x":0,"y":0},"tangentEnd":{"x":0,"y":0}},
					{"start":1,"end":2,"tangentStart":{"x":0,"y":0},"tangentEnd":{"x":0,"y":0}},
					{"start":2,"end":3,"tangentStart":{"x":0,"y":0},"tangentEnd":{"x":0,"y":0}}],"regions":[]}
		}`)
		for _, id := range []string{"0:12", "0:13"} {
			assertFigJamFields(t, completedFigJamLayer(t, scene, id), `{
				"x":-92.4648208618164,"y":-3245.9931640625,"visible":false,"fills":[],"fillGeometry":[],"strokeGeometry":[]
			}`)
		}
		assertFigJamFields(t, completedFigJamLayer(t, scene, "0:12"), `{"id":"0:12","type":"RECTANGLE","name":"Label background","width":100,"height":100}`)
		assertFigJamFields(t, completedFigJamLayer(t, scene, "0:13"), `{"id":"0:13","type":"TEXT","name":"Label","width":0,"height":0,"text":"","fontSize":14,"fontFamily":"Inter","fontWeight":400}`)

		assertFigJamFields(t, completedFigJamLayer(t, scene, "2:90"), `{
			"id":"2:90","type":"CONNECTOR","childIds":["0:14","0:15","0:16"],
			"connectorLineType":"CURVED","connectorStartCap":"ROUND","connectorEndCap":"ARROW_LINES",
			"connectorStart":{"nodeId":"2:75","magnet":"RIGHT","position":{"x":0,"y":0}},
			"connectorEnd":{"nodeId":null,"magnet":"NONE","position":{"x":1200,"y":3000}}
		}`)
		assertFigJamFields(t, completedFigJamLayer(t, scene, "0:14"), `{
			"id":"0:14","type":"VECTOR","name":"Line","x":0,"y":0,"width":154,"height":720,
			"fillGeometry":[],"strokeGeometry":[],"dashPattern":[],
			"vectorNetwork":{"vertices":[
				{"x":0,"y":720,"handleMirroring":"NONE","strokeCap":"ROUND"},
				{"x":154,"y":0,"handleMirroring":"NONE","strokeCap":"ARROW_LINES"}],
				"segments":[{"start":0,"end":1,"tangentStart":{"x":308.69378662109375,"y":0},"tangentEnd":{"x":-314.69378662109375,"y":0}}],"regions":[]}
		}`)
		assertParentGeneratedFieldsOmitted(t, completedFigJamLayer(t, scene, "2:86"))
		assertParentGeneratedFieldsOmitted(t, completedFigJamLayer(t, scene, "2:90"))
	})
}

func TestFigJamGeneratedFieldConversions(t *testing.T) {
	t.Parallel()
	t.Run("shape_boxes", func(t *testing.T) {
		t.Parallel()
		cases := []struct {
			name          string
			kind          string
			width, height float64
			want          generatedLabelBox
		}{
			{name: "ellipse", kind: "ELLIPSE", width: 176, height: 176, want: generatedLabelBox{x: 26, y: 25.550020016016013, width: 124, height: 124.89995996796797}},
			{name: "wide rounded", kind: "ROUNDED_RECTANGLE", width: 400, height: 200, want: generatedLabelBox{x: 32, y: 32, width: 336, height: 136}},
			{name: "database", kind: "ENG_DATABASE", width: 176, height: 176, want: generatedLabelBox{x: 16, y: 64, width: 144, height: 88}},
			{name: "speech bubble", kind: "SPEECH_BUBBLE", width: 176, height: 176, want: generatedLabelBox{x: 16, y: 16, width: 144, height: 122}},
		}
		for _, tc := range cases {
			tc := tc
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				got := shapeWithTextLabelBox(tc.kind, tc.width, tc.height)
				if !closeLabelBox(got, tc.want) {
					t.Fatalf("label box = %+v，TS oracle = %+v", got, tc.want)
				}
			})
		}
	})

	t.Run("connector_fields", func(t *testing.T) {
		t.Parallel()
		raw := []any{
			map[string]any{"position": map[string]any{"x": float32(110), "y": float32(220)}, "axis": map[string]any{"x": float32(1), "y": float32(0)}},
			map[string]any{"position": map[string]any{"x": float32(130), "y": float32(260)}, "axis": map[string]any{"x": float32(0), "y": float32(1)}},
		}
		points := connectorControlPoints(raw, 100, 200)
		assertFigJamValue(t, points, `[
			{"position":{"x":10,"y":20},"direction":"HORIZONTAL"},
			{"position":{"x":30,"y":60},"direction":"VERTICAL"}
		]`)
		assertFigJamValue(t, connectorCurveHandles(raw, 100, 200), `[{"x":10,"y":20},{"x":30,"y":60}]`)
		assertFigJamValue(t, connectorLabelPosition(map[string]any{
			"section": "MIDDLE_TO_END", "offset": float32(.25), "offAxisOffset": "UNKNOWN",
		}), `{"section":"MIDDLE_TO_END","offset":0.25,"offAxis":"NONE"}`)
		if got := connectorLabelPosition(map[string]any{"section": "START", "offset": float32(.5)}); got != nil {
			t.Fatalf("未知标签区段被接纳: %#v", got)
		}
	})
}

// 在普通实例之间导入两个页面，FigJam 的虚拟子层和实例副本按同一个读取游标分配。
func TestFigJamGeneratedChildrenShareInstanceIDsAcrossPages(t *testing.T) {
	guid := func(local uint32) map[string]any {
		return map[string]any{"sessionID": uint32(8), "localID": local}
	}
	row := func(local, parent uint32, position, kind string) map[string]any {
		r := map[string]any{"guid": guid(local), "type": kind}
		if kind != "DOCUMENT" {
			r["parentIndex"] = map[string]any{"guid": guid(parent), "position": position}
		}
		if kind == "INSTANCE" {
			r["symbolData"] = map[string]any{"symbolID": guid(3)}
		}
		return r
	}
	doc := documentWithIdentityRecords(t, []any{
		row(1, 0, "", "DOCUMENT"), row(20, 1, "z", "CANVAS"), row(2, 1, "a", "CANVAS"),
		row(25, 20, "d", "STICKY"), row(21, 20, "a", "INSTANCE"),
		row(6, 2, "b", "INSTANCE"), row(5, 2, "c", "STICKY"),
		row(4, 3, "a", "RECTANGLE"), row(3, 2, "a", "SYMBOL"),
	})
	scene, err := project(t.Context(), doc)
	if err != nil {
		t.Fatal(err)
	}
	for parent, want := range map[string][]string{
		"8:5": {"0:2", "0:3"}, "8:6": {"0:4"},
		"8:25": {"0:5", "0:6"}, "8:21": {"0:7"},
	} {
		layer := completedFigJamLayer(t, scene, parent)
		if !reflect.DeepEqual(layer["childIds"], want) {
			t.Fatalf("图层 %s 的公开子层 %v，期望 %v", parent, layer["childIds"], want)
		}
		for _, id := range want {
			child := completedFigJamLayer(t, scene, id)
			if child["parentId"] != parent || layerNumber(child, "width") != 100 || layerNumber(child, "height") != 100 {
				t.Fatalf("缺少源尺寸的子层 %s 父级或尺寸不符: %v %v × %v", id, child["parentId"], child["width"], child["height"])
			}
		}
	}
}

func projectFigJamClipboard(t *testing.T) *sceneProjection {
	t.Helper()
	html, err := os.ReadFile("../testdata/fixtures/clipboard/figjam-connectors.html")
	if err != nil {
		t.Fatal(err)
	}
	_, html, found := bytes.Cut(html, []byte("(figma)"))
	payload, _, ended := bytes.Cut(html, []byte("(/figma)"))
	if !found || !ended {
		t.Fatal("FigJam clipboard payload absent")
	}
	raw, err := base64.StdEncoding.DecodeString(string(payload))
	if err != nil {
		t.Fatal(err)
	}
	archive, err := figcodec.OpenArchive(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		t.Fatal(err)
	}
	document, err := figcodec.OpenDocument(t.Context(), archive)
	if err != nil {
		t.Fatal(err)
	}
	scene, err := project(t.Context(), document)
	if err != nil {
		t.Fatal(err)
	}
	return scene
}

func completedFigJamLayer(t *testing.T, scene *sceneProjection, raw string) map[string]any {
	t.Helper()
	id, err := figcodec.ParseID(raw)
	if err != nil {
		t.Fatal(err)
	}
	projected, found := scene.nodes[id]
	if !found {
		t.Fatalf("缺少投影图层 %s", raw)
	}
	layer := make(map[string]any)
	completeNode(layer, projected, scene.defaults)
	return layer
}

func assertFigJamFields(t *testing.T, layer map[string]any, expected string) {
	t.Helper()
	var fields map[string]any
	if err := json.Unmarshal([]byte(expected), &fields); err != nil {
		t.Fatal(err)
	}
	actual := make(map[string]any, len(fields))
	for key := range fields {
		value, found := layer[key]
		if !found {
			t.Fatalf("图层 %v 缺少字段 %q", layer["id"], key)
		}
		actual[key] = value
	}
	assertFigJamValue(t, actual, expected)
}

func assertFigJamValue(t *testing.T, actual any, expected string) {
	t.Helper()
	got, err := json.Marshal(actual, preparedJSONOptions)
	if err != nil {
		t.Fatal(err)
	}
	var gotValue, wantValue any
	if err := json.Unmarshal(got, &gotValue); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(expected), &wantValue); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(gotValue, wantValue) {
		want, _ := json.Marshal(wantValue, json.Deterministic(true))
		t.Fatalf("prepared fields\n got: %s\nwant: %s", got, want)
	}
}

func assertGeneratedOccurrenceSource(t *testing.T, value any) {
	t.Helper()
	source, ok := value.(sourceRecord)
	if !ok {
		t.Fatalf("生成层 source 类型 = %T", value)
	}
	if source.Format != nil || source.ID != nil || source.OrderKey != nil || source.FIG.RawSize != nil || source.FIG.RawTransform != nil {
		t.Fatalf("生成层错误保留源身份: %#v", source)
	}
	if len(source.FIG.RawNodeFields) != 0 || !reflect.DeepEqual(source.FIG.Layout, defaultSourceLayout) {
		t.Fatalf("生成层 occurrence source = %#v", source.FIG)
	}
}

func assertParentGeneratedFieldsOmitted(t *testing.T, layer map[string]any, expected ...string) {
	t.Helper()
	source, ok := layer["source"].(sourceRecord)
	if !ok {
		t.Fatalf("父层 source 类型 = %T", layer["source"])
	}
	if got := len(source.FIG.RawNodeFields); got != len(expected) {
		t.Fatalf("父层 %v rawNodeFields = %#v", layer["id"], source.FIG.RawNodeFields)
	}
	for _, key := range expected {
		if _, found := source.FIG.RawNodeFields[key]; !found {
			t.Fatalf("父层 %v 缺少源字段 %q", layer["id"], key)
		}
	}
	for _, key := range []string{
		"nodeGenerationData", "derivedImmutableFrameData", "hideAuthor", "shapeWithTextType", "shapeUserHeight", "shapeTruncates",
		"connectorStart", "connectorEnd", "connectorLineStyle", "connectorStartCap", "connectorEndCap", "connectorControlPoints",
		"connectorBezierControlPoints", "connectorTextMidpoint", "connectorVersion", "connectorType",
	} {
		if _, found := source.FIG.RawNodeFields[key]; found {
			t.Fatalf("父层 %v 错误保存生成字段 %q", layer["id"], key)
		}
	}
}

func closeLabelBox(left, right generatedLabelBox) bool {
	return math.Abs(left.x-right.x) < 1e-12 && math.Abs(left.y-right.y) < 1e-12 &&
		math.Abs(left.width-right.width) < 1e-12 && math.Abs(left.height-right.height) < 1e-12
}
