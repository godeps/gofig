package codec

import (
	"fmt"
	"sort"

	"github.com/godeps/gofig/codec/kiwi"
)

// FIG 独立计算链接框和下划线宽度，允许一个 1/64 像素的度量差。
const textGeometryTolerance = 1.0 / 64

type textLinkTarget struct {
	url    string
	guid   ID
	toNode bool
	newTab bool
}

func savedTextLink(fields map[string]any) (textLinkTarget, bool) {
	url, hasURL := fields["url"].(string)
	guid, toNode := styleGUID(fields["guid"])
	newTab, hasNewTab := fields["openInNewTab"].(bool)
	return textLinkTarget{url, guid, toNode, newTab}, fields["cmsTarget"] == nil &&
		(fields["url"] == nil || hasURL) && (fields["guid"] == nil || toNode) &&
		(fields["openInNewTab"] == nil || hasNewTab) && (url != "") != toNode
}

type savedUnderlineRow struct {
	style     uint32
	y, height float32
}

type savedUnderlineSpan struct {
	left, right float32
	valid       bool
}

// Descenders can split an archived underline into several painted rectangles.
// Their outer edges still identify the original hyperlink box.
func savedUnderlineSpans(rects []TextDecorationRect) map[savedUnderlineRow]savedUnderlineSpan {
	spans := make(map[savedUnderlineRow]savedUnderlineSpan)
	for _, rect := range rects {
		key := savedUnderlineRow{rect.StyleID, rect.Y, rect.Height}
		previous, found := spans[key]
		if !found {
			spans[key] = savedUnderlineSpan{rect.X, rect.X + rect.Width, true}
			continue
		}
		previous.valid = previous.valid && rect.X >= previous.right
		previous.right = max(previous.right, rect.X+rect.Width)
		spans[key] = previous
	}
	return spans
}

// PlacedTextDecorationStyles 将放置缓存的装饰编号关联到当前组件文字的字符样式。
// 链接框的目标和边界必须同时匹配保存行中的字符区间，原始缓存和属性表保持原样。
// 调用方先用 CheckPlacedTextRuns 和 NativeTextRuns 校验基线与样式区间。
func PlacedTextDecorationStyles(source, derived map[string]any, ranges []TextStyleRange, styles map[uint32]TextRunStyle,
	rects []TextDecorationRect) ([]TextDecorationRect, error) {
	boxes, _ := derived["hyperlinkBoxes"].([]any)
	if len(rects) == 0 || len(boxes) == 0 {
		return rects, nil
	}
	if len(boxes) > 20_000 {
		return nil, kiwi.ErrLimit
	}
	table := TextStyleTable(source)
	linkSpans := make(map[textLinkTarget][]TextStyleRange)
	for _, span := range ranges {
		fields, _ := table[span.StyleID]["hyperlink"].(map[string]any)
		if target, ok := savedTextLink(fields); ok && hasTextDecoration(styles[span.StyleID].Node) && CheckOccurrenceHyperlink(fields) == nil {
			linkSpans[target] = append(linkSpans[target], span)
		}
	}
	lines, _ := derived["baselines"].([]any)
	if len(linkSpans) == 0 || len(lines) == 0 {
		return rects, nil
	}
	pens := textBoundaryPens(derived)
	underlines := savedUnderlineSpans(rects)
	aliases := make(map[uint32]uint32)
	resolved := make([]TextDecorationRect, 0, len(rects))
	// 限制畸形稿件里重复框、装饰和区间组合的验证工作量。
	comparisons := 0
	for _, rect := range rects {
		original := rect.StyleID
		direct := hasTextDecoration(styles[original].Node)
		if original == 0 {
			resolved = append(resolved, rect)
			continue
		}
		whole := underlines[savedUnderlineRow{original, rect.Y, rect.Height}]
		var matched uint32
		var foundBox bool
		for _, item := range boxes {
			comparisons++
			if comparisons > 1<<20 {
				return nil, kiwi.ErrLimit
			}
			box, _ := item.(map[string]any)
			bounds, ok := box["bounds"].(map[string]any)
			if !ok {
				continue
			}
			x, xOK := bounds["x"].(float32)
			y, yOK := bounds["y"].(float32)
			w, wOK := bounds["w"].(float32)
			h, hOK := bounds["h"].(float32)
			if !xOK || !yOK || !wOK || !hOK || w <= 0 || h <= 0 ||
				!finite(y) || !finite(y+h) ||
				!(textCoordinatesMatch(x, rect.X) && textCoordinatesMatch(x+w, rect.X+rect.Width) ||
					whole.valid && textCoordinatesMatch(x, whole.left) && textCoordinatesMatch(x+w, whole.right)) ||
				!(rect.Y < y+h+textGeometryTolerance && rect.Y+rect.Height > y-textGeometryTolerance) {
				continue
			}
			if foundBox {
				return nil, fmt.Errorf("FIG 保存的装饰样式 %d 对应多个链接框", original)
			}
			foundBox = true
			target, ok := savedTextLink(box)
			if !ok {
				continue
			}
			for _, span := range linkSpans[target] {
				comparisons++
				if comparisons > 1<<20 {
					return nil, kiwi.ErrLimit
				}
				boxBounds := Bounds{X: x, Y: y, Width: w, Height: h}
				decoration := styles[span.StyleID].Node.TextFormat.Decoration
				if !linkSpanMatchesBox(lines, pens, span, boxBounds, rect.Bounds, decoration) {
					continue
				}
				if matched != 0 {
					return nil, fmt.Errorf("FIG 保存的装饰样式 %d 对应多个字符区间", original)
				}
				matched = span.StyleID
			}
		}
		if matched == 0 {
			rowLink, _ := table[original]["hyperlink"].(map[string]any)
			if !direct || foundBox || len(rowLink) != 0 || aliases[original] != 0 {
				return nil, fmt.Errorf("FIG 保存的装饰样式 %d 无法对齐到当前文字的链接区间", original)
			}
		} else {
			if (direct || table[original] != nil) && matched != original ||
				aliases[original] != 0 && aliases[original] != matched {
				return nil, fmt.Errorf("FIG 保存的装饰样式 %d 与当前字符样式 %d 冲突", original, matched)
			}
			aliases[original], rect.StyleID = matched, matched
		}
		resolved = append(resolved, rect)
	}
	return resolved, nil
}

