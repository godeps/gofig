package canvas

import (
	"bytes"
	"encoding/json/v2"
	"image"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	figcodec "github.com/godeps/gofig/codec"
	figpreview "github.com/godeps/gofig/preview"
	figrender "github.com/godeps/gofig/render"
)

func newDesignTestSession(t *testing.T, backend Native) *nativeSession {
	t.Helper()
	doc, err := figcodec.NewDocument(t.Context(), "设计页面")
	if err != nil {
		t.Fatal(err)
	}
	return &nativeSession{ctx: t.Context(), doc: doc, page: doc.Pages()[0], backend: backend}
}

func renderDesignTest(t *testing.T, s *nativeSession, jsx string) []figcodec.ID {
	t.Helper()
	args, err := json.Marshal(map[string]string{"jsx": jsx})
	if err != nil {
		t.Fatal(err)
	}
	reply, err := s.render(args)
	if err != nil || reply.Error != "" {
		t.Fatalf("render: %v %s", err, reply.Error)
	}
	var result struct {
		IDs []string `json:"ids"`
	}
	if err := json.Unmarshal([]byte(reply.Text), &result); err != nil || len(result.IDs) == 0 {
		t.Fatalf("render 没有返回有效根图层: %v %s", err, reply.Text)
	}
	ids := make([]figcodec.ID, len(result.IDs))
	for i, value := range result.IDs {
		ids[i], err = figcodec.ParseID(value)
		if err != nil {
			t.Fatal(err)
		}
	}
	return ids
}

func reopenDesignTest(t *testing.T, doc *figcodec.Document) *figcodec.Document {
	t.Helper()
	var saved bytes.Buffer
	if err := doc.Write(t.Context(), &saved); err != nil {
		t.Fatal(err)
	}
	archive, err := figcodec.OpenArchive(bytes.NewReader(saved.Bytes()), int64(saved.Len()))
	if err != nil {
		t.Fatal(err)
	}
	reopened, err := figcodec.OpenDocument(t.Context(), archive)
	if err != nil {
		t.Fatal(err)
	}
	return reopened
}

func TestRenderStaticJSXRootClippingFIGRoundTrip(t *testing.T) {
	t.Parallel()
	s := newDesignTestSession(t, Native{})
	roots := renderDesignTest(t, s, `<><Frame name="Inserted"><View name="Nested"/></Frame>
		<View name="Alias"/><Frame name="Visible" overflow="visible"/>
		<Frame name="Null" overflow={null}/><Frame name="Target" x={23} y={31}/><View name="Hidden target"/>
	</>`)
	replaced := renderInlineTest(t, s, map[string]string{
		"jsx": `<><Frame name="Replacement"/><View name="Replacement sibling"/></>`, "replace_id": roots[4].String(),
	})
	hidden := renderInlineTest(t, s, map[string]string{
		"jsx": `<View name="Hidden replacement" overflow="hidden"/>`, "replace_id": roots[5].String(),
	})
	doc := reopenDesignTest(t, s.doc)
	page, _ := doc.Node(s.page)
	if len(page.Children) != 7 || page.Children[4] != replaced || page.Children[6] != hidden {
		t.Fatalf("重开后的图层顺序 = %v", page.Children)
	}
	for i, want := range []bool{true, true, false, false, false, false, true} {
		node, _ := doc.Node(page.Children[i])
		if node.Kind != "FRAME" || node.ClipsContent != want {
			t.Errorf("%s 裁切 = %v，期望 %v", node.Name, node.ClipsContent, want)
		}
	}
	inserted, _ := doc.Node(roots[0])
	nested, found := doc.Node(inserted.Children[0])
	if !found || nested.ClipsContent {
		t.Fatalf("子 View 应沿用默认溢出: %+v", nested)
	}
	for _, id := range page.Children[4:6] {
		node, _ := doc.Node(id)
		if node.Transform[2] != 23 || node.Transform[5] != 31 {
			t.Fatalf("替换图层位置 = %v", node.Transform)
		}
	}
}

