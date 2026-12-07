package codec

import (
	"context"
	"fmt"
	"unicode/utf16"
)

// KeepSourceTextRunFace 保留物理富文本中由固定复合字重令牌和源排版共同证明的字体。
func (r *StyleResolver) KeepSourceTextRunFace(ctx context.Context, before, after Node,
	declaration map[string]any, scope *VariableScope) (Node, error) {
	if before.FontStyle == after.FontStyle || before.Text == "" || before.Text != after.Text ||
		before.Width != after.Width || before.Height != after.Height {
		return after, nil
	}
	binding, err := ParsePropertyBinding("FONT_STYLE", declaration)
	if err != nil || !binding.fontWeight {
		return after, nil
	}
	saved := after
	saved.FontStyle, saved.FontPostScript = before.FontStyle, before.FontPostScript
	if TypographyChanged(before, saved) {
		return after, nil
	}
	data, metrics, err := r.document.TextData(ctx, before.ID)
	if err != nil || !HasTextRuns(data) || data["characters"] != before.Text ||
		metrics["characters"] != nil && metrics["characters"] != before.Text {
		return after, err
	}
	data, metrics = NativeTextIndexes(before.Text, data, metrics)
	box, _ := metrics["layoutSize"].(map[string]any)
	if box["x"] != before.Width || box["y"] != before.Height || len(textOutlineRecords(before.Text, metrics, true)) == 0 {
		return after, nil
	}
	font := map[string]any{"family": before.FontFamily, "style": before.FontStyle, "postscript": before.FontPostScript}
	// TS 保留复合令牌之外显式记录的字体和轴。数字字号和行高仍按当前作用域解析。
	if !scope.keepsArchivedRunStyle(font, metrics, declaration) {
		return after, nil
	}
	if err := checkPlacedTextBaselines(before.Text, metrics); err != nil {
		return after, err
	}
	if err := validateTextStyleIDs(before.Text, data, TextStyleTable(data)); err != nil {
		return after, err
	}
	if !archivedInheritedGlyphsCoverText(before, data, metrics) {
		return after, fmt.Errorf("变量文字的源字形未覆盖继承图层字体的字符")
	}
	return saved, nil
}

func archivedInheritedGlyphsCoverText(node Node, data, metrics map[string]any) bool {
	ids, _ := data["characterStyleIDs"].([]any)
	glyphs := textOutlineRecords(node.Text, metrics, true)
	// 列表符号没有字符索引。字符零样式仍包括空格的进位，不能只核对有墨迹的字形。
	counts := make(map[int]int)
	for _, item := range glyphs {
		glyph, _ := item.(map[string]any)
		if offset, ok := glyph["firstCharacter"].(uint32); ok && (int(offset) >= len(ids) || ids[offset] == uint32(0)) {
			if glyph["fontSize"] != node.FontSize {
				return false
			}
			counts[int(offset)]++
		}
	}
	var offset int
	for _, char := range node.Text {
		if char != '\n' && char != '\r' && (offset >= len(ids) || ids[offset] == uint32(0)) && counts[offset] != 1 {
			return false
		}
		offset += utf16.RuneLen(char)
	}
	return true
}

// TextRunsKeepTypography checks whether the actual characters still have the
// same typography after a variable changes a layer's inherited text style.
func (r *StyleResolver) TextRunsKeepTypography(ctx context.Context, before, after Node, scope *VariableScope) (bool, error) {
	if before.Text != after.Text || before.Width != after.Width || before.Text == "" {
		return false, nil
	}
	data, metrics, err := r.document.TextData(ctx, before.ID)
	if err != nil || !HasTextRuns(data) {
		return false, err
	}
	data, metrics = NativeTextIndexes(before.Text, data, metrics)
	if len(textOutlineRecords(before.Text, metrics, true)) == 0 {
		return false, nil
	}
	ranges, old, err := r.NativeTextRuns(ctx, before, data, metrics, scope)
	if err != nil {
		return false, err
	}
	_, current, err := r.NativeTextRuns(ctx, after, data, metrics, scope)
	if err != nil {
		return false, err
	}
	for _, span := range ranges {
		a, b := old[span.StyleID], current[span.StyleID]
		if TypographyChanged(a.Node, b.Node) || a.Weight != b.Weight || a.Italic != b.Italic {
			return false, nil
		}
	}
	return len(ranges) > 0, nil
}

// BoundTextStyleBase supplies the inherited face for a weight binding only
// when every actual character's archived run has its own proven typography.
// The imported node keeps its original, omitted font fields.
func (r *StyleResolver) BoundTextStyleBase(ctx context.Context, node Node, declaration map[string]any, scope *VariableScope) (Node, error) {
	if node.Kind != "TEXT" || node.FontFamily != "" || node.FontStyle != "" || declaration == nil {
		return node, nil
	}
	fallback := node
	fallback.FontFamily, fallback.FontStyle = "Inter", "Regular"
	covered, err := r.TextRunsKeepTypography(ctx, node, fallback, scope)
	if err != nil || !covered {
		return node, err
	}
	return fallback, nil
}
