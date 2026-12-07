package canvas

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"math"
	"os"
	"reflect"
	"strings"
	"testing"
	"unicode/utf16"

	figcodec "github.com/godeps/gofig/codec"
)

func TestNativeGetJSXSavedFixture(t *testing.T) {
	file, err := os.Open("../testdata/fixtures/gold-preview.fig")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		t.Fatal(err)
	}
	archive, err := figcodec.OpenArchive(file, info.Size())
	if err != nil {
		t.Fatal(err)
	}
	doc, err := figcodec.OpenDocument(t.Context(), archive)
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct{ name, id, tag string }{
		{"闭合矢量", "1:37", "Vector"},
		{"开放描边", "1:72", "Vector"},
		{"独立文本", "1:42", "Text"},
		{"镜像多边形", "1:1681", "Polygon"},
	} {
		t.Run(test.name, func(t *testing.T) {
			id, err := figcodec.ParseID(test.id)
			if err != nil {
				t.Fatal(err)
			}
			source, found := doc.Node(id)
			if !found {
				t.Fatalf("测试稿缺少 %s", id)
			}
			page := source
			for page.HasParent && page.Kind != "CANVAS" {
				page, _ = doc.Node(page.Parent)
			}
			s := nativeSession{ctx: t.Context(), doc: doc, page: page.ID}
			got := readNativeJSXTest(t, &s, test.id)
			parsed, err := parseDesignJSX(got.JSX)
			if err != nil || got.ID != test.id || got.Name != source.Name ||
				parsed.tag != test.tag || parsed.props["name"] != source.Name || got.TotalLength != 0 || got.Truncated {
				t.Fatalf("原稿 JSX %s: %s, %v", id, got.JSX, err)
			}
			switch test.tag {
			case "Vector":
				paths, ok := parsed.props["paths"].([]any)
				if !ok || len(paths) != 1 {
					t.Fatalf("矢量应保留一条路径: %s", got.JSX)
				}
				path := paths[0].(map[string]any)
				data := path["data"].(string)
				if test.id == "1:72" {
					if path["windingRule"] != "NONE" || strings.Contains(data, "Z") || parsed.props["stroke"] == nil && parsed.props["strokes"] == nil {
						t.Fatalf("开放路径不应添加闭合边或丢失描边: %s", got.JSX)
					}
				} else if path["windingRule"] == "NONE" || !strings.HasSuffix(data, "Z") {
					t.Fatalf("闭合路径及绕行规则缺失: %s", got.JSX)
				}
			case "Text":
				if parsed.text != source.Text || parsed.props["weight"] != "medium" || parsed.props["font"] == "" {
					t.Fatalf("正文和字体不符: %s", got.JSX)
				}
			case "Polygon":
				rotation, ok := parsed.props["rotate"].(float64)
				if parsed.props["points"] != float64(3) || parsed.props["flipX"] != true ||
					parsed.props["visible"] != false || !ok || math.Abs(rotation) != 180 {
					t.Fatalf("点数、镜像或可见性不符: %s", got.JSX)
				}
			}
		})
	}
}

