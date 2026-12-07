package canvas

import (
	"encoding/json/v2"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	figcodec "github.com/godeps/gofig/codec"
)

const designBindingFixtureJSX = `<Frame name="Bound JSX" w={300} h={240} mode={[]}>
	<Rectangle name="Shape" w={80} h={40} bg="#FF0000" stroke="#00FF00" strokeWidth={2}
		bind={{"fills/0/color":"1:3","strokes/0/color":"1:3",width:"1:73",opacity:"1:73",visible:"1:747"}} />
	<Text name="String" w={150} h={40} y={50} textAutoResize="none" bind={{text:"1:747",fontSize:"1:73"}}>Fallback</Text>
	<Text name="Number" w={150} h={40} y={100} textAutoResize="none" bind={{text:"1:73"}}>Fallback</Text>
	<Text name="Rich" w={150} h={40} y={150} textAutoResize="none" bind={{text:"1:747"}}>a<Span color="#ff1122">bc</Span>d</Text>
	<Rectangle name="No-op" w={20} h={20} y={200} bg="#000000" bind={{width:12,visible:false,text:null}} />
</Frame>`

func TestCanvasRenderLiteralBindingsFIGRoundTrip(t *testing.T) {
	t.Parallel()
	s := bindingFixtureSession(t, "gold-preview.fig")
	root := renderDesignTest(t, s, designBindingFixtureJSX)[0]
	assertReopenedDesignBindings(t, reopenDesignTest(t, s.doc), root)
}

func assertReopenedDesignBindings(t *testing.T, doc *figcodec.Document, root figcodec.ID) {
	t.Helper()
	frame, found := doc.Node(root)
	if !found || len(frame.Children) != 5 {
		t.Fatalf("重开后绑定图层的结构 = %+v", frame)
	}
	children := frame.Children
	shape, _ := doc.Node(children[0])
	if shape.Width != 24 || shape.Height != 40 || shape.Opacity != 1 || !shape.Visible {
		t.Fatalf("重开后保存的标量和可见性 = %+v", shape)
	}
	raw := reopenedDesignFields(t, doc, shape.ID)
	assertDesignBindingIDs(t, raw, map[string]string{
		"fills/0/color": "1:3", "strokes/0/color": "1:3", "width": "1:73", "opacity": "1:73", "visible": "1:747",
	})
	for _, field := range []string{"fillPaints", "strokePaints"} {
		paint := raw[field].([]any)[0].(map[string]any)
		wantColor := map[string]any{"r": float32(1), "g": float32(1), "b": float32(1), "a": float32(1)}
		alias, _ := figcodec.ParsePropertyBinding(field, paint["colorVar"].(map[string]any))
		if !reflect.DeepEqual(paint["color"], wantColor) || alias.Reference.Key != "309597cc79582813865d705981904aab5709be5e" ||
			alias.Reference.Version != "290407:24243" {
			t.Errorf("%s 的源颜色或别名 = %v", field, paint)
		}
	}
	assertDesignBindingExpressions(t, raw, map[string]string{"WIDTH": "", "OPACITY": "MULTIPLY", "VISIBLE": "IS_TRUTHY"})

	for i, check := range []struct {
		text, variable, conversion string
	}{
		{text: "Badge-lg", variable: "1:747"},
		{text: "24", variable: "1:73", conversion: "STRINGIFY"},
		{text: "Badge-lg", variable: "1:747"},
	} {
		id := children[i+1]
		node, _ := doc.Node(id)
		source, _, err := doc.TextData(t.Context(), id)
		if err != nil || source["characters"] != check.text || node.Text != check.text {
			t.Fatalf("文字图层 %s 的源文本 = %v / %v", node.Name, source, err)
		}
		raw := reopenedDesignFields(t, doc, id)
		ids := map[string]string{"text": check.variable}
		expressions := map[string]string{"TEXT_DATA": check.conversion}
		if i == 0 {
			ids["fontSize"], expressions["FONT_SIZE"] = "1:73", ""
			if node.FontSize != 24 {
				t.Errorf("保存的绑定字号 = %v", node.FontSize)
			}
		}
		assertDesignBindingIDs(t, raw, ids)
		assertDesignBindingExpressions(t, raw, expressions)
		if i == 2 {
			want := []figcodec.TextStyleRange{{Start: 0, End: 1}, {Start: 1, End: 3, StyleID: 1}, {Start: 3, End: 8}}
			if ranges := figcodec.TextStyleRanges(node.Text, source); !reflect.DeepEqual(ranges, want) {
				t.Errorf("绑定后的字符覆盖 = %v，期望 %v", ranges, want)
			}
		}
	}
	none := reopenedDesignFields(t, doc, children[4])
	if none["pluginData"] != nil || none["variableConsumptionMap"] != nil || none["parameterConsumptionMap"] != nil {
		t.Errorf("非字符串绑定生成了元数据: %v", none)
	}
	if rootFields := reopenedDesignFields(t, doc, root); rootFields["variableModeBySetMap"] != nil {
		t.Errorf("空 mode 数组生成了原生模式: %v", rootFields["variableModeBySetMap"])
	}
	resolver := figcodec.NewStyleResolver(doc)
	got, err := resolver.QueryVariableBindings(t.Context(), shape)
	if err != nil || got["fills/0/color"]["variableId"] != "1:3" || got["width"]["resolvedValue"] != float32(24) ||
		got["visible"]["variableId"] != "1:747" || got["width"]["modeId"] == nil {
		t.Errorf("重开的绑定查询或模式元数据 = %v / %v", got, err)
	}
}

