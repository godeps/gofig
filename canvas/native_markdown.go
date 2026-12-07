package canvas

import (
	"bufio"
	"bytes"
	"errors"
	"html"
	"net/url"
	"strings"
	"unicode"
	"unicode/utf8"

	figcodec "github.com/godeps/gofig/codec"
	figpreview "github.com/godeps/gofig/preview"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	gfm "github.com/yuin/goldmark/extension/ast"
	goldhtml "github.com/yuin/goldmark/renderer/html"
	goldtext "github.com/yuin/goldmark/text"
)

func (s *nativeSession) setMarkdownText(id figcodec.ID, markdown string) (Reply, error) {
	node, _ := s.doc.Node(id)
	if node.Kind != "TEXT" && node.Kind != "TEXT_PATH" {
		return Reply{}, errors.New("Markdown requires a text layer.")
	}
	if len(markdown) > 1<<20 || !utf8.ValidString(markdown) || strings.ContainsRune(markdown, 0) {
		return Reply{}, errors.New("Markdown text is invalid or too long.")
	}
	view := figpreview.NewLayoutView(s.doc, s.backend.Renderer)
	node, err := view.ReflowInput(s.ctx, node)
	if err != nil {
		return Reply{}, err
	}
	parsed := readNativeMarkdown(markdown, node)
	characters := parsed.text.String()
	if err := s.doc.EditWithConnectorRouting(s.ctx, s.canEdit, func(doc *figcodec.Document) error {
		if err := s.editablePathText(doc, node); err != nil {
			return err
		}
		live, err := doc.ReplaceInlineText(s.ctx, id, characters, parsed.runs, parsed.paragraphs)
		if err != nil || !live {
			// 当前实时排版不能测量的字符样式或段落仍保留原有边界。
			return err
		}
		return s.resizeText(doc, id)
	}); err != nil {
		return Reply{}, err
	}
	s.revision++
	s.literalEdit = false
	return marshalNativeReply(map[string]string{"id": id.String(), "text": characters})
}

type nativeMarkdown struct {
	result       designInlineText
	source       []byte
	size, weight float32
}

// 字符样式和段落约定来自 OpenPencil 的 design/packages/core/src/text/markdown.ts。
func readNativeMarkdown(markdown string, node figcodec.Node) *designInlineText {
	weight, _ := figcodec.RecordedFontFace(node.FontFamily, node.FontStyle, nil)
	reader := nativeMarkdown{
		source: []byte(strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(markdown)),
		size:   node.FontSize,
		weight: float32(weight),
	}
	engine := goldmark.New(goldmark.WithExtensions(extension.GFM))
	root := engine.Parser().Parse(goldtext.NewReader(reader.source))
	reader.blocks(root, figcodec.InlineTextStyle{}, figcodec.InlineTextParagraph{}, 0)
	return &reader.result
}

func (m *nativeMarkdown) beginParagraph(paragraph figcodec.InlineTextParagraph) {
	if len(m.result.paragraphs) != 0 {
		// 段落分隔符沿用前一段末尾的字符样式。
		m.result.append("\n", m.result.last)
	}
	m.result.last = figcodec.InlineTextStyle{}
	m.result.paragraphs = append(m.result.paragraphs, paragraph)
}

func (m *nativeMarkdown) appendText(text string, style figcodec.InlineTextStyle, paragraph figcodec.InlineTextParagraph) {
	first := true
	for line := range strings.SplitSeq(text, "\n") {
		if !first {
			m.beginParagraph(paragraph)
		}
		m.result.append(line, style)
		first = false
	}
}

func (m *nativeMarkdown) blocks(parent ast.Node, style figcodec.InlineTextStyle, paragraph figcodec.InlineTextParagraph, depth int) {
	for child := parent.FirstChild(); child != nil; child = child.NextSibling() {
		m.block(child, style, paragraph, depth)
	}
}

func (m *nativeMarkdown) block(node ast.Node, style figcodec.InlineTextStyle, paragraph figcodec.InlineTextParagraph, depth int) {
	switch n := node.(type) {
	case *ast.Paragraph, *ast.TextBlock:
		m.beginParagraph(paragraph)
		m.phrasing(node, style, paragraph)
	case *ast.Heading:
		style.Weight = new(float32(700))
		style.LineHeight = new(figcodec.TextLength{Unit: "PERCENT", Value: 150})
		switch n.Level {
		case 1:
			style.Size = new(m.size * 2.5)
		case 2:
			style.Size = new(m.size * 1.5)
		}
		m.beginParagraph(paragraph)
		m.phrasing(node, style, paragraph)
	case *ast.Blockquote:
		style.Italic = new(true)
		m.blocks(node, style, paragraph, depth)
	case *ast.List:
		m.list(n, style, paragraph, depth)
	case *ast.CodeBlock, *ast.FencedCodeBlock:
		m.beginParagraph(paragraph)
		words := string(node.Lines().Value(m.source))
		m.appendText(strings.TrimSuffix(words, "\n"), m.codeStyle(style), paragraph)
	case *gfm.Table:
		for row := node.FirstChild(); row != nil; row = row.NextSibling() {
			m.beginParagraph(paragraph)
			for cell := row.FirstChild(); cell != nil; cell = cell.NextSibling() {
				if cell != row.FirstChild() {
					m.result.append("\t", style)
				}
				m.phrasing(cell, style, paragraph)
			}
		}
	case *ast.HTMLBlock:
		raw := n.Lines().Value(m.source)
		if n.HasClosure() {
			raw = append(raw, n.ClosureLine.Value(m.source)...)
		}
		if words := strings.Trim(markdownHTMLWords(string(raw)), "\n"); words != "" {
			m.beginParagraph(paragraph)
			m.appendText(words, style, paragraph)
		}
	}
}