type textBoundaryPen struct {
	x, y       float32
	conflicted bool
}

func textBoundaryPens(derived map[string]any) map[uint32]textBoundaryPen {
	glyphs, _ := derived["glyphs"].([]any)
	pens := make(map[uint32]textBoundaryPen, len(glyphs))
	for _, item := range glyphs {
		glyph, _ := item.(map[string]any)
		char, cOK := glyph["firstCharacter"].(uint32)
		pos, _ := glyph["position"].(map[string]any)
		x, xOK := pos["x"].(float32)
		y, yOK := pos["y"].(float32)
		if !cOK || !xOK || !yOK || !finite(x) || !finite(y) {
			continue
		}
		next := textBoundaryPen{x: x, y: y}
		old, seen := pens[char]
		next.conflicted = seen && old != next
		pens[char] = next
	}
	return pens
}

func linkSpanMatchesBox(lines []any, pens map[uint32]textBoundaryPen, span TextStyleRange, box Bounds,
	ink Bounds, decoration string) bool {
	// 放置基线由 CheckPlacedTextRuns 核对过，按 UTF-16 范围排列。
	first := sort.Search(len(lines), func(i int) bool {
		line, _ := lines[i].(map[string]any)
		end, _ := line["endCharacter"].(uint32)
		return end > uint32(span.Start)
	})
	for _, item := range lines[first:] {
		line, _ := item.(map[string]any)
		start, _ := line["firstCharacter"].(uint32)
		end, _ := line["endCharacter"].(uint32)
		if int(start) >= span.End {
			break
		}
		top, topOK := line["lineY"].(float32)
		height, _ := line["lineHeight"].(float32)
		pos, _ := line["position"].(map[string]any)
		penX, _ := pos["x"].(float32)
		penY, _ := pos["y"].(float32)
		// The clickable box follows the face metrics. Underline ink can cross its
		// bottom edge, but must stay on the same line and below its baseline.
		decorationY := ink.Y + ink.Height/2
		if !topOK || !finite(top) || ink.Y < top-textGeometryTolerance || ink.Y+ink.Height > top+height+textGeometryTolerance || !(box.Y >= top-textGeometryTolerance && box.Y+box.Height <= top+height+textGeometryTolerance) ||
			decoration == "UNDERLINE" && decorationY < penY || decoration == "STRIKETHROUGH" && decorationY >= penY {
			continue
		}
		left, leftOK := pens[max(start, uint32(span.Start))]
		if !leftOK || left.conflicted || !textCoordinatesMatch(left.y, penY) || !textCoordinatesMatch(left.x, box.X) {
			continue
		}
		if span.End < int(end) {
			right, ok := pens[uint32(span.End)]
			if ok && !right.conflicted && textCoordinatesMatch(right.y, penY) && textCoordinatesMatch(right.x, box.X+box.Width) {
				return true
			}
		} else if width, ok := line["width"].(float32); ok && textCoordinatesMatch(penX+width, box.X+box.Width) {
			return true
		}
	}
	return false
}

func textCoordinatesMatch(a, b float32) bool {
	distance := a - b
	return distance >= -textGeometryTolerance && distance <= textGeometryTolerance
}