func TestCanvasRenderLiteralBindingRules(t *testing.T) {
	t.Parallel()
	s := bindingFixtureSession(t, "gold-preview.fig")
	before := s.doc.NodeCount()
	for _, tc := range []struct {
		name, jsx, message string
	}{
		{name: "unknown ID", jsx: `<Rectangle bind={{width:"1:999999"}}/>`, message: "not found"},
		{name: "noncanonical ID", jsx: `<Rectangle bind={{width:"01:73"}}/>`, message: "not found"},
		{name: "collection ID", jsx: `<Rectangle bind={{width:"1:2"}}/>`, message: "not found"},
		{name: "wrong type", jsx: `<Rectangle bind={{width:"1:3"}}/>`, message: "Cannot bind COLOR"},
		{name: "unknown field", jsx: `<Rectangle bind={{w:"1:73"}}/>`, message: "Unknown binding field"},
		{name: "missing paint", jsx: `<Rectangle fills={[]} bind={{"fills/0/color":"1:3"}}/>`, message: "out of range"},
		{name: "missing stop", jsx: `<Rectangle bg="#fff" bind={{"fills/0/gradientStops/0/color":"1:3"}}/>`, message: "Gradient stop"},
		{name: "visibility float", jsx: `<Rectangle bind={{visible:"1:73"}}/>`, message: "Cannot bind FLOAT"},
		{name: "span bind", jsx: `<Text><Span bind={{text:"1:747"}}>a</Span></Text>`, message: "unsupported prop"},
		{name: "nonempty mode", jsx: `<Rectangle mode={["Default"]}/>`, message: "mode requires"},
		{name: "helper call", jsx: `<Text bind={{text:ref("name")}}>a</Text>`, message: "Invalid static Design JSX"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cmd := Command{Action: "tool", Name: "render", Args: inlineTestArguments(t, map[string]string{
				"jsx": "<><Rectangle name=\"Rollback\"/>" + tc.jsx + "</>",
			})}
			reply, err := s.Do(cmd)
			if err != nil || !strings.Contains(reply.Error, tc.message) {
				t.Fatalf("预期 %q，实际 %q / %v", tc.message, reply.Error, err)
			}
			if s.doc.NodeCount() != before || s.revision != 0 {
				t.Fatalf("失败的绑定留下了图层或版本")
			}
		})
	}
}

func TestCanvasRenderLiteralPaintBindingPaths(t *testing.T) {
	t.Parallel()
	s := bindingFixtureSession(t, "gold-preview.fig")
	ids := renderDesignTest(t, s, `<>
		<Rectangle fills={[{type:"GRADIENT_LINEAR", color:{r:0,g:0,b:0,a:1}, visible:true, opacity:1,
			gradientTransform:[[1,0,0],[0,1,0]],
			gradientStops:[{position:0,color:{r:1,g:0,b:0,a:1}},{position:1,color:{r:0,g:0,b:0,a:1}}]}]}
			bind={{"fills/0/gradientStops/1/color":"1:3"}} />
		<Rectangle bg="#FF0000" bind={{"fills/00/color":"1:3"}} />
		<Rectangle bind={12} mode={[]} />
	</>`)
	doc := reopenDesignTest(t, s.doc)
	gradient := reopenedDesignFields(t, doc, ids[0])
	assertDesignBindingIDs(t, gradient, map[string]string{"fills/0/gradientStops/1/color": "1:3"})
	paint := gradient["fillPaints"].([]any)[0].(map[string]any)
	stops, _ := paint["stopsVar"].([]any)
	if len(stops) != 2 {
		t.Fatalf("保存的渐变变量锚点 = %v", stops)
	}
	first, last := stops[0].(map[string]any), stops[1].(map[string]any)
	color, _ := last["color"].(map[string]any)
	alias, _ := last["colorVar"].(map[string]any)
	binding, err := figcodec.ParsePropertyBinding("color", alias)
	if first["colorVar"] != nil || color["g"] != float32(1) || err != nil ||
		binding.Reference.Key != "309597cc79582813865d705981904aab5709be5e" {
		t.Errorf("渐变锚点的源颜色和别名 = %v / %v", stops, err)
	}
	alternate := reopenedDesignFields(t, doc, ids[1])
	assertDesignBindingIDs(t, alternate, map[string]string{"fills/00/color": "1:3"})
	paint = alternate["fillPaints"].([]any)[0].(map[string]any)
	if paint["colorVar"] != nil || paint["color"].(map[string]any)["g"] != float32(1) {
		t.Errorf("带前导零的路径应保存解析后的颜色和原声明: %v", paint)
	}
	noop := reopenedDesignFields(t, doc, ids[2])
	if noop["pluginData"] != nil || noop["variableModeBySetMap"] != nil {
		t.Errorf("非对象 bind 或空 mode 生成了元数据: %v", noop)
	}
}

