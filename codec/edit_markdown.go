package codec

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/godeps/gofig/codec/kiwi"
)

// ReplaceInlineText 用新文字、字符覆盖及段落替换现有文字，保留图层级样式。
// 返回值表示新段落和样式是否可实时排版。
func (d *Document) ReplaceInlineText(
	ctx context.Context,
	id ID,
	content string,
	runs []InlineTextRun,
	paragraphs []InlineTextParagraph,
) (bool, error) {
	node := d.nodeRef(id)
	if node == nil || node.Kind != "TEXT" {
		return false, errors.New("Markdown 需要原生文字图层")
	}
	if len(content) > 1<<20 || !utf8.ValidString(content) || strings.ContainsRune(content, 0) {
		return false, errors.New("FIG 文字无效或过长")
	}
	source, derived, err := d.TextData(ctx, id)
	if err != nil {
		return false, err
	}
	if err := checkInlineReplacement(node.Text, source, derived); err != nil {
		return false, err
	}
	refs, err := d.componentReferences(ctx, id)
	if err != nil {
		return false, err
	}
	if slices.ContainsFunc(refs, func(ref ComponentPropertyReference) bool { return ref.Field == "TEXT_DATA" }) {
		return false, errors.New("组件文本属性绑定的文字需要保真编辑")
	}
	effective, err := NewStyleResolver(d).TextNode(ctx, *node)
	if err != nil {
		return false, err
	}
	assets := make(map[string][]byte)
	next, live, err := d.inlineReplacementData(ctx, effective, content, runs, paragraphs, assets)
	if err != nil {
		return false, err
	}
	if err := d.writeInlineReplacement(ctx, node, content, next); err != nil {
		return false, err
	}
	d.keepCreatedImages(assets)
	return live, nil
}

func (d *Document) writeInlineReplacement(ctx context.Context, node *Node, content string, next map[string]any) error {
	field := d.node.Field("textData")
	if field == nil || field.RecordDefinition() == nil {
		return errors.New("文件 schema 不支持修改该文字图层")
	}
	raw := d.records[node.recordIndex]
	old, err := lookupField(ctx, d.node, raw, field.Name)
	if err != nil {
		return err
	}
	updates, err := d.unbindProperties(ctx, node, "TEXT_DATA")
	if err != nil {
		return err
	}
	updates[field.Name], err = rewriteInlineText(ctx, field.RecordDefinition(), old, next)
	if err != nil {
		return err
	}
	if err := d.invalidateTextLayout(ctx, raw, updates); err != nil {
		return err
	}
	patched, err := d.node.Rewrite(ctx, raw, updates)
	if err != nil {
		return err
	}
	if err := d.checkPlacedBooleanEdits(ctx, d.nodeRef(node.Parent)); err != nil {
		return err
	}
	node = d.mutableNode(node.ID)
	d.records[node.recordIndex], d.edited = patched, true
	node.Text = content
	d.invalidateBooleansAbove(node)
	return nil
}

func checkInlineReplacement(text string, source, derived map[string]any) error {
	table := TextStyleTable(source)
	if err := validateTextStyleIDs(text, source, table); err != nil {
		return err
	}
	for _, id := range slices.Sorted(maps.Keys(table)) {
		if err := checkNativeTextRun(table[id]); err != nil {
			return err
		}
	}
	lines, _ := PlacedTextParagraphs(source)["lines"].([]any)
	for _, item := range lines {
		line, _ := item.(map[string]any)
		plain := maps.Clone(line)
		if kind := line["lineType"]; kind == "ORDERED_LIST" || kind == "UNORDERED_LIST" {
			plain["lineType"] = "PLAIN"
			delete(plain, "isFirstLineOfList")
			delete(plain, "indentationLevel")
			delete(plain, "listStartOffset")
		}
		if style, _ := line["styleId"].(int32); style > 0 && table[uint32(style)] != nil {
			delete(plain, "styleId")
		}
		if err := checkComponentTextLine(plain); err != nil {
			return err
		}
	}
	// 只替换已知的字符和段落数据。提及、未知记录及其关联数据需要保真编辑。
	fields := maps.Clone(source)
	for _, key := range []string{"lines", "characterStyleIDs", "styleOverrideTable", "hyperlinkBoxes"} {
		delete(fields, key)
	}
	if err := CheckComponentTextData(fields); err != nil {
		return err
	}
	for _, key := range []string{"blockquotes", "mentionBoxes", "fallbackFonts"} {
		if records, _ := derived[key].([]any); len(records) != 0 {
			return fmt.Errorf("文字字段 %q 需要保真编辑", key)
		}
	}
	return nil
}

