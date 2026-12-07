package canvas

import (
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"

	figcodec "github.com/godeps/gofig/codec"
	figpreview "github.com/godeps/gofig/preview"
)

type designInlineText struct {
	text       strings.Builder
	units      int
	runs       []figcodec.InlineTextRun
	paragraphs []figcodec.InlineTextParagraph
	last       figcodec.InlineTextStyle
}

func (s *nativeSession) createInlineText(
	doc *figcodec.Document,
	parent figcodec.ID,
	node designElement,
) (figcodec.ID, error) {
	content, err := s.readInlineText(node)
	if err != nil {
		return figcodec.ID{}, err
	}
	node.children, node.text = nil, content.text.String()
	if node.text == "" {
		node.props = maps.Clone(node.props)
		for _, key := range [...]string{"text", "characters", "content", "label", "value", "title"} {
			delete(node.props, key)
		}
	}
	spec, err := s.designLayer(doc, parent, node)
	if err != nil {
		return figcodec.ID{}, err
	}
	return s.addInlineText(doc, spec, content)
}

func (s *nativeSession) addInlineText(
	doc *figcodec.Document,
	spec figcodec.LayerSpec,
	content *designInlineText,
) (figcodec.ID, error) {
	id, err := doc.AddLayer(s.ctx, spec)
	if err != nil {
		return figcodec.ID{}, err
	}
	if spec.Text != content.text.String() {
		content.fitBoundText(spec.Text)
	}
	live, err := doc.SetCreatedInlineText(s.ctx, id, content.runs, content.paragraphs)
	if err != nil {
		return figcodec.ID{}, err
	}
	layer, _ := doc.Node(id)
	if s.backend.Renderer == nil || !autoSizedText(layer.TextFormat) {
		return id, nil
	}
	if !live && !(layer.HangingList && slices.ContainsFunc(content.paragraphs, func(p figcodec.InlineTextParagraph) bool {
		return p.List != ""
	})) {
		// FIG 保留段落和字体字段。没有对应的实时排版能力时，初始尺寸沿用整层度量。
		return id, s.measureDesignText(doc, id)
	}
	view := figpreview.NewLayoutView(doc, s.backend.Renderer)
	measured, err := view.MeasureTextSize(s.ctx, layer)
	if err != nil {
		return figcodec.ID{}, err
	}
	if measured.Width == layer.Width && measured.Height == layer.Height {
		return id, nil
	}
	return id, s.placeDesignLayer(doc, layer, measured.Width, measured.Height, nil, nil)
}

func (s *nativeSession) readInlineText(node designElement) (*designInlineText, error) {
	result := new(designInlineText)
	paragraphs := slices.ContainsFunc(node.children, func(child designElement) bool { return child.tag == "Paragraph" })
	if !paragraphs {
		err := s.appendInlineText(result, node, figcodec.InlineTextStyle{})
		return result, err
	}
	if strings.TrimSpace(node.text) != "" ||
		slices.ContainsFunc(node.children, func(child designElement) bool { return child.tag != "Paragraph" }) {
		return nil, errors.New("<Text> with <Paragraph> children requires all text inside its paragraphs")
	}
	for index, paragraph := range node.children {
		style, err := inlineParagraphStyle(paragraph.props)
		if err != nil {
			return nil, fmt.Errorf("<Paragraph>: %w", err)
		}
		if index > 0 {
			result.append("\n", result.last)
		}
		start := result.text.Len()
		if err := s.appendInlineText(result, paragraph, figcodec.InlineTextStyle{}); err != nil {
			return nil, err
		}
		for range strings.Count(result.text.String()[start:], "\n") + 1 {
			result.paragraphs = append(result.paragraphs, style)
		}
	}
	return result, nil
}

func (s *nativeSession) appendInlineText(
	result *designInlineText,
	node designElement,
	style figcodec.InlineTextStyle,
) error {
	if len(node.children) == 0 {
		result.append(node.text, style)
		return nil
	}
	if len(node.textParts) != len(node.children)+1 {
		return errors.New("missing ordered text content")
	}
	for i, child := range node.children {
		result.append(node.textParts[i], style)
		switch child.tag {
		case "Span":
			next, err := s.inlineSpanStyle(child, style)
			if err != nil {
				return fmt.Errorf("<Span>: %w", err)
			}
			if err := s.appendInlineText(result, child, next); err != nil {
				return err
			}
		case "Paragraph":
			return fmt.Errorf("<Paragraph> must be a direct child of <Text>, not of <%s>", node.tag)
		default:
			return fmt.Errorf("<%s> can hold only text and <Span>, not <%s>", node.tag, child.tag)
		}
	}
	result.append(node.textParts[len(node.children)], style)
	return nil
}

func (text *designInlineText) append(value string, style figcodec.InlineTextStyle) {
	if value == "" {
		return
	}
	end := text.units + figcodec.TextUTF16Length(value)
	text.runs = append(text.runs, figcodec.InlineTextRun{Start: text.units, End: end, Style: style})
	text.units, text.last = end, style
	text.text.WriteString(value)
}