func TestCanvasRenderLiteralBindingLocalGUID(t *testing.T) {
	t.Parallel()
	s := bindingFixtureSession(t, "variable-override-precedence.fig")
	id := renderDesignTest(t, s, `<Text bind={{text:"9:1461"}}>Fallback</Text>`)[0]
	doc := reopenDesignTest(t, s.doc)
	node, _ := doc.Node(id)
	raw := reopenedDesignFields(t, doc, id)
	assertDesignBindingIDs(t, raw, map[string]string{"text": "9:1461"})
	data := figcodec.PropertyVariableEntries(raw)["TEXT_DATA"]
	binding, err := figcodec.ParsePropertyBinding("TEXT_DATA", data)
	if err != nil || binding.Reference.GUID == nil || binding.Reference.GUID.String() != "9:1461" ||
		binding.Reference.Key != "" || node.Text != "Button-sm" {
		t.Fatalf("本地 GUID 绑定或保存文字 = %v / %q / %v", data, node.Text, err)
	}
}

func bindingFixtureSession(t *testing.T, fixture string) *nativeSession {
	t.Helper()
	path := filepath.Join("..", "testdata", "fixtures", fixture)
	s := &nativeSession{ctx: t.Context(), spec: Spec{InputPath: path, OutputDir: t.TempDir(), MaxSteps: 30},
		backend: Native{Font: "Inter"}, previewed: -1}
	if err := s.openDocument(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	if err := s.selectPage(); err != nil {
		t.Fatal(err)
	}
	return s
}

func assertDesignBindingIDs(t *testing.T, fields map[string]any, want map[string]string) {
	t.Helper()
	entries, _ := fields["pluginData"].([]any)
	for _, raw := range entries {
		entry, _ := raw.(map[string]any)
		if entry["pluginID"] != "open-pencil" || entry["key"] != "boundVariables" {
			continue
		}
		var got map[string]string
		err := json.Unmarshal([]byte(entry["value"].(string)), &got)
		if err != nil || !maps.Equal(got, want) {
			t.Fatalf("绑定 ID = %v / %v，期望 %v", got, err, want)
		}
		return
	}
	t.Fatalf("重开的图层缺少绑定 ID 元数据: %v", fields)
}

func assertDesignBindingExpressions(t *testing.T, raw map[string]any, want map[string]string) {
	t.Helper()
	if !reflect.DeepEqual(raw["variableConsumptionMap"], raw["parameterConsumptionMap"]) {
		t.Errorf("原生消费表不匹配: %v / %v", raw["variableConsumptionMap"], raw["parameterConsumptionMap"])
	}
	bindings := figcodec.PropertyVariableEntries(raw)
	if len(bindings) != len(want) {
		t.Fatalf("属性消费表 = %v，期望 %v", bindings, want)
	}
	for field, function := range want {
		binding, err := figcodec.ParsePropertyBinding(field, bindings[field])
		value, _ := bindings[field]["value"].(map[string]any)
		expression, _ := value["expressionValue"].(map[string]any)
		got, _ := expression["expressionFunction"].(string)
		if err != nil || got != function || binding.Reference.Key == "" || binding.Reference.Version == "" {
			t.Errorf("%s 绑定引用或表达式 = %v / %v，期望 %q", field, bindings[field], err, function)
		}
	}
}

func openBoundDesignArtifact(t *testing.T, path string) *figcodec.Document {
	t.Helper()
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = file.Close() })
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
	return doc
}
