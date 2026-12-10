package codec

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"strings"
)

// InlineTextRun 为已创建的文字图层指定一个非空 UTF-16 区间及其样式。
type InlineTextRun struct {
	Start, End int
	Style      InlineTextStyle
}

// InlineTextStyle 保存相对于文字图层的覆盖，未指定的字段沿用整层样式。
type InlineTextStyle struct {
	Family, Decoration, Case, Link string
	Size, Weight                   *float32
	Italic                         *bool
	LineHeight, LetterSpacing      *TextLength
	Fills                          []LayerPaint
	Features                       []FontFeature
	Variations                     map[string]float32
	TextDecorationDetails
}

// InlineTextParagraph 描述一个由换行分隔的段落及其列表与间距。
type InlineTextParagraph struct {
	List                         string
	Level                        int32
	Spacing, Indent, ListSpacing *float32
}

// SetCreatedInlineText 为通过 AddLayer 创建的文字写入字符编号、覆盖表和段落。
// 返回值表示这些覆盖字段是否支持实时排版。
func (d *Document) SetCreatedInlineText(
	ctx context.Context,
	id ID,
	runs []InlineTextRun,
	paragraphs []InlineTextParagraph,
) (bool, error) {
	node := d.nodeRef(id)
	if node == nil || node.Kind != "TEXT" {
		return false, errors.New("字符样式要求新建的 FIG 文字图层")
	}
	source, derived, err := d.TextData(ctx, id)
	if err != nil {
		return false, err
	}
	if len(source) != 1 || source["characters"] != node.Text || len(derived) != 1 || derived["characters"] != node.Text {
		return false, errors.New("新建字符样式要求尚未排版的 FIG 文字")
	}
	length := TextUTF16Length(node.Text)
	count := strings.Count(node.Text, "\n") + 1
	if len(paragraphs) != 0 && len(paragraphs) != count {
		return false, errors.New("FIG 段落数量与原文换行不匹配")
	}
	base, err := d.createdInlineBase(ctx, id, *node)
	if err != nil {
		return false, err
	}
	ids := make([]any, length)
	for index := range ids {
		ids[index] = uint32(0)
	}
	table := make([]any, 0)
	keys := make(map[string]uint32)
	styleID := func(row map[string]any) (uint32, error) {
		raw, err := d.node.Build(ctx, row)
		if err != nil {
			return 0, err
		}
		if id, exists := keys[string(raw)]; exists {
			return id, nil
		}
		id := uint32(len(table) + 1)
		keys[string(raw)] = id
		row["styleID"] = id
		table = append(table, row)
		return id, nil
	}
	assets := make(map[string][]byte)
	live := true
	plainParagraphs := node.ParagraphIndent == 0 && node.ParagraphSpacing == 0
	previousEnd := 0
	for _, run := range runs {
		if run.Start < previousEnd || run.End <= run.Start || run.End > length {
			return false, errors.New("FIG 字符样式区间无效或重叠")
		}
		previousEnd = run.End
		row, err := d.createdInlineStyle(ctx, *node, base, run.Style, assets)
		if err != nil {
			return false, err
		}
		if len(row) == 0 {
			continue
		}
		live = live && checkNativeTextRun(row) == nil && inlineSolidFills(row["fillPaints"])
		style, err := styleID(row)
		if err != nil {
			return false, err
		}
		for i := run.Start; i < run.End; i++ {
			ids[i] = style
		}
	}
	if len(table) != 0 {
		live = live && inlineSolidFills(base["fillPaints"]) && !inlineVisiblePaint(base["strokePaints"])
		source["characterStyleIDs"] = ids
	}
	var levels [5]string
	lines := make([]any, 0, count)
	for index := range count {
		var paragraph InlineTextParagraph
		if len(paragraphs) > 0 {
			paragraph = paragraphs[index]
		}
		line, row, err := createdInlineLine(paragraph, &levels)
		if err != nil {
			return false, err
		}
		plainParagraphs = plainParagraphs && paragraph.List == "" && len(row) == 0
		if len(row) > 0 {
			style, err := styleID(row)
			if err != nil {
				return false, err
			}
			line["styleId"] = int32(style)
		}
		lines = append(lines, line)
	}
	source["lines"] = lines
	if len(table) != 0 {
		source["styleOverrideTable"] = table
	}
	if !plainParagraphs {
		live = live && d.measurableInlineList(ctx, *node, source, base)
	}
	if err := validateTextStyleIDs(node.Text, source, TextStyleTable(source)); err != nil {
		return false, err
	}
	if err := d.checkPlacedBooleanEdits(ctx, d.nodeRef(node.Parent)); err != nil {
		return false, err
	}
	if err := d.patchFields(ctx, node, map[string]any{"textData": source}); err != nil {
		return false, err
	}
	d.keepCreatedImages(assets)
	d.invalidateBooleansAbove(node)
	return live && d.checkNativeTextRunFields(ctx, *node, source, derived) == nil, nil
}

