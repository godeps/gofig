package codec

import (
	"context"
	"errors"
	"maps"
	"strings"
	"unicode/utf8"
)

// SetCanvasCharacters 对应画布的 characters 赋值：以首字符和首段的格式替换全文。
func (d *Document) SetCanvasCharacters(ctx context.Context, id ID, content string) (bool, error) {
	n := d.nodeRef(id)
	if n == nil || n.Kind != "TEXT" {
		return false, errors.New("画布字符赋值需要文字图层")
	}
	source, derived, err := d.TextData(ctx, id)
	if err != nil {
		return false, err
	}
	if !RequiresPlacedTextDrawing(source) {
		changed := n.Text != content || n.HasPropertyVariables()
		return changed, d.SetText(ctx, id, content)
	}
	if len(content) > 1<<20 || !utf8.ValidString(content) || strings.ContainsRune(content, 0) {
		return false, errors.New("FIG 文字无效或过长")
	}
	source, derived = NativeTextIndexes(n.Text, source, derived)
	if err := checkInlineReplacement(n.Text, source, derived); err != nil {
		return false, err
	}
	next := map[string]any{"characters": content}
	used := map[uint32]bool{}
	if ids, _ := source["characterStyleIDs"].([]any); len(ids) != 0 && content != "" {
		if first, _ := ids[0].(uint32); first != 0 {
			newIDs := make([]any, TextUTF16Length(content))
			for i := range newIDs {
				newIDs[i] = first
			}
			next["characterStyleIDs"], used[first] = newIDs, true
		}
	}
	if rows, _ := source["lines"].([]any); len(rows) != 0 {
		first, _ := rows[0].(map[string]any)
		lines := make([]any, strings.Count(content, "\n")+1)
		if first == nil {
			return false, errors.New("FIG 首段记录无效")
		}
		lines[0] = first
		continuation := maps.Clone(first)
		continuation["isFirstLineOfList"] = false
		for i := 1; i < len(lines); i++ {
			lines[i] = continuation
		}
		next["lines"] = lines
		if index, _ := first["styleId"].(int32); index > 0 {
			used[uint32(index)] = true
		}
	}
	if len(used) > 0 {
		var kept []any
		rows, _ := source["styleOverrideTable"].([]any)
		for _, row := range rows {
			entry, _ := row.(map[string]any)
			index, _ := entry["styleID"].(uint32)
			if used[index] {
				kept = append(kept, entry)
			}
		}
		next["styleOverrideTable"] = kept
	}
	return true, d.writeInlineReplacement(ctx, n, content, next)
}