func inlineParagraphStyle(props map[string]any) (figcodec.InlineTextParagraph, error) {
	var paragraph figcodec.InlineTextParagraph
	for _, key := range slices.Sorted(maps.Keys(props)) {
		switch key {
		case "list", "level", "spacing", "listSpacing", "indent", "key":
		default:
			return paragraph, fmt.Errorf("unsupported prop %q", key)
		}
	}
	list, listed, err := optionalString(props, "list")
	if err != nil || listed && list != "ordered" && list != "unordered" {
		return paragraph, errors.New("list must be ordered or unordered")
	}
	if listed {
		paragraph.List, paragraph.Level = list, 1
	}
	if raw, supplied := props["level"]; supplied {
		level, valid := raw.(float64)
		if !valid || !listed || level < 1 || level > 5 || level != math.Trunc(level) {
			return paragraph, errors.New("level requires a list and an integer from 1 to 5")
		}
		paragraph.Level = int32(level)
	}
	for key, target := range map[string]**float32{
		"spacing": &paragraph.Spacing, "listSpacing": &paragraph.ListSpacing, "indent": &paragraph.Indent,
	} {
		if *target, err = designNumberPointer(props, key); err != nil {
			return paragraph, err
		}
	}
	return paragraph, nil
}

func (s *nativeSession) inlineSpanStyle(node designElement, style figcodec.InlineTextStyle) (figcodec.InlineTextStyle, error) {
	props := make(map[string]any, len(node.props))
	for key, value := range node.props {
		switch key {
		case "ref":
			return style, fmt.Errorf("unsupported prop %q", key)
		case "href", "lang", "textDecorationStyle", "textDecorationColor", "textDecorationSkipInk",
			"textDecorationThickness", "textUnderlineOffset", "fontVariations":
		default:
			props[key] = value
		}
	}
	normalized, err := designProps(designElement{tag: "Text", props: props})
	if err != nil {
		return style, err
	}
	var typography figcodec.LayerSpec
	if err := textDesignFormat(&typography, normalized, false, false); err != nil {
		return style, err
	}
	for _, key := range slices.Sorted(maps.Keys(normalized)) {
		switch key {
		case "font", "size", "weight", "italic", "color", "bg", "fills", "fontFeatures", "style", "key",
			"lineHeight", "letterSpacing", "textCase", "textDecoration":
		default:
			return style, fmt.Errorf("unsupported prop %q", key)
		}
	}
	if err := inlineSpanTypography(&style, normalized, typography.Typography); err != nil {
		return style, err
	}
	if normalized["color"] != nil || normalized["fills"] != nil || normalized["bg"] != nil {
		style.Fills, err = s.designFills("TEXT", normalized)
		if err != nil {
			return style, err
		}
	}
	if err := s.inlineSpanDetails(&style, node.props); err != nil {
		return style, err
	}
	return style, nil
}

func inlineSpanTypography(style *figcodec.InlineTextStyle, props map[string]any, typography figcodec.LayerTypography) error {
	if name, supplied, err := optionalString(props, "font"); supplied {
		if err != nil || strings.TrimSpace(name) == "" {
			return errors.New("font requires a nonempty family name")
		}
		style.Family = name
	}
	if size, err := designNumberPointer(props, "size"); err != nil {
		return err
	} else if size != nil {
		if *size <= 0 || *size > 2048 {
			return errors.New("size must be positive and at most 2048")
		}
		style.Size = size
	}
	if weight := props["weight"]; weight != nil {
		switch value := weight.(type) {
		case float64:
			weight, _, err := optionalNumber(props, "weight")
			if err != nil {
				return err
			}
			style.Weight = new(weight)
		case string:
			name, err := textWeight(value)
			if err != nil {
				// Design JSX uses the regular face for an unknown weight name.
				name = "Regular"
			}
			weight, _ := figcodec.RecordedFontFace("", name, nil)
			style.Weight = new(float32(weight))
		default:
			return errors.New("weight requires a number or a name")
		}
	}
	if italic, err := designBool(props, "italic"); err != nil {
		return err
	} else if italic != nil {
		style.Italic = italic
	}
	if props["letterSpacing"] != nil {
		style.LetterSpacing = &typography.LetterSpacing
	}
	if props["lineHeight"] != nil {
		if typography.LineHeight.Unit != "" && typography.LineHeight.Value <= 0 {
			return errors.New("lineHeight must be positive or auto")
		}
		style.LineHeight = &typography.LineHeight
	}
	if typography.Format.Case != "" {
		style.Case = typography.Format.Case
	}
	if typography.Format.Decoration != "" {
		style.Decoration = typography.Format.Decoration
	}
	if props["fontFeatures"] != nil {
		slices.SortFunc(typography.Features, func(a, b figcodec.FontFeature) int { return strings.Compare(a.Tag, b.Tag) })
		style.Features = typography.Features
	}
	return nil
}

func (s *nativeSession) inlineSpanDetails(style *figcodec.InlineTextStyle, props map[string]any) error {
	if href, present, err := optionalString(props, "href"); present {
		if err != nil || strings.TrimSpace(href) == "" {
			return errors.New("href requires a nonempty URL")
		}
		style.Link = strings.TrimSpace(href)
	}
	return s.designTextDetails(&style.TextDecorationDetails, &style.Variations, props)
}
