package canvas

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"unicode/utf8"

	figcodec "github.com/godeps/gofig/codec"
)

type nativeJSXText struct {
	node    figcodec.Node
	source  map[string]any
	derived map[string]any
	scale   float32
}

func (e *nativeJSXExport) readJSXText(node figcodec.Node, placed *nativeJSXOccurrence) (nativeJSXText, error) {
	s := e.session
	source, derived, err := s.doc.TextData(s.ctx, node.ID)
	result := nativeJSXText{node: node, source: source, derived: derived, scale: 1}
	if err != nil || placed == nil {
		return result, err
	}
	result.node, err = e.styles.TextNode(s.ctx, node)
	if err != nil {
		return result, err
	}
	layer := placed.layer
	result.scale = layer.Scale
	if layer.PropertyTextData != nil {
		result.source = layer.PropertyTextData
	}
	if characters, ok := result.source["characters"].(string); ok && characters != node.Text {
		// 属性值与主组件字符不同时，源区间也不能套用到放置文本上。
		result.source = nil
	}
	for _, edit := range layer.Edits {
		if edit.IsDerivedRecord() {
			continue
		}
		if literal, ok := edit.TextData["characters"].(string); ok {
			result.node.Text, result.source, result.scale = literal, edit.TextData, edit.PlacementUnits()
		}
		if edit.Hyperlink != nil {
			result.source = maps.Clone(result.source)
			if result.source == nil {
				result.source = make(map[string]any)
			}
			result.source["hyperlink"] = edit.Hyperlink
		}
	}
	node = result.node
	scaleJSXTextMetrics(&node, layer.Scale)
	for _, edit := range layer.Edits {
		if edit.IsDerivedRecord() {
			continue
		}
		node.FontFeatures = edit.ApplyFontFeatures(node.FontFeatures)
		if err := e.occurrenceTypography(&node, edit); err != nil {
			return result, err
		}
	}
	result.node = node
	return result, nil
}

func scaleJSXTextMetrics(node *figcodec.Node, scale float32) {
	node.FontSize *= scale
	node.ParagraphSpacing *= scale
	node.ParagraphIndent *= scale
	node.ListSpacing *= scale
	if node.LineHeight.Unit == "PIXELS" {
		node.LineHeight.Value *= scale
	}
	if node.LetterSpacing.Unit == "PIXELS" {
		node.LetterSpacing.Value *= scale
	}
}

func (e *nativeJSXExport) occurrenceTypography(node *figcodec.Node, edit figcodec.InstanceEdit) error {
	fields := edit.Typography
	scale := edit.PlacementUnits()
	if font := fields["fontName"]; font != nil {
		family, style, err := figcodec.OccurrenceFontName(font)
		if err != nil {
			return err
		}
		node.FontFamily, node.FontStyle = family, style
	}
	if size, ok := fields["fontSize"].(float32); ok {
		node.FontSize = size * scale
	}
	if length, ok := fields["lineHeight"].(map[string]any); ok {
		node.LineHeight = nativeJSXTextLength(length, true, scale)
	}
	if length, ok := fields["letterSpacing"].(map[string]any); ok {
		node.LetterSpacing = nativeJSXTextLength(length, false, scale)
	}
	format, err := edit.ApplyTextFormat(node.TextFormat)
	if err != nil {
		return err
	}
	node.TextFormat = format
	if ref, ok := fields["styleIdForText"].(map[string]any); ok {
		style, err := e.styles.OccurrenceTextStyle(e.session.ctx, ref)
		if err != nil {
			return err
		}
		scaleJSXTextMetrics(&style.Node, scale)
		*node = style.ApplyText(*node)
	}
	return nil
}

func nativeJSXTextLength(value map[string]any, lineHeight bool, scale float32) figcodec.TextLength {
	length := figcodec.TextLength{}
	length.Unit, _ = value["units"].(string)
	length.Value, _ = value["value"].(float32)
	switch {
	case length.Unit == "PIXELS":
		length.Value *= scale
	case lineHeight && length.Unit == "PERCENT" && length.Value == 100:
		return figcodec.TextLength{}
	case length.Unit == "RAW":
		length.Unit = "PERCENT"
		if lineHeight {
			length.Value *= 100
		}
	}
	return length
}