func TestNativeGetJSXRoundTrip(t *testing.T) {
	doc, err := figcodec.NewDocument(t.Context(), "JSX")
	if err != nil {
		t.Fatal(err)
	}
	s := nativeSession{ctx: t.Context(), doc: doc, page: doc.Pages()[0], backend: Native{Font: "DejaVu Sans"}}
	source := `<Frame name="&lt;Box &amp; &quot;Demo&quot;&gt;" w={360} h={160} overflow="visible">
		<Line name="Divider" w={30} h={0} rotate={90} stroke="#f40" strokeWidth={3} strokeAlign="center" strokeCap="round" strokeDash={[5,3]} />
		<Star name="Star" w={42} h={34} points={7} innerRadius={0.6} rounded={2} strokes={[{color:"#d49",opacity:0.6,weight:2},{color:"#5f6",visible:false,weight:2}]} fills={[
			{type:"GRADIENT_LINEAR",color:{r:0,g:0,b:0,a:1},opacity:0.7,visible:true,gradientStops:[{position:0,color:{r:1,g:0,b:0,a:0.5}},{position:1,color:{r:0,g:1,b:0,a:1}}],gradientTransform:[[0.5,0.2,0.4],[0,1,0]]},
			{type:"SOLID",color:{r:0.217,g:0.1,b:0.7,a:0.6},opacity:0.4,visible:false}
		]} />
		<Polygon w={27} h={39} points={6} bg="#09f" flipX />
		<Vector w={40} h={45} bg="#1848ab" paths={[
			{windingRule:"EVENODD",data:"M0 0L40 0L40 40L0 40Z M8 8L20 8L20 20L8 20Z"},
			{windingRule:"NONE",data:"M1 2C3 4 5 6 7 8L11 12"}
		]} />
		<Text w={100} h={35} font="DejaVu Sans" size={17} weight="bold" textAutoResize="none" textAlign="right" lineHeight={21} color="#124816">{"  <b>{x}</b> & \"literal\"\n😀  "}</Text>
	</Frame>`
	id := renderNativeJSXTest(t, &s, source)
	original := writeReopenNativeJSXTest(t, s.doc)
	s.doc, s.layout = original, nil
	before := readNativeJSXTest(t, &s, id)
	if strings.Contains(before.JSX, "<b>") || !strings.Contains(before.JSX, "&lt;Box &amp; &#34;Demo&#34;&gt;") {
		t.Fatalf("用户内容未按 JSX 转义: %s", before.JSX)
	}
	copyID := renderNativeJSXTest(t, &s, before.JSX)
	s.doc, s.layout = writeReopenNativeJSXTest(t, s.doc), nil
	after := readNativeJSXTest(t, &s, copyID)
	a, err := parseDesignJSX(before.JSX)
	if err != nil {
		t.Fatal(err)
	}
	b, err := parseDesignJSX(after.JSX)
	if err != nil {
		t.Fatal(err)
	}
	if len(a.children) != 5 || a.children[4].text != "  <b>{x}</b> & \"literal\"\n😀  " ||
		a.children[1].props["points"] != float64(7) || !reflect.DeepEqual(a, b) {
		t.Fatalf("保存重开并重新导入改变了 JSX:\n%s\n%s", before.JSX, after.JSX)
	}
	line, star, vector := a.children[0], a.children[1], a.children[3]
	fills := star.props["fills"].([]any)
	gradient, solid := fills[0].(map[string]any), fills[1].(map[string]any)
	paths := vector.props["paths"].([]any)
	if line.props["rotate"] != float64(90) || line.props["strokeCap"] != "round" ||
		!reflect.DeepEqual(line.props["strokeDash"], []any{float64(5), float64(3)}) ||
		gradient["type"] != "GRADIENT_LINEAR" || !reflect.DeepEqual(gradient["gradientTransform"], []any{
		[]any{0.5, 0.2, 0.4}, []any{float64(0), float64(1), float64(0)},
	}) || solid["visible"] != false || len(star.props["strokes"].([]any)) != 2 ||
		len(paths) != 2 || paths[0].(map[string]any)["windingRule"] != "EVENODD" ||
		paths[1].(map[string]any)["data"] != "M1 2C3 4 5 6 7 8L11 12" {
		t.Fatalf("几何或颜料元数据缺失: %s", before.JSX)
	}
}