func TestRenderStaticJSXShapeFIGRoundTrip(t *testing.T) {
	s := newDesignTestSession(t, Native{})
	ids := renderDesignTest(t, s, `<Line name="斜边" x={21} y={34} width={60} h={0} rotation={90}
	  stroke="rgba(0, 0, 255, .5)" borderWidth={6} strokeCap="round" strokeDash={[4, 2]} />
	<Star width={50} height={50} pointCount={7} innerRadius={0.6} cornerRadius={2}
	  cornerSmoothing={.4} fill="rebeccapurple"/>
	<Polygon points={3} width={80} h={60} fill="#00AA00" />
	<Vector x={8} y={3} width={150} d="M10 12 h80 v80 h-80z M28 30 h40 v40 h-40z"
	  fillRule="evenodd" bg="#f00" />
	<Vector name="曲线" x={5} y={9} d="M10 20 Q30 60 50 20 T90 20" stroke="navy"
	  strokeWidth={2} strokeAlign="center" />`)
	doc := reopenDesignTest(t, s.doc)
	line, _ := doc.Node(ids[0])
	if line.Kind != "LINE" || line.Width != 60 || line.Height != 0 || line.StrokeWeight != 6 ||
		line.Transform[2] != 21 || line.Transform[5] != 34 || math.Abs(float64(line.Transform[0])) > 1e-6 || line.Transform[3] != 1 {
		t.Fatalf("线段 FIG 参数有误: %+v", line)
	}
	linePaint, err := doc.Strokes(t.Context(), line.ID)
	if err != nil || len(linePaint) != 1 || linePaint[0].Color.B != 1 || linePaint[0].Color.A*linePaint[0].Opacity != .5 {
		t.Fatalf("线段原生描边有误: %+v %v", linePaint, err)
	}
	for i, kind := range []string{"STAR", "REGULAR_POLYGON"} {
		node, _ := doc.Node(ids[i+1])
		path, err := node.PolygonOutline()
		if err != nil || node.Kind != kind || len(path.Commands) == 0 || path.Commands[len(path.Commands)-1] != 0 {
			t.Fatalf("缺少 %s 的原生封闭轮廓: %+v %v", kind, node, err)
		}
		if i == 0 && (node.PointCount != 7 || node.StarInnerRadius != .6 || node.Radius != 2 || node.CornerSmoothing != .4) ||
			i == 1 && (node.PointCount != 3 || len(path.Commands) != 28) {
			t.Fatalf("几何参数保存有误: %+v %x", node, path.Commands)
		}
	}
	vector, _ := doc.Node(ids[3])
	network, err := doc.VectorNetwork(t.Context(), vector.ID)
	if err != nil || network == nil || len(network.Vertices) != 8 || len(network.Segments) != 8 || len(network.Regions) != 1 ||
		len(network.Regions[0].Loops) != 2 || network.Vertices[0].X != 10 || network.Vertices[0].Y != 0 ||
		network.Regions[0].WindingRule != "EVENODD" || vector.Transform[2] != 8 || vector.Transform[5] != 15 ||
		vector.Width != 150 || vector.Height != 80 {
		t.Fatalf("矢量的显式宽度或局部轮廓有误: %+v %+v %v", vector, network, err)
	}
	paths, err := doc.Geometry(t.Context(), vector.ID, false)
	if err != nil || len(paths) != 1 || paths[0].WindingRule != "EVENODD" || len(paths[0].Commands) != 92 {
		t.Fatalf("FIG Blob 未保存两个环: %+v %v", paths, err)
	}
	curve, _ := doc.Node(ids[4])
	network, err = doc.VectorNetwork(t.Context(), curve.ID)
	if err != nil || network == nil || len(network.Regions) != 0 || len(network.Segments) != 2 ||
		curve.Width != 80 || curve.Height != 40 || curve.Transform[2] != 15 || curve.Transform[5] != 9 {
		t.Fatalf("开放二次曲线的紧包围盒有误: %+v %+v %v", curve, network, err)
	}
	frame, err := figpreview.Frame(t.Context(), doc, s.page, figpreview.Viewport{
		Bounds: figcodec.Bounds{Width: 200, Height: 200}, Width: 200, Height: 200,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(frame.Draws) != 5 || !frame.Draws[0].FittedLine || !slices.Equal(frame.Draws[0].StrokeDashes, []float32{4, 2}) ||
		frame.Draws[0].StrokeCap != "ROUND" || frame.Draws[0].ARGB != 0x800000ff ||
		frame.Draws[1].Op != figrender.Path || !frame.Draws[3].EvenOdd ||
		len(frame.Draws[4].Encoded) == 0 && frame.Draws[4].Op != figrender.Path {
		t.Fatalf("没有生成原生 FIG 绘制指令: %+v", frame.Draws)
	}
}

func TestRenderStaticJSXPaintAndTypographyFIGRoundTrip(t *testing.T) {
	s := newDesignTestSession(t, Native{Font: "DejaVu Sans"})
	ids := renderDesignTest(t, s, `return (
		<Frame name="Card" style={{width:"180px", height:90, backgroundColor:"red"}}
		  fill="transparent" borderColor="hsl(120 100% 25%)" borderWidth={3}>
		  <Text x={6} width={80} font="DejaVu Sans" style={{fontSize:"20px", fontWeight:700, color:"rgb(20 30 40 / 50%)"}}
		    italic textAlignHorizontal="center_align" textVerticalAlignment="bottom" textAutoResize="height"
		    lineHeight="125%" letterSpacing={-1.25} fontFeatures={{liga:false, tnum:true}} textDecoration="underline"
		    dir="rtl" maxLines={2} paragraphSpacing={6} textCase="upper"> A &amp; {["中", 2, null, false, "\uD83D\uDE00"]} </Text>
		  <Rectangle fills={["transparent", {type:"SOLID", color:"#ff000080", opacity:.75},
		    {type:"GRADIENT_LINEAR", gradientTransform:[[0,1,0],[-1,0,1]],
		      gradientStops:[{position:0,color:"blue"},{position:1,color:{r:0,g:1,b:0,a:.5}}]}]}
		    roundedTL={5} roundedBR={3} constraints={{horizontal:"max",vertical:"center"}}
		    minW={10} maxH={40} visible={false} locked/>
		</Frame>
	);`)
	doc := reopenDesignTest(t, s.doc)
	first, _ := doc.Node(ids[0])
	fills, err := doc.Fills(t.Context(), first.ID)
	if err != nil || len(fills) != 0 || first.Width != 180 || first.Height != 90 || !first.ClipsContent || first.StrokeWeight != 3 {
		t.Fatalf("根 Frame 尺寸或透明覆盖有误: %+v, %+v, %v", first, fills, err)
	}
	text, _ := doc.Node(first.Children[0])
	if text.Text != " A & 中2😀 " || text.Width != 80 || text.FontFamily != "DejaVu Sans" || text.FontStyle != "Bold Italic" ||
		text.FontSize != 20 || text.TextFormat.Horizontal != "CENTER" || text.TextFormat.Vertical != "BOTTOM" ||
		text.TextFormat.AutoResize != "HEIGHT" || text.TextFormat.Decoration != "UNDERLINE" || text.TextFormat.Direction != "RTL" ||
		!text.TextFormat.Truncate || text.TextFormat.MaxLines != 2 || text.TextFormat.Case != "UPPER" ||
		text.LineHeight.Pixels(text.FontSize) != 25 || text.LetterSpacing.Pixels(text.FontSize) != -1.25 ||
		text.ParagraphSpacing != 6 || !slices.Contains(text.FontFeatures, figcodec.FontFeature{Tag: "TNUM", Enabled: true}) ||
		!slices.Contains(text.FontFeatures, figcodec.FontFeature{Tag: "LIGA", Enabled: false}) {
		t.Fatalf("文字原生属性有误: %+v", text)
	}
	textFills, err := doc.Fills(t.Context(), text.ID)
	if err != nil || len(textFills) != 1 || textFills[0].Opacity*textFills[0].Color.A != .5 {
		t.Fatalf("文字填充有误: %+v %v", textFills, err)
	}
	rect, _ := doc.Node(first.Children[1])
	if rect.Visible || !rect.Locked || rect.ResolvedCornerRadii() != [4]float32{5, 0, 3, 0} || !rect.IndependentCorners ||
		rect.HorizontalConstraint != "MAX" || rect.VerticalConstraint != "CENTER" || rect.SizeLimits.MinWidth == nil ||
		*rect.SizeLimits.MinWidth != 10 || rect.SizeLimits.MaxHeight == nil || *rect.SizeLimits.MaxHeight != 40 {
		t.Fatalf("矩形原生属性有误: %+v", rect)
	}
	fills, err = doc.Fills(t.Context(), rect.ID)
	if err != nil || len(fills) != 2 || fills[0].Opacity*fills[0].Color.A != .75 || fills[1].Gradient == nil ||
		fills[1].Gradient.Transform != [6]float32{0, 1, 0, -1, 0, 1} || fills[1].Gradient.Stops[1].Color.A != .5 {
		t.Fatalf("多层颜料原生数据有误: %+v %v", fills, err)
	}
}

func TestRenderStaticJSXTextGrowOnlyWrapsInStack(t *testing.T) {
	s := newDesignTestSession(t, Native{Font: "DejaVu Sans"})
	ids := renderDesignTest(t, s, `<Text grow={1}>文字</Text>
	  <Text width={30}>固定宽度</Text><Text width={30} height={0} textAutoResize="none">零高</Text>`)
	doc := reopenDesignTest(t, s.doc)
	for i, expected := range []string{"WIDTH_AND_HEIGHT", "HEIGHT", "NONE"} {
		node, _ := doc.Node(ids[i])
		if node.TextFormat.AutoResize != expected || i == 2 && node.Height != 0 {
			t.Fatalf("文字图层 %d 的文本框模式或高度不符: %+v", i, node)
		}
	}
}

func TestRenderStaticJSXVectorPathBoundaries(t *testing.T) {
	s := newDesignTestSession(t, Native{})
	ids := renderDesignTest(t, s, `<Vector d="M20 50 A25 25 0 0 1 70 50 z" fill="red"/>
	<Vector d="M20 20 L60 20 60 40" fill="blue"/>
	<Vector paths={[{windingRule:"NONE",data:"M3 5 Q13 15 23 5"}]} stroke="#000"/>`)
	doc := reopenDesignTest(t, s.doc)
	arc, _ := doc.Node(ids[0])
	if arc.Width != 50 || math.Abs(float64(arc.Height-25)) > 1e-4 || arc.Transform[2] != 20 || arc.Transform[5] != 25 {
		t.Fatalf("SVG 弧线的真实边界不符: %+v", arc)
	}
	network, err := doc.VectorNetwork(t.Context(), ids[1])
	if err != nil || network == nil || len(network.Segments) != 2 || len(network.Regions) != 1 || len(network.Regions[0].Loops[0]) != 2 {
		t.Fatalf("隐式填充不应关闭可编辑的路径: %+v %v", network, err)
	}
	paths, err := doc.Geometry(t.Context(), ids[1], false)
	if err != nil || len(paths) != 1 || paths[0].Commands[len(paths[0].Commands)-1] != 0 {
		t.Fatalf("SVG 开放路径缺少隐式闭合轮廓: %+v %v", paths, err)
	}
	network, err = doc.VectorNetwork(t.Context(), ids[2])
	if err != nil || network == nil || len(network.Segments) != 1 || len(network.Regions) != 0 {
		t.Fatalf("FIG API NONE 必须保留无填充的开放路径: %+v %v", network, err)
	}
}

func TestRenderStaticJSXRejectsInvalidTreeAtomically(t *testing.T) {
	s := newDesignTestSession(t, Native{Font: "DejaVu Sans"})
	before := s.doc.NodeCount()
	for _, bad := range []string{
		`<Polygon points={2}/>`, `<Star points={3.3}/>`, `<Star innerRadius={1.1}/>`,
		`<Vector d="M0 0 L1,"/>`, `<Vector d="M0 0 A 4 4 0 2 0 5 5"/>`, `<Vector d="M,0 0"/>`,
		`<Vector paths={[{data:"m0 0 h4",windingRule:"NONZERO"}]}/>`, `<Vector d="M0 0" paths={[]}/>`,
		`<Rectangle fills={["bad color"]}/>`, `<Frame style={{margin:4}}/>`, `<Frame margin={4}/>`,
		`<Text fontSize={-2}>bad</Text>`, `<Line w={80} stroke="#000" strokeDash={[3, -1]}/>`,
		`<Rectangle strokes={[{color:"red",weight:1},{color:"blue",weight:2}]}/>`,
	} {
		jsx := `<><Frame name="Valid first layer"/>` + bad + `</>`
		args, err := json.Marshal(map[string]string{"jsx": jsx})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.render(args); err == nil {
			t.Fatalf("无效 JSX 未被拒绝: %s", bad)
		}
		if s.doc.NodeCount() != before || s.revision != 0 {
			t.Fatalf("失败的静态树留下了部分修改: %s", bad)
		}
	}
	for _, source := range []string{
		`<Frame w={4 + 2}/>`, `<Frame style={{"\u005f_proto__":{}}}/>`, `<Frame/><!-- 注释 -->`,
		`<Text>{[1,,2]}</Text>`, `<Text>{--2}</Text>`, `<Text>{2}. </Text>/*`,
		"return\n<Frame/>", strings.Repeat("<>", 70) + strings.Repeat("</>", 70),
	} {
		if _, err := parseDesignJSX(source); err == nil {
			t.Fatalf("非法静态语法未被拒绝: %.128s", source)
		}
	}
}

func TestRenderStaticJSXStackAndChildDeclarationsPersist(t *testing.T) {
	s := newDesignTestSession(t, Native{Font: "DejaVu Sans"})
	tree, err := parseDesignJSX(`<Frame width={180} flex="horizontal" wrap rowGap={11} gap={7}
		padding={10} px={12} pt={5} justifyContent="space-between" alignItems="end" flow="RTL">
		<Text w="fill" h="fill" minW={40}>Wrapped words</Text>
		<Rect left={19} top={12} position="absolute" />
	</Frame>`)
	if err != nil {
		t.Fatal(err)
	}
	// 纯 Go 验证 FIG 布局字段。Yoga 的真实摆放由原生测试覆盖。
	add := func(parent figcodec.ID, tree designElement) figcodec.ID {
		t.Helper()
		if tree.tag == "Rect" {
			tree.tag = "Rectangle"
		}
		spec, err := s.designLayer(s.doc, parent, tree)
		if err != nil {
			t.Fatal(err)
		}
		id, err := s.doc.AddLayer(t.Context(), spec)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	root := add(s.page, tree)
	textID, absID := add(root, tree.children[0]), add(root, tree.children[1])
	doc := reopenDesignTest(t, s.doc)
	frame, _ := doc.Node(root)
	if frame.Stack.Direction != "HORIZONTAL" || frame.Stack.PrimarySize != "FIXED" ||
		frame.Stack.CounterSize != "RESIZE_TO_FIT" || !frame.Stack.Wrap || frame.Stack.Gap != 7 || frame.Stack.CrossGap != 11 ||
		frame.Stack.Padding != [4]float32{5, 12, 10, 12} || frame.Stack.Align != "MAX" || frame.Stack.Justify != "SPACE_BETWEEN" || frame.Stack.Flow != "RTL" {
		t.Fatalf("重开后栈布局字段有误: %+v", frame.Stack)
	}
	text, _ := doc.Node(textID)
	absolute, _ := doc.Node(absID)
	if text.LayoutGrow != 1 || text.LayoutAlign != "STRETCH" || text.TextFormat.AutoResize != "HEIGHT" ||
		text.SizeLimits.MinWidth == nil || *text.SizeLimits.MinWidth != 40 ||
		!absolute.LayoutAbsolute || absolute.Transform[2] != 19 || absolute.Transform[5] != 12 {
		t.Fatalf("重开后子图层自动布局有误: %+v %+v", text, absolute)
	}
}

func TestRenderStaticJSXNativeImageAndEffectsFIGRoundTrip(t *testing.T) {
	s := newDesignTestSession(t, Native{})
	var photo bytes.Buffer
	if err := png.Encode(&photo, image.NewNRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	s.assets = []nativeAsset{{Bytes: photo.Bytes(), Info: nativeAssetInfo{ImageHash: "registered"}}}
	id := renderDesignTest(t, s, `<Frame w={50} h={50} fill={{type:"IMAGE", imageHash:"registered", imageScaleMode:"CROP",
	  imageTransform:[[0.5,0,0.25],[0,0.5,0.25]], imageAdjustments:{exposure:.375,temperature:-.25,vibrance:.5}, opacity:.8}}
	  effects={[{type:"DROP_SHADOW", radius:4, offset:{x:2,y:3}, color:"rgba(0,0,0,.5)"}]}
	  shadow="inset 0 1px 2px #ffffff, 0 0 transparent" blur={2}/>`)[0]
	doc := reopenDesignTest(t, s.doc)
	fills, err := doc.Fills(t.Context(), id)
	if err != nil || len(fills) != 1 || fills[0].ImageMode != "CROP" || fills[0].Opacity != .8 ||
		fills[0].ImageTransform == nil || *fills[0].ImageTransform != [6]float32{.5, 0, .25, 0, .5, .25} {
		t.Fatalf("未保存原生图片裁切声明: %+v %v", fills, err)
	}
	data, err := doc.Image(t.Context(), fills[0].ImageHash)
	if err != nil || !bytes.Equal(data, photo.Bytes()) {
		t.Fatalf("完整 FIG 内嵌图片数据有误: %v", err)
	}
	want := figcodec.ImageAdjustments{Exposure: .375, Temperature: -.25, Vibrance: .5}
	if fills[0].ImageAdjustments != want {
		t.Fatalf("保存后调色参数 %v", fills[0].ImageAdjustments)
	}
	s.doc, s.assets, s.layout = doc, nil, nil
	// 重新打开后只能从归档取得导出的图片身份。
	jsx := readNativeJSXTest(t, s, id.String())
	copyID := renderDesignTest(t, s, jsx.JSX)[0]
	resaved := reopenDesignTest(t, s.doc)
	copied, err := resaved.Fills(t.Context(), copyID)
	if err != nil || len(copied) != 1 || copied[0].ImageHash != fills[0].ImageHash || copied[0].ImageAdjustments != want {
		t.Fatalf("get_jsx 后重绘的图片与调色值 %v / %v", copied, err)
	}
	if exe := os.Getenv("GOFIG_TEST_TS_WORKER"); exe != "" {
		// 发布版输出的阴影 helper 不是静态输入语法，单独读取图片属性。
		element, err := parseDesignJSX(jsx.JSX)
		if err != nil {
			t.Fatal(err)
		}
		paintJSON, err := json.Marshal(element.props["fills"])
		if err != nil {
			t.Fatal(err)
		}
		imageOnly := renderDesignTest(t, s, "<Rectangle w={50} h={50} fills={"+string(paintJSON)+"}/>")[0]
		file := filepath.Join(t.TempDir(), "adjustments.fig")
		if err := os.WriteFile(file, writeMutationFIG(t, s), 0600); err != nil {
			t.Fatal(err)
		}
		ref, _, err := (Local{Executable: exe}).Open(t.Context(), Spec{RunID: "image-controls", InputPath: file, OutputDir: t.TempDir(), SelectionIDs: []string{imageOnly.String()}, MaxSteps: 8})
		if err != nil {
			t.Fatal(err)
		}
		defer ref.Close()
		args, _ := json.Marshal(map[string]string{"id": imageOnly.String()})
		reply, err := ref.Do(Command{Action: "tool", Name: "get_jsx", Args: args})
		var got nativeJSXReply
		if err != nil || reply.Error != "" || json.Unmarshal([]byte(reply.Text), &got) != nil {
			t.Fatalf("TS 读取候选图片失败 %v / %s", err, reply.Text)
		}
		node, err := parseDesignJSX(got.JSX)
		if err != nil {
			t.Fatal(err)
		}
		layers, _ := node.props["fills"].([]any)
		if len(layers) != 1 {
			t.Fatalf("TS 导出图片填充 %v", node.props)
		}
		layer, _ := layers[0].(map[string]any)
		controls, _ := layer["imageAdjustments"].(map[string]any)
		if controls["exposure"] != .375 || controls["temperature"] != -.25 || controls["vibrance"] != .5 || layer["imageHash"] != copied[0].ImageHash {
			t.Fatalf("TS 导出调色或原图身份错误 %v", layer)
		}
	}
	effects, err := figcodec.NewStyleResolver(doc).Effects(t.Context(), id)
	if err != nil || len(effects) != 3 || effects[0].Kind != "DROP_SHADOW" || effects[0].Color.A != .5 ||
		effects[0].X != 2 || effects[0].Y != 3 || effects[1].Kind != "INNER_SHADOW" ||
		effects[2].Kind != "FOREGROUND_BLUR" || effects[2].Radius != 2 {
		t.Fatalf("原生效果顺序、类型或参数有误: %+v %v", effects, err)
	}
}
