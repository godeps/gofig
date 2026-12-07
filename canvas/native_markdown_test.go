package canvas

import (
	"encoding/json/v2"
	"reflect"
	"slices"
	"testing"
	"unicode/utf16"

	figcodec "github.com/godeps/gofig/codec"
)

func TestNativeSetTextMarkdownFIGRoundTrip(t *testing.T) {
	t.Parallel()
	s := inlineTestSession(t)
	s.spec.MaxSteps = 4
	id := addMarkdownTestLayer(t, s, "NONE")
	s.selection = []figcodec.ID{id}
	s.spec.SelectionIDs = []string{id.String()}
	const markdown = "# 一😀\n## Two\n### Three\n" +
		"a \\*literal\\* &amp; \\&amp; *i* ***both*** ~s~ ~~strike~~ ` \\* &amp; ` " +
		"[**link**](<https://example.test/a_(b)?x=1&amp;y=2>) [manual][ref] [click](javasc&#x72;ipt&colon;alert\\(1\\))\n" +
		"- outer\n  - inner\n1. ordered\n\n> said *still*\n\n[ref]: ../guide"
	const characters = "一😀\nTwo\nThree\n" +
		"a *literal* & &amp; i both s strike \\* &amp; link manual click\n" +
		"outer\ninner\nordered\nsaid still"
	reply := runMarkdownCommand(t, s, markdownCommand(t, id, markdown, true))
	var result map[string]string
	if err := json.Unmarshal([]byte(reply.Text), &result); err != nil || result["text"] != characters || result["id"] != id.String() {
		t.Fatalf("set_text = %s, %v", reply.Text, err)
	}
	if s.revision != 1 || s.literalEdit {
		t.Fatalf("Markdown 修改后的会话版本 = %d，普通文字标志 = %v", s.revision, s.literalEdit)
	}
	s.doc = reopenInlineTest(t, s.doc)
	node, found := s.doc.Node(id)
	if !found || node.Text != characters || node.FontSize != 24 || node.FontStyle != "Medium" ||
		node.FontFamily != "Inter" || node.Width != 400 || node.Height != 160 {
		t.Fatalf("重开后的文字图层 = %+v", node)
	}
	source, derived, err := s.doc.TextData(t.Context(), id)
	if err != nil || derived["characters"] == "old" {
		t.Fatalf("重开后的文字或派生数据无效: %v / %v", derived, err)
	}
	table := figcodec.TextStyleTable(source)
	ranges := figcodec.TextStyleRanges(node.Text, source)
	units := utf16.Encode([]rune(node.Text))
	styled := make(map[string]map[string]any)
	for _, span := range ranges {
		if span.StyleID != 0 {
			styled[string(utf16.Decode(units[span.Start:span.End]))] = table[span.StyleID]
		}
	}
	if ranges[0] != (figcodec.TextStyleRange{Start: 0, End: 4, StyleID: 1}) {
		t.Fatalf("标题区间未覆盖完整 UTF-16 字符与换行: %v", ranges)
	}
	for _, check := range []struct {
		text, font, face, decoration, link string
		size                               float32
		heading                            bool
	}{
		{text: "一😀\n", font: "Inter", face: "Bold", size: 60, heading: true},
		{text: "Two\n", font: "Inter", face: "Bold", size: 36, heading: true},
		{text: "Three\n", font: "Inter", face: "Bold", heading: true},
		{text: "i", font: "Inter", face: "Medium Italic"},
		{text: "both", font: "Inter", face: "Bold Italic"},
		{text: "s", font: "Inter", face: "Medium", decoration: "STRIKETHROUGH"},
		{text: "strike", font: "Inter", face: "Medium", decoration: "STRIKETHROUGH"},
		{text: "\\* &amp;", font: "Roboto Mono", face: "Medium"},
		{text: "link", font: "Inter", face: "Bold", link: "https://example.test/a_(b)?x=1&y=2"},
		{text: "manual", font: "Inter", face: "Medium", link: "../guide"},
		{text: "said still", font: "Inter", face: "Medium Italic"},
	} {
		row := styled[check.text]
		font, _ := row["fontName"].(map[string]any)
		size, _ := row["fontSize"].(float32)
		decoration, _ := row["textDecoration"].(string)
		link, _ := row["hyperlink"].(map[string]any)
		url, _ := link["url"].(string)
		lineHeight := row["lineHeight"]
		if font["family"] != check.font || font["style"] != check.face || size != check.size ||
			decoration != check.decoration || url != check.link ||
			check.heading && !reflect.DeepEqual(lineHeight, map[string]any{"units": "RAW", "value": float32(1.5)}) ||
			!check.heading && lineHeight != nil {
			t.Errorf("%q 的原生字符样式 = %v", check.text, row)
		}
		delete(styled, check.text)
	}
	if len(styled) != 0 {
		t.Fatalf("不应写入其他字符覆盖: %v", styled)
	}
	lines, _ := source["lines"].([]any)
	wantTypes := []string{"PLAIN", "PLAIN", "PLAIN", "PLAIN", "UNORDERED_LIST", "UNORDERED_LIST", "ORDERED_LIST", "PLAIN"}
	wantLevels := []int32{0, 0, 0, 0, 1, 2, 1, 0}
	if len(lines) != len(wantTypes) {
		t.Fatalf("保存后的段落数据 = %v", lines)
	}
	for index, item := range lines {
		line := item.(map[string]any)
		if line["lineType"] != wantTypes[index] || line["indentationLevel"] != wantLevels[index] ||
			line["isFirstLineOfList"] != (wantLevels[index] != 0) {
			t.Errorf("段落 %d = %v", index, line)
		}
	}

	// 列表段落可以再次通过 Markdown 修改，旧的字符覆盖和列表必须一并清除。
	runMarkdownCommand(t, s, markdownCommand(t, id, "", true))
	s.doc = reopenInlineTest(t, s.doc)
	source, _, err = s.doc.TextData(t.Context(), id)
	if err != nil || source["characters"] != "" || source["lines"] != nil || len(figcodec.TextStyleTable(source)) != 0 {
		t.Fatalf("清空后仍有旧字符或段落: %v / %v", source, err)
	}
}