func TestNativeGetJSXLayout(t *testing.T) {
	ctx := t.Context()
	doc, err := figcodec.NewDocument(ctx, "布局")
	if err != nil {
		t.Fatal(err)
	}
	page := doc.Pages()[0]
	frame, err := doc.AddLayer(ctx, figcodec.LayerSpec{Parent: page, Kind: "FRAME",
		Bounds: figcodec.Bounds{Width: 240, Height: 120}})
	if err != nil {
		t.Fatal(err)
	}
	layout := figcodec.StackLayout{Direction: "HORIZONTAL", PrimarySize: "FIXED", CounterSize: "FIXED",
		Gap: 8, Padding: [4]float32{10, 12, 10, 12}, Align: "CENTER", Justify: "SPACE_BETWEEN"}
	if err := doc.SetStackLayout(ctx, frame, layout); err != nil {
		t.Fatal(err)
	}
	create := func(x float32) figcodec.ID {
		t.Helper()
		id, err := doc.AddLayer(ctx, figcodec.LayerSpec{Parent: frame, Kind: "RECTANGLE",
			Bounds: figcodec.Bounds{X: x, Y: 15, Width: 60, Height: 25}})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	child, absolute := create(12), create(48)
	if err := doc.SetStackChild(ctx, child, new(float32(2)), nil); err != nil {
		t.Fatal(err)
	}
	if err := doc.SetStackChildAlign(ctx, child, "STRETCH"); err != nil {
		t.Fatal(err)
	}
	if err := doc.SetStackChild(ctx, absolute, nil, new(true)); err != nil {
		t.Fatal(err)
	}
	s := nativeSession{ctx: ctx, doc: writeReopenNativeJSXTest(t, doc), page: page}
	got := readNativeJSXTest(t, &s, frame.String())
	parsed, err := parseDesignJSX(got.JSX)
	if err != nil || len(parsed.children) != 2 {
		t.Fatalf("无法读取布局和子层: %s, %v", got.JSX, err)
	}
	for name, expected := range map[string]any{
		"flex": "row", "gap": float64(8), "py": float64(10), "px": float64(12),
		"items": "center", "justify": "between", "w": float64(240), "h": float64(120),
	} {
		if parsed.props[name] != expected {
			t.Errorf("Frame %s = %v, 预期 %v", name, parsed.props[name], expected)
		}
	}
	a, b := parsed.children[0].props, parsed.children[1].props
	if a["grow"] != float64(2) || a["h"] != "fill" || a["x"] != nil || a["y"] != nil ||
		b["position"] != "absolute" || b["x"] != float64(48) || b["y"] != float64(15) {
		t.Fatalf("参与布局与绝对定位的子层属性不符: %s", got.JSX)
	}
}

func TestNativeGetJSXResponseLimitAndPath(t *testing.T) {
	doc, err := figcodec.NewDocument(t.Context(), "JSX")
	if err != nil {
		t.Fatal(err)
	}
	page := doc.Pages()[0]
	s := nativeSession{ctx: t.Context(), doc: doc, page: page}
	addText := func(text string) string {
		t.Helper()
		id, err := doc.AddLayer(t.Context(), figcodec.LayerSpec{
			Parent: page, Kind: "TEXT", Name: "计量", Bounds: figcodec.Bounds{Width: 90, Height: 20},
			Text: text, FontFamily: "DejaVu Sans", FontStyle: "Regular", FontSize: 16, TextAutoResize: "NONE",
		})
		if err != nil {
			t.Fatal(err)
		}
		return id.String()
	}
	baseID := addText("marker")
	base := readNativeJSXTest(t, &s, baseID)
	prefix, suffix, ok := strings.Cut(base.JSX, "marker")
	if !ok || base.Truncated || base.TotalLength != 0 {
		t.Fatalf("短响应不应包含截断元数据: %+v", base)
	}
	units := func(value string) int { return len(utf16.Encode([]rune(value))) }
	text := strings.Repeat("中", nativeJSXLimit-units(prefix)-1) + strings.Repeat("😀", 1_000)
	largeID := addText(text)
	large := readNativeJSXTest(t, &s, largeID)
	if !large.Truncated || large.TotalLength != units(prefix+text+suffix) ||
		units(large.JSX) != nativeJSXLimit || !strings.HasSuffix(large.JSX, "�") {
		t.Fatalf("UTF-16 边界错误: length=%d truncated=%t totalLength=%d", units(large.JSX), large.Truncated, large.TotalLength)
	}
	args, err := json.Marshal(map[string]string{"id": baseID, "path": "/forbidden/output.jsx"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.tool("get_jsx", jsontext.Value(args)); err == nil || strings.Contains(err.Error(), "forbidden") {
		t.Fatalf("文件输出应被拒绝且不回显路径: %v", err)
	}

	layer, err := doc.AddLayer(t.Context(), figcodec.LayerSpec{Parent: page, Kind: "BOOLEAN_OPERATION",
		Bounds: figcodec.Bounds{Width: 30, Height: 30}})
	if err != nil {
		t.Fatal(err)
	}
	args, err = json.Marshal(map[string]string{"id": layer.String()})
	if err != nil {
		t.Fatal(err)
	}
	if reply := readNativeJSXTest(t, &s, layer.String()); reply.JSX != "" || reply.ID != layer.String() {
		t.Fatalf("未定义 JSX 标签的图层应返回空源码：%+v", reply)
	}
}

func readNativeJSXTest(t *testing.T, s *nativeSession, id string) nativeJSXReply {
	t.Helper()
	args, err := json.Marshal(map[string]string{"id": id})
	if err != nil {
		t.Fatal(err)
	}
	revision := s.revision
	reply, err := s.tool("get_jsx", jsontext.Value(args))
	if err != nil {
		t.Fatal(err)
	}
	if s.revision != revision {
		t.Fatal("get_jsx 修改了画布版本")
	}
	var result nativeJSXReply
	if err := json.Unmarshal([]byte(reply.Text), &result); err != nil {
		t.Fatal(err)
	}
	return result
}

func renderNativeJSXTest(t *testing.T, s *nativeSession, source string) string {
	t.Helper()
	args, err := json.Marshal(map[string]string{"jsx": source})
	if err != nil {
		t.Fatal(err)
	}
	reply, err := s.tool("render", jsontext.Value(args))
	if err != nil {
		t.Fatal(err)
	}
	var result struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal([]byte(reply.Text), &result); err != nil || result.ID == "" {
		t.Fatalf("render 未返回图层: %s, %v", reply.Text, err)
	}
	return result.ID
}

func writeReopenNativeJSXTest(t *testing.T, doc *figcodec.Document) *figcodec.Document {
	t.Helper()
	var data bytes.Buffer
	if err := doc.Write(t.Context(), &data); err != nil {
		t.Fatal(err)
	}
	archive, err := figcodec.OpenArchive(bytes.NewReader(data.Bytes()), int64(data.Len()))
	if err != nil {
		t.Fatal(err)
	}
	reopened, err := figcodec.OpenDocument(t.Context(), archive)
	if err != nil {
		t.Fatal(err)
	}
	return reopened
}