func (d *Document) inlineReplacementData(
	ctx context.Context,
	node Node,
	content string,
	runs []InlineTextRun,
	paragraphs []InlineTextParagraph,
	assets map[string][]byte,
) (map[string]any, bool, error) {
	count := strings.Count(content, "\n") + 1
	if len(paragraphs) != 0 && len(paragraphs) != count {
		return nil, false, errors.New("FIG 段落数量与原文换行不匹配")
	}
	base, err := d.createdInlineBase(ctx, node.ID, node)
	if err != nil {
		return nil, false, err
	}
	next := map[string]any{"characters": content}
	var table []any
	styleIDs := make(map[string]uint32)
	styleID := func(row map[string]any) (uint32, error) {
		raw, err := d.node.Build(ctx, row)
		if err != nil {
			return 0, err
		}
		key := string(raw)
		if id := styleIDs[key]; id != 0 {
			return id, nil
		}
		id := uint32(len(table) + 1)
		styleIDs[key], row["styleID"] = id, id
		table = append(table, row)
		return id, nil
	}
	length := TextUTF16Length(content)
	var ids []any
	live, plainParagraphs := true, true
	previousEnd := 0
	for _, run := range runs {
		if run.Start < previousEnd || run.End <= run.Start || run.End > length {
			return nil, false, errors.New("FIG 字符样式区间无效或重叠")
		}
		previousEnd = run.End
		if reflect.DeepEqual(run.Style, InlineTextStyle{}) {
			continue
		}
		row, err := d.createdInlineStyle(ctx, node, base, run.Style, assets)
		if err != nil {
			return nil, false, err
		}
		if len(row) == 0 {
			continue
		}
		live = live && checkNativeTextRun(row) == nil && inlineSolidFills(row["fillPaints"])
		style, err := styleID(row)
		if err != nil {
			return nil, false, err
		}
		if ids == nil {
			ids = make([]any, length)
			for index := range ids {
				ids[index] = uint32(0)
			}
		}
		for i := run.Start; i < run.End; i++ {
			ids[i] = style
		}
	}
	if ids != nil {
		next["characterStyleIDs"] = ids
		plainParagraphs = node.ParagraphIndent == 0 && node.ParagraphSpacing == 0
		live = live && inlineSolidFills(base["fillPaints"]) && !inlineVisiblePaint(base["strokePaints"])
	}
	lines := make([]any, 0, len(paragraphs))
	var levels [5]string
	for _, paragraph := range paragraphs {
		line, row, err := createdInlineLine(paragraph, &levels)
		if err != nil {
			return nil, false, err
		}
		plainParagraphs = plainParagraphs && paragraph.List == "" && len(row) == 0
		if len(row) != 0 {
			style, err := styleID(row)
			if err != nil {
				return nil, false, err
			}
			line["styleId"] = int32(style)
		}
		lines = append(lines, line)
	}
	if len(lines) != 0 {
		next["lines"] = lines
	}
	if len(table) != 0 {
		next["styleOverrideTable"] = table
	}
	if !plainParagraphs {
		node.Text = content
		live = live && d.measurableInlineList(ctx, node, next, base)
	}
	return next, live, validateTextStyleIDs(content, next, TextStyleTable(next))
}

func rewriteInlineText(ctx context.Context, def *kiwi.Definition, raw []byte, next map[string]any) ([]byte, error) {
	if raw == nil {
		raw = []byte{0}
	}
	changes := make(map[string][]byte)
	for _, name := range []string{
		"characters", "characterStyleIDs", "styleOverrideTable", "lines", "layoutSize", "baselines",
		"glyphs", "decorations", "hyperlinkBoxes", "truncationStartIndex", "truncatedHeight",
		"logicalIndexToCharacterOffsetMap", "derivedLines", "minContentHeight",
	} {
		value := next[name]
		field := def.Field(name)
		if value == nil {
			if field != nil {
				changes[name] = nil
			}
			continue
		}
		if field == nil {
			return nil, fmt.Errorf("文件 schema 缺少文字字段 %q", name)
		}
		encoded, err := field.EncodeValue(ctx, value)
		if err != nil {
			return nil, err
		}
		changes[name] = encoded
	}
	return def.Rewrite(ctx, raw, changes)
}
