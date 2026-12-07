package codec

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"
)

// RequiresPlacedTextDrawing identifies assigned text that needs its instance's
// archived character runs or list markers to retain the original appearance.
func RequiresPlacedTextDrawing(data map[string]any) bool {
	return HasTextRuns(data) || hasSourceTextList(data)
}

// HasHangingList 报告启用悬挂缩进的文字是否实际含有列表项。
func (n Node) HasHangingList(data map[string]any) bool {
	return n.HangingList && hasSourceTextList(data)
}

func hasSourceTextList(data map[string]any) bool {
	rows, _ := data["lines"].([]any)
	for _, item := range rows {
		row, _ := item.(map[string]any)
		if row["lineType"] == "UNORDERED_LIST" || row["lineType"] == "ORDERED_LIST" {
			return true
		}
	}
	return false
}

// PlacedTextParagraphs 返回供缓存绘制使用的段落记录，保留原始归档字段。
// 普通段落上的列表起点标记不参与排版，也没有对应的列表字形。
func PlacedTextParagraphs(data map[string]any) map[string]any {
	rows, _ := data["lines"].([]any)
	var placed []any
	for i, item := range rows {
		line, _ := item.(map[string]any)
		if line["lineType"] != "PLAIN" || line["isFirstLineOfList"] != true {
			continue
		}
		if placed == nil {
			placed = slices.Clone(rows)
		}
		line = maps.Clone(line)
		line["isFirstLineOfList"] = false
		placed[i] = line
	}
	if placed != nil {
		data = maps.Clone(data)
		data["lines"] = placed
	}
	return data
}

// CheckPlacedTextData checks literal-only fields as soon as the override is read.
// Character styles and list paragraphs need the final cache for this placement;
// CheckPlacedTextRuns validates their ranges, baselines and shaped marker glyphs.
func CheckPlacedTextData(data map[string]any) error {
	if !RequiresPlacedTextDrawing(data) {
		return CheckComponentTextData(data)
	}
	fields := maps.Clone(data)
	delete(fields, "styleOverrideTable")
	delete(fields, "characterStyleIDs")
	if hasSourceTextList(data) {
		delete(fields, "lines")
	}
	return CheckComponentTextData(fields)
}

// archivedListMarkers identifies Figma's characterless marker glyphs from the
// following item's line. The first character of that list supplies its paint.
func archivedListMarkers(text string, source, derived map[string]any) (map[int]uint32, error) {
	if !hasSourceTextList(source) {
		return nil, nil
	}
	if err := checkPlacedTextBaselines(text, derived); err != nil {
		return nil, err
	}
	return archivedListMarkersInPrefix(text, source, derived, nil)
}

type truncatedListPrefix struct {
	end      uint32
	baseline float32
}

// 已发布 worker 只保存可见行，并把段内省略号写成额外的无字符索引字形。
func archivedTruncatedListMarkers(node Node, source, derived map[string]any) (map[int]uint32, error) {
	lines, _ := derived["baselines"].([]any)
	if len(lines) == 0 || node.TextFormat.MaxLines > 0 && len(lines) > int(node.TextFormat.MaxLines) {
		return nil, fmt.Errorf("归档悬挂列表的行数与截断设置不符")
	}
	last, _ := lines[len(lines)-1].(map[string]any)
	end, ok := last["endCharacter"].(uint32)
	length := uint32(TextUTF16Length(node.Text))
	if !ok || end > length {
		return nil, fmt.Errorf("归档悬挂列表的可见范围无效")
	}
	if err := checkPlacedBaselineLength(end, derived); err != nil {
		return nil, err
	}
	var prefix *truncatedListPrefix
	if end < length {
		position, _ := last["position"].(map[string]any)
		prefix = &truncatedListPrefix{end: end, baseline: position["y"].(float32)}
	}
	return archivedListMarkersInPrefix(node.Text, source, derived, prefix)
}