type nativeJSXTextRun struct {
	start, end int
	props      map[string]any
}

func (e *nativeJSXExport) textElement(text nativeJSXText, placed *nativeJSXOccurrence) error {
	if err := e.textProps(text.node, text.derived); err != nil {
		return err
	}
	return e.textChildren("Text", text, placed)
}

func (e *nativeJSXExport) textChildren(tag string, text nativeJSXText, placed *nativeJSXOccurrence) error {
	for _, name := range [...]string{"blockquotes", "mentionBoxes"} {
		if rows, _ := text.source[name].([]any); len(rows) != 0 {
			return fmt.Errorf("JSX export cannot represent text field %q.", name)
		}
	}
	paragraphs, err := e.textParagraphs(text)
	if err != nil {
		return err
	}
	out := &e.out
	out.write(">")
	if len(paragraphs) == 0 && !figcodec.HasTextRuns(text.source) && text.source["hyperlink"] == nil {
		out.textLiteral(text.node.Text)
	} else {
		runs, err := e.textRuns(text, placed)
		if err != nil {
			return err
		}
		if len(paragraphs) == 0 {
			out.textRange(text.node.Text, 0, len(text.node.Text), &runs)
		} else {
			start := 0
			for _, props := range paragraphs {
				line, _, _ := strings.Cut(text.node.Text[start:], "\n")
				end := start + len(line)
				out.write("<Paragraph")
				out.inlineAttrs(props)
				out.write(">")
				out.textRange(text.node.Text, start, end, &runs)
				out.write("</Paragraph>")
				start = end + 1
			}
		}
	}
	out.write("</" + tag + ">")
	return out.err
}

func (w *nativeJSXWriter) textLiteral(text string) {
	w.write("{")
	w.quote(text)
	w.write("}")
}

func (w *nativeJSXWriter) inlineAttrs(props map[string]any) {
	for _, key := range slices.Sorted(maps.Keys(props)) {
		if value, ok := props[key].(string); ok {
			w.attr(key, value)
		} else {
			w.literalAttr(key, props[key])
		}
	}
}

func (w *nativeJSXWriter) textRange(text string, start, end int, runs *[]nativeJSXTextRun) {
	for len(*runs) != 0 {
		run := (*runs)[0]
		if start < end && start < run.end && run.start < end {
			if len(run.props) != 0 {
				w.write("<Span")
				w.inlineAttrs(run.props)
				w.write(">")
			}
			w.textLiteral(text[max(start, run.start):min(end, run.end)])
			if len(run.props) != 0 {
				w.write("</Span>")
			}
		}
		if run.end > end {
			break
		}
		*runs = (*runs)[1:]
	}
}

func (e *nativeJSXExport) textParagraphs(text nativeJSXText) ([]map[string]any, error) {
	rows, _ := text.source["lines"].([]any)
	table := figcodec.TextStyleTable(text.source)
	var paragraphs []map[string]any
	needed := false
	for _, item := range rows {
		row, _ := item.(map[string]any)
		props := map[string]any{}
		switch row["lineType"] {
		case nil, "PLAIN":
		case "ORDERED_LIST", "UNORDERED_LIST":
			props["list"] = strings.ToLower(strings.TrimSuffix(row["lineType"].(string), "_LIST"))
			level, _ := row["indentationLevel"].(int32)
			if level > 5 || level < 0 {
				return nil, errors.New("JSX export found an unsupported list indentation level.")
			}
			if level > 1 {
				props["level"] = level
			}
			if start, _ := row["listStartOffset"].(int32); start != 0 {
				e.warn("Explicit list start numbering cannot be represented in JSX paragraphs.")
			}
		default:
			return nil, errors.New("JSX export found an unsupported paragraph type.")
		}
		if row["directionalityIntent"] == "EXPLICIT" && row["sourceDirectionality"] != text.node.TextFormat.Direction {
			e.warn("Explicit paragraph direction is exported using the text layer direction.")
		}
		if id, _ := row["styleId"].(int32); id != 0 {
			style := table[uint32(id)]
			if style == nil {
				return nil, errors.New("JSX export found a missing paragraph style.")
			}
			for field, name := range map[string]string{
				"paragraphSpacing": "spacing", "paragraphIndent": "indent", "listSpacing": "listSpacing",
			} {
				if value, ok := style[field].(float32); ok {
					props[name] = value * text.scale
				}
			}
		}
		needed = needed || len(props) != 0
		paragraphs = append(paragraphs, props)
	}
	if !needed {
		return nil, nil
	}
	if len(paragraphs) != strings.Count(text.node.Text, "\n")+1 {
		return nil, errors.New("JSX export found paragraph styles that do not match the saved line breaks.")
	}
	return paragraphs, nil
}