// 这两条写入路径都创建没有旧排版缓存的新段落。与实际测量使用同一套段落、
// 图层和样式限制，仅在新列表的原生行高和标记均可测量时交给自动尺寸布局。
func (d *Document) measurableInlineList(ctx context.Context, node Node, source, base map[string]any) bool {
	return LiveList(source, nil) && inlineSolidFills(base["fillPaints"]) &&
		!inlineVisiblePaint(base["strokePaints"]) && d.CheckNativeTextRuns(ctx, node, source, nil) == nil
}

func createdInlineLine(
	paragraph InlineTextParagraph,
	levels *[5]string,
) (line, fields map[string]any, err error) {
	kind, level, first := "PLAIN", paragraph.Level, false
	switch paragraph.List {
	case "":
		if level != 0 {
			return nil, nil, errors.New("普通 FIG 段落不能有列表层级")
		}
		clear(levels[:])
	case "ordered", "unordered":
		if level < 1 || int(level) > len(levels) {
			return nil, nil, errors.New("FIG 列表层级必须为 1 至 5")
		}
		kind = strings.ToUpper(paragraph.List) + "_LIST"
		first = levels[level-1] != kind
		levels[level-1] = kind
		clear(levels[level:])
	default:
		return nil, nil, errors.New("无效的 FIG 列表类型")
	}
	line = map[string]any{
		"lineType": kind, "styleId": int32(0), "indentationLevel": level, "sourceDirectionality": "AUTO",
		"listStartOffset": int32(0), "isFirstLineOfList": first,
	}
	fields = make(map[string]any)
	for key, value := range map[string]*float32{
		"paragraphSpacing": paragraph.Spacing, "paragraphIndent": paragraph.Indent, "listSpacing": paragraph.ListSpacing,
	} {
		if value == nil {
			continue
		}
		if !finite(*value) {
			return nil, nil, fmt.Errorf("无效的 FIG 段落字段 %q", key)
		}
		fields[key] = *value
	}
	return line, fields, nil
}

func (d *Document) createdInlineStyle(
	ctx context.Context,
	node Node,
	base map[string]any,
	style InlineTextStyle,
	assets map[string][]byte,
) (map[string]any, error) {
	fields := make(map[string]any)
	if style.Weight != nil && !finite(*style.Weight) {
		return nil, errors.New("FIG 字符样式的字重无效")
	}
	font := inlineFont(node, style)
	if !reflect.DeepEqual(base["fontName"], font) {
		fields["fontName"] = font
	}
	if style.Size != nil {
		if !finite(*style.Size) || *style.Size <= 0 || *style.Size > 2048 {
			return nil, errors.New("FIG 字符样式的字号无效")
		}
		fields["fontSize"] = *style.Size
	}
	for key, value := range map[string]string{
		"textDecoration": style.Decoration, "textCase": style.Case,
	} {
		if value != "" {
			fields[key] = value
		}
	}
	if style.Link != "" {
		fields["hyperlink"] = map[string]any{"url": style.Link}
	}
	for key, value := range map[string]*TextLength{
		"letterSpacing": style.LetterSpacing, "lineHeight": style.LineHeight,
	} {
		if value != nil {
			if !finite(value.Value) || key == "lineHeight" && value.Unit != "" && value.Value <= 0 {
				return nil, fmt.Errorf("无效的 FIG 字符度量 %q", key)
			}
			fields[key] = inlineLength(key, *value)
		}
	}
	if style.Fills != nil {
		values, err := d.createdInlinePaints(ctx, style.Fills, "fillPaints", assets)
		if err != nil {
			return nil, err
		}
		fields["fillPaints"] = values
	}
	if err := d.createdTextDecorations(ctx, style.TextDecorationDetails, fields, true); err != nil {
		return nil, err
	}
	if err := createdFontVariations(style.Variations, fields); err != nil {
		return nil, err
	}
	if err := d.createdInlineFeatures(ctx, style.Features, fields); err != nil {
		return nil, err
	}
	maps.DeleteFunc(fields, func(key string, value any) bool { return reflect.DeepEqual(base[key], value) })
	if len(fields) > 0 {
		// FIG 将有效字体写入每个字符覆盖，间距记录不带字体。
		fields["fontName"] = font
	}
	return fields, nil
}