func TestNativeSetTextMarkdownSameCharactersAndLiteralMode(t *testing.T) {
	t.Parallel()
	s := inlineTestSession(t)
	s.spec.MaxSteps = 4
	id := addMarkdownTestLayer(t, s, "NONE")
	runMarkdownCommand(t, s, markdownCommand(t, id, "old", false))
	runMarkdownCommand(t, s, markdownCommand(t, id, "**old**", true))
	source, _, err := reopenInlineTest(t, s.doc).TextData(t.Context(), id)
	if err != nil || source["characters"] != "old" || len(figcodec.TextStyleTable(source)) != 1 || s.revision != 1 {
		t.Fatalf("同字修改未保存字符覆盖: %v / %v", source, err)
	}
	runMarkdownCommand(t, s, markdownCommand(t, id, "*literal*", false))
	node, _ := s.doc.Node(id)
	if node.Text != "*literal*" {
		t.Fatalf("关闭 Markdown 时文字 = %q", node.Text)
	}
}

func TestNativeSetTextMarkdownRollsBackAfterResizeError(t *testing.T) {
	t.Parallel()
	s := inlineTestSession(t)
	s.spec.MaxSteps = 4
	id := addMarkdownTestLayer(t, s, "WIDTH_AND_HEIGHT")
	s.selection = []figcodec.ID{id}
	s.spec.SelectionIDs = []string{id.String()}
	before, cached, err := s.doc.TextData(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	// 编码成功之后的实时尺寸计算需要本测试会话未配置的 Skia。
	reply, err := s.Do(markdownCommand(t, id, "# New *word*", true))
	if err != nil || reply.Error == "" {
		t.Fatalf("预期自动尺寸失败: %v / %s", err, reply.Error)
	}
	s.doc = reopenInlineTest(t, s.doc)
	node, _ := s.doc.Node(id)
	source, derived, err := s.doc.TextData(t.Context(), id)
	if err != nil || node.Text != "old" || s.revision != 0 || !reflect.DeepEqual(source, before) || !reflect.DeepEqual(derived, cached) {
		t.Fatalf("自动尺寸失败后事务留有修改: %q / %v / %v", node.Text, source, err)
	}
}

func TestNativeSetTextMarkdownDescriptor(t *testing.T) {
	t.Parallel()
	tools := nativeToolDefinitions()
	index := slices.IndexFunc(tools, func(tool Tool) bool { return tool.Name == "set_text" })
	if index < 0 {
		t.Fatal("缺少 set_text 工具")
	}
	properties := tools[index].Parameters["properties"].(map[string]any)
	schema := properties["markdown"].(map[string]any)
	if schema["type"] != "boolean" || schema["const"] != nil || schema["description"] == nil {
		t.Fatalf("Markdown 参数定义 = %v", schema)
	}
}

func TestNativeMarkdownBlocks(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name, markdown, want string
		levels               []int32
	}{
		{name: "HTML", markdown: "See <b>this</b>.\n\n<div>\nOne<br>two\n</div>\n\n<!-- note -->\n\nend", want: "See this.\nOne\ntwo\nend"},
		{name: "inert HTML", markdown: "<div>a<script>secret()</script><style>p{}</style></div>\n\n<pre>  indented</pre>", want: "a\n  indented"},
		{name: "break and table", markdown: "a  \nb\n\n---\n\n| x | y |\n|---|---|\n| 1 | 2 |", want: "a\nb\nx\ty\n1\t2"},
		{name: "nested-only list", markdown: "-\n  - child", want: "\nchild", levels: []int32{1, 2}},
		{name: "empty list item", markdown: "- \n- next", want: "\nnext", levels: []int32{1, 1}},
		{name: "code and soft break", markdown: "a\r\nb\n\n```\n  const a = 1\n\n```", want: "a\nb\n  const a = 1\n"},
		{name: "image alt", markdown: "![an *image*](example.png)", want: "an image"},
		{name: "empty"},
	} {
		t.Run(test.name, func(t *testing.T) {
			parsed := readNativeMarkdown(test.markdown, figcodec.Node{FontSize: 24, FontStyle: "Medium"})
			if got := parsed.text.String(); got != test.want {
				t.Fatalf("文字 = %q，期望 %q", got, test.want)
			}
			var levels []int32
			for _, paragraph := range parsed.paragraphs {
				if paragraph.Level != 0 {
					levels = append(levels, paragraph.Level)
				}
			}
			if !slices.Equal(levels, test.levels) {
				t.Fatalf("列表层级 = %v，期望 %v", levels, test.levels)
			}
		})
	}
}

func addMarkdownTestLayer(t *testing.T, s *nativeSession, autoResize string) figcodec.ID {
	t.Helper()
	id, err := s.doc.AddLayer(t.Context(), figcodec.LayerSpec{
		Parent: s.page, Kind: "TEXT", Text: "old", FontFamily: "Inter", FontStyle: "Medium", FontSize: 24,
		Bounds: figcodec.Bounds{Width: 400, Height: 160}, TextAutoResize: autoResize,
	})
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func markdownCommand(t *testing.T, id figcodec.ID, markdown string, enabled bool) Command {
	t.Helper()
	args, err := json.Marshal(map[string]any{"id": id.String(), "text": markdown, "markdown": enabled})
	if err != nil {
		t.Fatal(err)
	}
	return Command{Action: "tool", Name: "set_text", Args: args}
}

func runMarkdownCommand(t *testing.T, s *nativeSession, cmd Command) Reply {
	t.Helper()
	reply, err := s.Do(cmd)
	if err != nil || reply.Error != "" {
		t.Fatalf("set_text 失败: %v / %s", err, reply.Error)
	}
	return reply
}