func archivedListMarkersInPrefix(text string, source, derived map[string]any, prefix *truncatedListPrefix) (map[int]uint32, error) {
	rows, _ := source["lines"].([]any)
	paragraphs := strings.Split(text, "\n")
	if len(rows) != len(paragraphs) {
		return nil, fmt.Errorf("列表段落与原文字数不匹配")
	}
	starts := make([]uint32, len(rows))
	groups := make([]int, len(rows))
	seen := make([]bool, len(rows))
	offset := uint32(0)
	group := -1
	styles := TextStyleTable(source)
	var levels [5]string
	for i, item := range rows {
		row, _ := item.(map[string]any)
		line := maps.Clone(row)
		kind, _ := line["lineType"].(string)
		switch kind {
		case "PLAIN":
			group = -1
			levels = [5]string{}
		case "UNORDERED_LIST", "ORDERED_LIST":
			level, ok := line["indentationLevel"].(int32)
			if !ok || level < 1 || int(level) > len(levels) {
				return nil, fmt.Errorf("列表段落的缩进层级无效")
			}
			if _, ok := line["isFirstLineOfList"].(bool); !ok {
				return nil, fmt.Errorf("列表段落的起始字段无效")
			}
			line["lineType"] = "PLAIN"
			line["indentationLevel"] = int32(0)
			line["isFirstLineOfList"] = false
			shallower := slices.ContainsFunc(levels[:level-1], func(kind string) bool { return kind != "" })
			if group < 0 || levels[level-1] != kind && !shallower {
				group = i
			}
			levels[level-1] = kind
			clear(levels[level:])
		default:
			return nil, fmt.Errorf("列表段落的类型 %q 未受支持", kind)
		}
		// isFirstLineOfList is a counting hint. Each marker's shape and actual
		// position are already present, including an inactive hint on a plain line.
		if _, present := line["isFirstLineOfList"].(bool); present {
			line["isFirstLineOfList"] = false
		}
		// Explicit left-to-right/right-to-left direction is already reflected in
		// the saved line and glyph pens; this path never creates new bidi positions.
		if line["sourceDirectionality"] == "LTR" || line["sourceDirectionality"] == "RTL" {
			line["sourceDirectionality"] = "AUTO"
		}
		// 间距已计入保存的字形坐标。只校验记录中的值，字符样式仍从原区间读取。
		if styleID, ok := line["styleId"].(int32); ok && styleID > 0 {
			style, found := styles[uint32(styleID)]
			if !found {
				return nil, fmt.Errorf("列表段落缺少样式 %d", styleID)
			}
			var paragraph ListParagraph
			if err := paragraph.applySpacing(style); err != nil {
				return nil, err
			}
			line["styleId"] = int32(0)
		}
		if err := checkComponentTextLine(line); err != nil {
			return nil, err
		}
		starts[i], groups[i] = offset, group
		offset += uint32(TextUTF16Length(paragraphs[i]) + 1)
	}
	glyphs := textOutlineRecords(text, derived, true)
	if len(glyphs) == 0 {
		return nil, fmt.Errorf("列表段落缺少已保存的标记和字形")
	}
	markers := make(map[int]uint32)
	var pending []int
	for i, item := range glyphs {
		g, _ := item.(map[string]any)
		first, ok := g["firstCharacter"].(uint32)
		if !ok {
			pending = append(pending, i)
			continue
		}
		if prefix != nil && first >= prefix.end {
			return nil, fmt.Errorf("保存的列表字形超出可见范围")
		}
		if len(pending) == 0 {
			continue
		}
		line := sort.Search(len(starts), func(j int) bool { return starts[j] > first }) - 1
		if line < 0 || groups[line] < 0 {
			return nil, fmt.Errorf("保存的列表标记缺少对应段落")
		}
		pos, _ := g["position"].(map[string]any)
		for _, idx := range pending {
			m, _ := glyphs[idx].(map[string]any)
			xy, _ := m["position"].(map[string]any)
			if xy["y"] != pos["y"] {
				return nil, fmt.Errorf("保存的列表标记未与内容同线")
			}
			markers[idx] = starts[groups[line]]
		}
		seen[line] = true
		pending = nil
	}
	if len(pending) > 0 {
		if prefix == nil || len(pending) != 1 || pending[0] == 0 {
			return nil, fmt.Errorf("末尾列表标记缺少对应文字")
		}
		index := pending[0]
		glyph, _ := glyphs[index].(map[string]any)
		pen, _ := glyph["position"].(map[string]any)
		previous, _ := glyphs[index-1].(map[string]any)
		previousPen, _ := previous["position"].(map[string]any)
		character, ok := previous["firstCharacter"].(uint32)
		if !ok || pen["y"] != prefix.baseline || previousPen["y"] != prefix.baseline {
			return nil, fmt.Errorf("保存的列表省略号未与末行同线")
		}
		paragraph := sort.Search(len(starts), func(i int) bool { return starts[i] > character }) - 1
		if paragraph < 0 || prefix.end >= starts[paragraph]+uint32(TextUTF16Length(paragraphs[paragraph])) {
			return nil, fmt.Errorf("保存的列表省略号缺少段内截断位置")
		}
		markers[index] = character
	}
	for i, g := range groups {
		if g >= 0 && !seen[i] && (prefix == nil || starts[i] < prefix.end) {
			return nil, fmt.Errorf("列表第 %d 段缺少实际保存的标记", i+1)
		}
	}
	return markers, nil
}

// CheckArchivedListDrawing admits a stored list only when its real marker shapes survive decoding.
func (d *Document) CheckArchivedListDrawing(ctx context.Context, node Node, source, derived map[string]any) error {
	if !hasSourceTextList(source) {
		return fmt.Errorf("文字段落需要保留缩进或列表样式")
	}
	glyphs, _, err := d.DecodeSourceTextDrawing(ctx, node, source, derived)
	if err != nil {
		return err
	}
	if len(glyphs) == 0 {
		return fmt.Errorf("列表缺少可绘制的原始字形")
	}
	return nil
}

// ArchivedListExportHeight 根据存档的行坐标计算列表的导出高度。
func ArchivedListExportHeight(node Node, source, derived map[string]any) (float32, error) {
	if !hasSourceTextList(source) {
		return node.Height, nil
	}
	_, derived = NativeTextIndexes(node.Text, source, derived)
	if err := checkPlacedTextBaselines(node.Text, derived); err != nil {
		return 0, err
	}
	height := node.Height
	for _, item := range derived["baselines"].([]any) {
		line := item.(map[string]any)
		y, explicit := line["lineY"].(float32)
		if !explicit {
			position := line["position"].(map[string]any)
			ascent, _ := line["lineAscent"].(float32)
			y = position["y"].(float32) - ascent
		}
		bottom := y + line["lineHeight"].(float32)
		if !finite(bottom) {
			return 0, fmt.Errorf("归档列表的行边界无效")
		}
		height = max(height, bottom)
	}
	return height, nil
}

func assignListMarkerCharacters(text string, source, derived map[string]any, glyphs []TextOutline) error {
	markers, err := archivedListMarkers(text, source, derived)
	if err != nil {
		return err
	}
	return assignListGlyphCharacters(markers, glyphs)
}

func assignListGlyphCharacters(markers map[int]uint32, glyphs []TextOutline) error {
	for idx, character := range markers {
		if idx >= len(glyphs) {
			return fmt.Errorf("列表缺少原始字形轮廓")
		}
		glyphs[idx].FirstCharacter = new(character)
	}
	return nil
}