func (m *nativeMarkdown) list(
	list *ast.List,
	style figcodec.InlineTextStyle,
	paragraph figcodec.InlineTextParagraph,
	depth int,
) {
	bullet := figcodec.InlineTextParagraph{List: "unordered", Level: int32(min(depth+1, 5))}
	if list.IsOrdered() {
		bullet.List = "ordered"
	}
	for item := list.FirstChild(); item != nil; item = item.NextSibling() {
		first := item.FirstChild()
		_, nested := first.(*ast.List)
		if first == nil || nested {
			m.beginParagraph(bullet)
		}
		for child := first; child != nil; child = child.NextSibling() {
			if _, nested := child.(*ast.List); nested {
				m.block(child, style, paragraph, depth+1)
				continue
			}
			itemParagraph := paragraph
			if child == first {
				itemParagraph = bullet
			}
			m.block(child, style, itemParagraph, depth)
		}
	}
}

func (m *nativeMarkdown) codeStyle(style figcodec.InlineTextStyle) figcodec.InlineTextStyle {
	weight := m.weight
	if style.Weight != nil {
		weight = *style.Weight
	}
	style.Family = "Roboto Mono"
	style.Weight = new(float32(500))
	if weight >= 600 {
		style.Weight = new(float32(700))
	}
	return style
}

func (m *nativeMarkdown) phrasing(parent ast.Node, style figcodec.InlineTextStyle, paragraph figcodec.InlineTextParagraph) {
	for node := parent.FirstChild(); node != nil; node = node.NextSibling() {
		m.phrase(node, style, paragraph)
	}
}

func (m *nativeMarkdown) phrase(node ast.Node, style figcodec.InlineTextStyle, paragraph figcodec.InlineTextParagraph) {
	switch n := node.(type) {
	case *ast.Text:
		value := string(n.Value(m.source))
		if !n.IsRaw() {
			value = decodeMarkdownText(n.Value(m.source))
		}
		m.appendText(value, style, paragraph)
		if n.HardLineBreak() || n.SoftLineBreak() {
			m.beginParagraph(paragraph)
		}
	case *ast.String:
		value := string(n.Value)
		if !n.IsRaw() && !n.IsCode() {
			value = decodeMarkdownText(n.Value)
		}
		m.appendText(value, style, paragraph)
	case *ast.Emphasis:
		if n.Level == 2 {
			style.Weight = new(float32(700))
		} else {
			style.Italic = new(true)
		}
		m.phrasing(n, style, paragraph)
	case *gfm.Strikethrough:
		style.Decoration = "STRIKETHROUGH"
		m.phrasing(n, style, paragraph)
	case *ast.CodeSpan:
		setStyle := m.codeStyle(style)
		for part := n.FirstChild(); part != nil; part = part.NextSibling() {
			value := string(part.(*ast.Text).Value(m.source))
			m.result.append(strings.ReplaceAll(value, "\n", " "), setStyle)
		}
	case *ast.Link:
		style.Link = safeMarkdownLink(decodeMarkdownText(n.Destination))
		m.phrasing(n, style, paragraph)
	case *ast.AutoLink:
		target := string(n.URL(m.source))
		if n.AutoLinkType == ast.AutoLinkEmail {
			target = "mailto:" + target
		}
		style.Link = safeMarkdownLink(target)
		m.result.append(string(n.Label(m.source)), style)
	case *ast.Image:
		// 图片只保留替代文字。
		for alt := n.FirstChild(); alt != nil; alt = alt.NextSibling() {
			m.imageAlt(alt, style, paragraph)
		}
	case *ast.RawHTML:
		m.appendText(markdownHTMLWords(string(n.Segments.Value(m.source))), style, paragraph)
	}
}

func (m *nativeMarkdown) imageAlt(node ast.Node, style figcodec.InlineTextStyle, paragraph figcodec.InlineTextParagraph) {
	switch n := node.(type) {
	case *ast.Text, *ast.String:
		m.phrase(node, style, paragraph)
	case *ast.AutoLink:
		m.result.append(string(n.Label(m.source)), style)
	case *ast.CodeSpan:
		for part := n.FirstChild(); part != nil; part = part.NextSibling() {
			m.result.append(strings.ReplaceAll(string(part.(*ast.Text).Value(m.source)), "\n", " "), style)
		}
	default:
		for child := node.FirstChild(); child != nil; child = child.NextSibling() {
			m.imageAlt(child, style, paragraph)
		}
	}
}

func decodeMarkdownText(raw []byte) string {
	// 让解析器的 writer 一次处理反斜杠和实体，包括被转义的 &。
	var encoded bytes.Buffer
	writer := bufio.NewWriter(&encoded)
	goldhtml.DefaultWriter.Write(writer, raw)
	_ = writer.Flush() // bytes.Buffer 的 Write 始终成功。
	return html.UnescapeString(encoded.String())
}

func safeMarkdownLink(target string) string {
	// 按解码后的值检查协议，拒绝控制字符及浏览器可能按斜杠解析的反斜杠。
	if strings.TrimSpace(target) != target || strings.ContainsRune(target, '\\') ||
		strings.ContainsFunc(target, unicode.IsControl) {
		return ""
	}
	parsed, err := url.Parse(target)
	if err != nil {
		return ""
	}
	switch strings.ToLower(parsed.Scheme) {
	case "", "http", "https", "mailto", "tel":
		return target
	default:
		return ""
	}
}
