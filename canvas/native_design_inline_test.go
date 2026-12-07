package canvas

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"reflect"
	"strconv"
	"strings"
	"testing"

	figcodec "github.com/godeps/gofig/codec"
)

func TestCanvasRenderInlineTextRoundTrip(t *testing.T) {
	s := inlineTestSession(t)
	input := `<Text name="Greeting" size={20} w={320} h={40} textAutoResize="none" color="black">{"\n"}A&amp; ` +
		`<Span fontSize={28} color="#f00" weight="bold">😀` +
		`<Span italic fill="#0000ff" letterSpacing="5%" lineHeight="125%" textDecoration="underline" ` +
		`textCase="upper" href=" https://example.org/ ">b</Span> C</Span>{"!"}` +
		`<Span size={28} color="red" fontWeight={700}>D</Span><Span size={20} color="#000">E</Span>{" \n"}</Text>`
	id := renderInlineTest(t, s, map[string]string{"jsx": input})
	document := reopenInlineTest(t, s.doc)
	node, found := document.Node(id)
	const wantText = "\nA& 😀b C!DE \n"
	if !found || node.Kind != "TEXT" || len(node.Children) != 0 || node.Text != wantText || node.Width != 320 {
		t.Fatalf("保存的图层 = %+v，期望真实文字 %q", node, wantText)
	}
	source, derived, err := document.TextData(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	want := []figcodec.TextStyleRange{
		{Start: 0, End: 4}, {Start: 4, End: 6, StyleID: 1}, {Start: 6, End: 7, StyleID: 2},
		{Start: 7, End: 9, StyleID: 1}, {Start: 9, End: 10}, {Start: 10, End: 11, StyleID: 1}, {Start: 11, End: 14},
	}
	if got := figcodec.TextStyleRanges(node.Text, source); !reflect.DeepEqual(got, want) {
		t.Fatalf("UTF-16 区间 = %v，期望 %v", got, want)
	}
	if len(figcodec.TextStyleTable(source)) != 2 {
		t.Fatalf("继承样式和重复样式应复用编号: %v", source)
	}
	_, styles, err := figcodec.NewStyleResolver(document).NativeTextRuns(t.Context(), node, source, derived, nil)
	if err != nil {
		t.Fatal(err)
	}
	outer, inner := styles[1], styles[2]
	if outer.Node.FontSize != 28 || outer.Weight != 700 || outer.Italic || len(outer.Fills) != 1 || outer.Fills[0].Color.R != 1 {
		t.Fatalf("外层样式错误: %+v", outer)
	}
	if inner.Node.FontSize != 28 || inner.Weight != 700 || !inner.Italic || len(inner.Fills) != 1 || inner.Fills[0].Color.B != 1 ||
		inner.Node.LetterSpacing != (figcodec.TextLength{Unit: "PERCENT", Value: 5}) ||
		inner.Node.LineHeight != (figcodec.TextLength{Unit: "PERCENT", Value: 125}) ||
		inner.Node.TextFormat.Case != "UPPER" || inner.Node.TextFormat.Decoration != "UNDERLINE" {
		t.Fatalf("内层样式错误: %+v", inner)
	}
	fields := figcodec.TextStyleTable(source)[2]
	if link, _ := fields["hyperlink"].(map[string]any); link["url"] != "https://example.org/" {
		t.Fatalf("链接没有写入 FIG: %v", link)
	}
}

func TestCanvasRenderMarkdownTextRoundTrip(t *testing.T) {
	t.Parallel()
	s := inlineTestSession(t)
	id := renderInlineTest(t, s, map[string]string{
		"jsx": `<Text markdown text="ignored" fontFamily="DejaVu Sans" italic
			style={{fontSize:"20px",fontWeight:600,color:"#123456"}} lineHeight={24} letterSpacing={1}
			w={240} h={160} x={12} y={7} textAutoResize="none">{` +
			strconv.Quote("\n    # 题😀\n    - **粗**\n      1. `码`\n\n    > *é*\n    ") + `}</Text>`,
	})
	doc := reopenInlineTest(t, s.doc)
	node, found := doc.Node(id)
	if !found || node.Text != "题😀\n粗\n码\né" || len(node.Children) != 0 ||
		node.FontFamily != "DejaVu Sans" || node.FontStyle != "SemiBold Italic" || node.FontSize != 20 ||
		node.LineHeight.Pixels(node.FontSize) != 24 || node.LetterSpacing.Pixels(node.FontSize) != 1 ||
		node.Width != 240 || node.Height != 160 || node.Transform[2] != 12 || node.Transform[5] != 7 {
		t.Fatalf("重开的 Markdown 图层 = %+v", node)
	}
	paints, err := doc.Fills(t.Context(), id)
	if err != nil || len(paints) != 1 || paints[0].Color.R != float32(0x12)/255 {
		t.Fatalf("Markdown 基础填充 = %v，错误 = %v", paints, err)
	}
	source, _, err := doc.TextData(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	wantRanges := []figcodec.TextStyleRange{
		{Start: 0, End: 4, StyleID: 1}, {Start: 4, End: 6, StyleID: 2},
		{Start: 6, End: 8, StyleID: 3}, {Start: 8, End: 9},
	}
	if got := figcodec.TextStyleRanges(node.Text, source); !reflect.DeepEqual(got, wantRanges) {
		t.Fatalf("UTF-16 样式区间 = %v，期望 %v", got, wantRanges)
	}
	table := figcodec.TextStyleTable(source)
	for styleID, family := range map[uint32]string{1: "DejaVu Sans", 2: "DejaVu Sans", 3: "Roboto Mono"} {
		row := table[styleID]
		font, _ := row["fontName"].(map[string]any)
		if font["family"] != family || font["style"] != "Bold Italic" || row["fillPaints"] != nil || row["letterSpacing"] != nil {
			t.Errorf("字符样式 %d 未沿用基础样式: %v", styleID, row)
		}
	}
	if table[1]["fontSize"] != float32(50) ||
		!reflect.DeepEqual(table[1]["lineHeight"], map[string]any{"units": "RAW", "value": float32(1.5)}) {
		t.Fatalf("标题字号或行高 = %v", table[1])
	}
	lines, _ := source["lines"].([]any)
	wantTypes := []string{"PLAIN", "UNORDERED_LIST", "ORDERED_LIST", "PLAIN"}
	wantLevels := []int32{0, 1, 2, 0}
	if len(lines) != len(wantTypes) {
		t.Fatalf("重开后的段落 = %v", lines)
	}
	for i, item := range lines {
		line, _ := item.(map[string]any)
		if line["lineType"] != wantTypes[i] || line["indentationLevel"] != wantLevels[i] {
			t.Errorf("段落 %d = %v", i, line)
		}
	}
}

func TestCanvasRenderMarkdownTextSources(t *testing.T) {
	t.Parallel()
	for _, test := range []struct{ name, jsx, want string }{
		{name: "text prop", jsx: `<Text markdown text={"\u00a0\t# Hé\n    body"}/>`, want: "Hé\nbody"},
		{name: "children win", jsx: `<Text markdown text="ignored">**Hé**</Text>`, want: "Hé"},
		{name: "empty markdown", jsx: `<Text markdown text="ignored">---</Text>`},
		{name: "aliases ignored", jsx: `<Text markdown characters="**Hé**"/>`},
		{name: "nonstring text ignored", jsx: `<Text markdown text={123}/>`},
		{name: "plain fallback", jsx: `<Text markdown={false} characters="**Hé**"/>`, want: "**Hé**"},
		{name: "plain with span", jsx: `<Text markdown={false}><Span italic>**Hé**</Span></Text>`, want: "**Hé**"},
	} {
		t.Run(test.name, func(t *testing.T) {
			s := inlineTestSession(t)
			id := renderInlineTest(t, s, map[string]string{"jsx": test.jsx})
			node, found := reopenInlineTest(t, s.doc).Node(id)
			if !found || node.Text != test.want {
				t.Fatalf("重开后的文字 = %q，期望 %q", node.Text, test.want)
			}
		})
	}
}

func TestCanvasRenderMarkdownTextRejectsElementChildren(t *testing.T) {
	t.Parallel()
	s := inlineTestSession(t)
	for _, child := range []string{"Span", "Paragraph", "Rectangle"} {
		t.Run(child, func(t *testing.T) {
			jsx := `<><Frame/><Text markdown><` + child + `/></Text></>`
			_, err := s.render(inlineTestArguments(t, map[string]string{"jsx": jsx}))
			if err == nil || !strings.Contains(err.Error(), "<Text markdown>") {
				t.Fatalf("含有 <%s> 的 Markdown 应被拒绝: %v", child, err)
			}
			page, _ := s.doc.Node(s.page)
			if len(page.Children) != 0 {
				t.Fatalf("失败后留下图层 %v", page.Children)
			}
		})
	}
}

func TestCanvasRenderInlineParagraphsRoundTrip(t *testing.T) {
	s := inlineTestSession(t)
	id := renderInlineTest(t, s, map[string]string{"jsx": `<Text w={360} h={160} textAutoResize="none">
		<Paragraph list="ordered" spacing={8} listSpacing={3} indent={12}><Span color="red">first😀</Span></Paragraph>
		<Paragraph list="unordered" level={2} spacing={8} listSpacing={3} indent={12}>nested{"\nnext"}</Paragraph>
		<Paragraph list="ordered">second</Paragraph>
		<Paragraph spacing={0}>plain</Paragraph>
		<Paragraph list="ordered"/>
	</Text>`})
	doc := reopenInlineTest(t, s.doc)
	node, _ := doc.Node(id)
	const wantText = "first😀\nnested\nnext\nsecond\nplain\n"
	if node.Kind != "TEXT" || node.Text != wantText || len(node.Children) != 0 {
		t.Fatalf("包含段落的图层 = %+v", node)
	}
	source, _, err := doc.TextData(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	ranges := figcodec.TextStyleRanges(node.Text, source)
	if len(ranges) != 2 || ranges[0] != (figcodec.TextStyleRange{Start: 0, End: 8, StyleID: 1}) {
		t.Fatalf("段落间的换行应延续最后一个字的样式: %v", ranges)
	}
	lines, _ := source["lines"].([]any)
	wantTypes := []string{"ORDERED_LIST", "UNORDERED_LIST", "UNORDERED_LIST", "ORDERED_LIST", "PLAIN", "ORDERED_LIST"}
	wantLevels := []int32{1, 2, 2, 1, 0, 1}
	wantStart := []bool{true, true, false, false, false, true}
	wantIDs := []int32{2, 2, 2, 0, 3, 0}
	if len(lines) != len(wantTypes) {
		t.Fatalf("段落数 = %d，期望 %d", len(lines), len(wantTypes))
	}
	for i, item := range lines {
		row, _ := item.(map[string]any)
		if row["lineType"] != wantTypes[i] || row["indentationLevel"] != wantLevels[i] ||
			row["isFirstLineOfList"] != wantStart[i] || row["styleId"] != wantIDs[i] {
			t.Errorf("段落 %d = %v", i, row)
		}
	}
	table := figcodec.TextStyleTable(source)
	if row := table[2]; row["paragraphSpacing"] != float32(8) || row["listSpacing"] != float32(3) ||
		row["paragraphIndent"] != float32(12) || row["fontName"] != nil || table[3]["paragraphSpacing"] != float32(0) {
		t.Fatalf("段落样式覆盖错误: %v", table)
	}
}

func TestCanvasRenderInlineTextPreservesExtendedStyleFields(t *testing.T) {
	s := inlineTestSession(t)
	id := renderInlineTest(t, s, map[string]string{
		"jsx": `<Text font="DejaVu Sans" w={320} h={50} textAutoResize="none" lineHeight={26}>` +
			`<Span fontFamily="Inter" lineHeight="auto" textDecoration="underline" textDecorationStyle="wavy" ` +
			`textDecorationColor="#123456" textDecorationThickness={2} textUnderlineOffset={3} ` +
			`textDecorationSkipInk={false} fontFeatures={{liga:false,ss01:true}} fontVariations={{wght:650}}>X</Span>` +
			`</Text>`,
	})
	doc := reopenInlineTest(t, s.doc)
	source, _, err := doc.TextData(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	row := figcodec.TextStyleTable(source)[1]
	checks := map[string]any{
		"fontName":       map[string]any{"family": "Inter", "style": "Regular", "postscript": ""},
		"lineHeight":     map[string]any{"units": "PERCENT", "value": float32(100)},
		"textDecoration": "UNDERLINE", "textDecorationStyle": "WAVY", "textDecorationSkipInk": false,
		"textDecorationThickness":    map[string]any{"units": "PIXELS", "value": float32(2)},
		"textUnderlineOffset":        map[string]any{"units": "PIXELS", "value": float32(3)},
		"fontVariantCommonLigatures": false, "toggledOnOTFeatures": []any{"SS01"},
		"fontVariations": []any{map[string]any{"axisName": "wght", "axisTag": uint32(0x77676874), "value": float32(650)}},
	}
	for key, expected := range checks {
		if !reflect.DeepEqual(row[key], expected) {
			t.Errorf("FIG 字符样式字段 %s = %v，期望 %v", key, row[key], expected)
		}
	}
	paints, _ := row["textDecorationFillPaints"].([]any)
	decoded, err := doc.DecodePaintPayload(t.Context(), paints)
	if err != nil || len(decoded) != 1 || decoded[0].Color.R != float32(0x12)/255 {
		t.Fatalf("FIG 装饰颜料 = %v, %v", decoded, err)
	}
}

func TestCanvasRenderInlineTextRespectsSelectionAndRollback(t *testing.T) {
	s := inlineTestSession(t)
	selected := renderInlineTest(t, s, map[string]string{"jsx": `<Frame name="Selected"/>`})
	other := renderInlineTest(t, s, map[string]string{"jsx": `<Frame name="Other"/>`})
	s.selection = []figcodec.ID{selected}
	s.spec.SelectionIDs = []string{selected.String()}
	for _, invalid := range []struct {
		name, jsx, parent string
	}{
		{name: "outside selection", jsx: `<Text>ok<Span>ok</Span></Text>`, parent: other.String()},
		{name: "span root", jsx: `<Span>outer</Span>`, parent: selected.String()},
		{name: "mixed", jsx: `<Text>outside<Paragraph>inside</Paragraph></Text>`, parent: selected.String()},
		{name: "paragraph under span", jsx: `<Text><Span><Paragraph>inside</Paragraph></Span></Text>`, parent: selected.String()},
		{name: "invalid level", jsx: `<Text><Paragraph level={2}>inside</Paragraph></Text>`, parent: selected.String()},
		{name: "layer inside text", jsx: `<><Text><Span>ok</Span></Text><Text><Span><Rectangle/></Span></Text></>`, parent: selected.String()},
	} {
		t.Run(invalid.name, func(t *testing.T) {
			args := inlineTestArguments(t, map[string]string{"jsx": invalid.jsx, "parent_id": invalid.parent})
			if _, err := s.render(args); err == nil {
				t.Fatalf("错误接受了 %s", invalid.jsx)
			}
			for _, id := range []figcodec.ID{selected, other} {
				n, _ := s.doc.Node(id)
				if len(n.Children) != 0 {
					t.Fatalf("失败后容器 %s 遗留文字 %v", id, n.Children)
				}
			}
		})
	}
	id := renderInlineTest(t, s, map[string]string{
		"jsx": `<Text text="fallback"><Span/></Text>`, "parent_id": selected.String(),
	})
	node, _ := s.doc.Node(id)
	if node.Parent != selected || node.Text != "" || node.Kind != "TEXT" {
		t.Fatalf("空内联文字和所选父图层应原样保留: %+v", node)
	}
}

func inlineTestSession(t *testing.T) *nativeSession {
	t.Helper()
	doc, err := figcodec.NewDocument(t.Context(), "Inline text")
	if err != nil {
		t.Fatal(err)
	}
	return &nativeSession{ctx: t.Context(), doc: doc, page: doc.Pages()[0], backend: Native{Font: "DejaVu Sans"}}
}

func inlineTestArguments(t *testing.T, props map[string]string) jsontext.Value {
	t.Helper()
	args, err := json.Marshal(props)
	if err != nil {
		t.Fatal(err)
	}
	return args
}

func renderInlineTest(t *testing.T, s *nativeSession, props map[string]string) figcodec.ID {
	t.Helper()
	reply, err := s.render(inlineTestArguments(t, props))
	if err != nil {
		t.Fatal(err)
	}
	var result struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal([]byte(reply.Text), &result); err != nil {
		t.Fatal(err)
	}
	id, err := figcodec.ParseID(result.ID)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func reopenInlineTest(t *testing.T, doc *figcodec.Document) *figcodec.Document {
	t.Helper()
	var output bytes.Buffer
	if err := doc.Write(t.Context(), &output); err != nil {
		t.Fatal(err)
	}
	archive, err := figcodec.OpenArchive(bytes.NewReader(output.Bytes()), int64(output.Len()))
	if err != nil {
		t.Fatal(err)
	}
	if doc, err = figcodec.OpenDocument(t.Context(), archive); err != nil {
		t.Fatal(err)
	}
	return doc
}