func (e *nativeJSXExport) textRuns(text nativeJSXText, placed *nativeJSXOccurrence) ([]nativeJSXTextRun, error) {
	base, document := text.node, e.session.doc
	table := figcodec.TextStyleTable(text.source)
	ranges := figcodec.TextStyleRanges(base.Text, text.source)
	props := make(map[uint32]map[string]any)
	var shared map[uint32]figcodec.TextRunStyle
	for _, row := range table {
		if row["styleIdForFill"] != nil || row["styleIdForText"] != nil {
			var scope *figcodec.VariableScope
			var err error
			if placed != nil {
				scope, err = placed.scope()
				if err != nil {
					return nil, err
				}
			}
			_, shared, err = e.styles.NativeTextRuns(e.session.ctx, base, text.source, text.derived, scope)
			if err != nil {
				return nil, err
			}
			break
		}
	}
	rootLink, _ := text.source["hyperlink"].(map[string]any)
	var runs []nativeJSXTextRun
	bytePos, units := 0, 0
	for _, r := range ranges {
		if err := e.session.ctx.Err(); err != nil {
			return nil, err
		}
		if r.Start != units {
			return nil, errors.New("JSX export found an invalid text range.")
		}
		start := bytePos
		for units < r.End {
			if bytePos >= len(base.Text) {
				return nil, errors.New("JSX export found a text range outside the source.")
			}
			char, width := utf8.DecodeRuneInString(base.Text[bytePos:])
			units++
			if char > 0xffff {
				units++
			}
			bytePos += width
		}
		if units != r.End {
			return nil, errors.New("JSX export found a text range splitting a Unicode character.")
		}
		fields := table[r.StyleID]
		if fields == nil && r.StyleID != 0 {
			return nil, errors.New("JSX export found a missing character style.")
		}
		if _, ok := props[r.StyleID]; !ok {
			row := e.spanProps(text, fields, shared[r.StyleID])
			link, _ := fields["hyperlink"].(map[string]any)
			if link == nil {
				link = rootLink
			}
			if url, ok := link["url"].(string); ok && !strings.HasPrefix(strings.ToLower(url), "file:") {
				row["href"] = url
			} else if len(link) != 0 {
				e.warn("Local and layer-targeted text links are omitted from JSX.")
			}
			for figField, prop := range map[string]string{"fillPaints": "fills", "textDecorationFillPaints": "textDecorationColor"} {
				values, exists := fields[figField].([]any)
				paints := shared[r.StyleID].Fills
				if figField != "fillPaints" || paints == nil {
					var err error
					paints, err = document.DecodePaintPayload(e.session.ctx, values)
					if err != nil {
						return nil, err
					}
				}
				if exists || len(paints) != 0 {
					if err := e.spanPaints(row, prop, paints, base.ID, placed); err != nil {
						return nil, err
					}
				}
			}
			props[r.StyleID] = row
		}
		runs = append(runs, nativeJSXTextRun{start, bytePos, props[r.StyleID]})
	}
	return runs, nil
}
