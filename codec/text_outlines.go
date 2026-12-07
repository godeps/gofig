package codec

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/godeps/gofig/codec/kiwi"
)

// checkPlacedTextBaselines 核对段落使用的保存行。字形自身的位置用于绘制，
// 因为同一基线上的字形也可能带独立的偏移。
func checkPlacedTextBaselines(text string, derived map[string]any) error {
	return checkPlacedBaselineLength(uint32(TextUTF16Length(text)), derived)
}

func checkPlacedBaselineLength(length uint32, derived map[string]any) error {
	lines, _ := derived["baselines"].([]any)
	if len(lines) == 0 || len(lines) > 20_000 {
		return errors.New("实例段落的 baselines 缺失或超限")
	}
	var previous uint32
	for i, item := range lines {
		line, _ := item.(map[string]any)
		start, startOK := line["firstCharacter"].(uint32)
		end, endOK := line["endCharacter"].(uint32)
		height, heightOK := line["lineHeight"].(float32)
		position, _ := line["position"].(map[string]any)
		x, xOK := position["x"].(float32)
		y, yOK := position["y"].(float32)
		if !startOK || !endOK || start < previous || end < start || end > length ||
			!heightOK || !finite(height) || height <= 0 || !xOK || !yOK || !finite(x) || !finite(y) {
			return fmt.Errorf("实例段落的 baselines[%d] 范围或位置无效", i)
		}
		previous = end
	}
	if truncation, ok := derived["truncationStartIndex"].(int32); previous != length && (!ok || truncation < 0) {
		return errors.New("实例段落的 baselines 未覆盖当前字符")
	}
	return nil
}

// Some Figma text caches address scalar values rather than UTF-16 code units.
// A one-line, unstyled assignment can prove this convention when every scalar
// has exactly one consecutive archived glyph and the baseline spans all of them.
func checkPlainPlacedBaselines(text string, derived map[string]any) error {
	err := checkPlacedTextBaselines(text, derived)
	if err == nil {
		return nil
	}
	length, ok := verifiedScalarBaseline(text, derived)
	if !ok {
		return err
	}
	return checkPlacedBaselineLength(uint32(length), derived)
}

func verifiedScalarBaseline(text string, derived map[string]any) (int, bool) {
	runes := utf8.RuneCountInString(text)
	if runes == TextUTF16Length(text) || strings.ContainsAny(text, "\r\n") {
		return 0, false
	}
	lines, _ := derived["baselines"].([]any)
	glyphs, _ := derived["glyphs"].([]any)
	if len(lines) != 1 || len(glyphs) != runes {
		return 0, false
	}
	line, _ := lines[0].(map[string]any)
	if line["firstCharacter"] != uint32(0) || line["endCharacter"] != uint32(runes) {
		return 0, false
	}
	characters := []rune(text)
	for i, item := range glyphs {
		glyph, _ := item.(map[string]any)
		if points, ok := glyph["emojiCodePoints"].([]any); ok && (len(points) != 1 || !matchesEmojiScalars(characters[i:], points)) {
			return 0, false
		}
		if glyph["firstCharacter"] != uint32(i) {
			return 0, false
		}
	}
	return runes, true
}

// SavedGlyphsCoverLiteral checks one original glyph per character of an assigned
// literal, using the indexing convention established by this placement's baseline.
func SavedGlyphsCoverLiteral(text string, derived map[string]any) bool {
	glyphs, _ := derived["glyphs"].([]any)
	if len(glyphs) == 0 {
		return false
	}
	if length, ok := verifiedScalarBaseline(text, derived); ok {
		return checkPlacedBaselineLength(uint32(length), derived) == nil
	}
	if checkPlacedTextBaselines(text, derived) != nil {
		return false
	}
	runes := []rune(text)
	var index int
	var offset uint32
	for _, item := range glyphs {
		glyph, _ := item.(map[string]any)
		if index >= len(runes) || glyph["firstCharacter"] != offset {
			return false
		}
		width := 1
		if points, ok := glyph["emojiCodePoints"].([]any); ok {
			if !matchesEmojiScalars(runes[index:], points) {
				return false
			}
			width = len(points)
		}
		for _, r := range runes[index : index+width] {
			offset += uint32(utf16.RuneLen(r))
		}
		index += width
	}
	return index == len(runes)
}

// TextOutline 保存源文字的基线、旋转和以 em 为单位的只读轮廓。
type TextOutline struct {
	X, Y, FontSize, Rotation float32
	Advance                  float32
	HasAdvance               bool
	Emoji                    string
	Commands                 []byte
	FirstCharacter, StyleID  *uint32
}

// TextOutlineRecords 返回落在截断范围内的已排版字形记录。
func TextOutlineRecords(text string, derived map[string]any) []any {
	return textOutlineRecords(text, derived, false)
}

// SavedTextOutlineRecords 读取分段或带装饰的源水平字形，也保留旧稿的轮廓选择规则。
func SavedTextOutlineRecords(text string, source, derived map[string]any) []any {
	decorations, _ := derived["decorations"].([]any)
	return textOutlineRecords(text, derived, HasTextRuns(source) || len(decorations) != 0)
}

func textOutlineRecords(text string, derived map[string]any, keepHorizontal bool) []any {
	glyphs, _ := derived["glyphs"].([]any)
	if len(glyphs) == 0 {
		return nil
	}
	offsets, _ := derived["logicalIndexToCharacterOffsetMap"].([]any)
	baselines, _ := derived["baselines"].([]any)
	if !keepHorizontal && len(baselines) == 1 && len(offsets) == TextUTF16Length(text)+1 {
		baseline, _ := baselines[0].(map[string]any)
		position, _ := baseline["position"].(map[string]any)
		shaped := slices.ContainsFunc(glyphs, func(value any) bool {
			glyph, _ := value.(map[string]any)
			if points, _ := glyph["emojiCodePoints"].([]any); len(points) != 0 {
				return true
			}
			rotation, _ := glyph["rotation"].(float32)
			pen, _ := glyph["position"].(map[string]any)
			penY, penOK := pen["y"].(float32)
			positionY, positionOK := position["y"].(float32)
			return rotation != 0 || penOK != positionOK || penY != positionY
		})
		if !shaped {
			return nil
		}
	}
	if index, ok := derived["truncationStartIndex"].(int32); ok && index >= 0 {
		glyphs = glyphs[:min(len(glyphs), int(index))]
	}
	return glyphs
}

// DecodeTextOutlines 校验已排版字形及它们引用的路径数据。
func (d *Document) DecodeTextOutlines(ctx context.Context, text string, derived map[string]any) ([]TextOutline, error) {
	return d.decodeTextOutlines(ctx, textOutlineRecords(text, derived, false))
}

func (d *Document) decodeTextOutlines(ctx context.Context, records []any) ([]TextOutline, error) {
	if len(records) > 20_000 {
		return nil, kiwi.ErrLimit
	}
	for _, item := range records {
		glyph, _ := item.(map[string]any)
		index, exists := glyph["commandsBlob"].(uint32)
		if _, found := d.Blob(index); !exists || !found {
			// 旧归档也会保存仅有位置信息的字形，缺少轮廓时重新排版整层文字。
			return nil, nil
		}
	}
	outlines := make([]TextOutline, 0, len(records))
	for _, item := range records {
		glyph, _ := item.(map[string]any)
		var emoji strings.Builder
		if points, ok := glyph["emojiCodePoints"].([]any); ok {
			if len(points) > 32 {
				return nil, errors.New("FIG 表情字形码位超限")
			}
			for _, point := range points {
				u, ok := point.(uint32)
				r := rune(u)
				if !ok || u == 0 || !utf8.ValidRune(r) {
					return nil, errors.New("FIG 表情字形码位无效")
				}
				emoji.WriteRune(r)
			}
		}
		pen, _ := glyph["position"].(map[string]any)
		x, xOK := pen["x"].(float32)
		y, yOK := pen["y"].(float32)
		size, sizeOK := glyph["fontSize"].(float32)
		rotation, _ := glyph["rotation"].(float32)
		if !xOK || !yOK || !sizeOK || size <= 0 || slices.ContainsFunc([]float32{x, y, size, rotation}, func(value float32) bool {
			return math.IsNaN(float64(value)) || math.IsInf(float64(value), 0)
		}) {
			return nil, errors.New("FIG 保存的字形位置或尺寸无效")
		}
		commands, _ := d.Blob(glyph["commandsBlob"].(uint32))
		if err := validatePath(ctx, commands); err != nil {
			return nil, err
		}
		outline := TextOutline{X: x, Y: y, FontSize: size, Rotation: rotation, Commands: commands, Emoji: emoji.String()}
		if advance, ok := glyph["advance"].(float32); ok {
			value := advance * size
			if !finite(value) {
				return nil, errors.New("FIG 保存的字形宽度无效")
			}
			outline.Advance, outline.HasAdvance = value, true
		}
		if index, ok := glyph["firstCharacter"].(uint32); ok {
			outline.FirstCharacter = &index
		}
		if style, ok := glyph["styleID"].(uint32); ok {
			outline.StyleID = &style
		}
		outlines = append(outlines, outline)
	}
	return outlines, nil
}

// SavedTextOutlines 读取原稿的文字轮廓。新建和修改过的文字由原生排版器处理。
func (d *Document) SavedTextOutlines(ctx context.Context, id ID) ([]TextOutline, error) {
	outlines, _, err := d.SavedGlyphDrawing(ctx, id)
	return outlines, err
}

// SavedGlyphDrawing 同时读取源文件中排好位置的字形和同一坐标系下的装饰。
func (d *Document) SavedGlyphDrawing(ctx context.Context, id ID) ([]TextOutline, []Bounds, error) {
	node, found := d.Node(id)
	if !found || node.Kind != "TEXT" {
		return nil, nil, errors.New("只有文字图层可读取字形轮廓")
	}
	source, derived, err := d.TextData(ctx, id)
	if err != nil {
		return nil, nil, err
	}
	outlines, styled, err := d.DecodeSourceTextDrawing(ctx, node, source, derived)
	rects := make([]Bounds, 0, len(styled))
	for _, rect := range styled {
		rects = append(rects, rect.Bounds)
	}
	return outlines, rects, err
}

// TextDecorationRect 是带源字符样式编号的装饰矩形。
type TextDecorationRect struct {
	Bounds
	StyleID uint32
}

// DecodeSourceTextDrawing retains horizontal positions when live shaping cannot
// reproduce the archived optical-size or variation coordinates.
func (d *Document) DecodeSourceTextDrawing(ctx context.Context, node Node, source, derived map[string]any) ([]TextOutline, []TextDecorationRect, error) {
	source, derived = NativeTextIndexes(node.Text, source, derived)
	if node.HasHangingList(source) && node.TextFormat.Truncate {
		markers, err := archivedTruncatedListMarkers(node, source, derived)
		if err != nil {
			return nil, nil, err
		}
		glyphs, rects, err := d.DecodePlacedTextDrawing(ctx, node.Text, derived)
		if err == nil {
			err = assignListGlyphCharacters(markers, glyphs)
		}
		return glyphs, rects, err
	}
	if node.ArchivedFontLayoutError() != nil || hasSourceTextList(source) {
		return d.DecodePlacedStyledTextDrawing(ctx, node.Text, source, derived)
	}
	return d.DecodeSavedTextDrawing(ctx, node.Text, source, derived)
}

// DecodeSavedTextDrawing 读取源字形及装饰。分段和有装饰的水平字形保留原排版。
func (d *Document) DecodeSavedTextDrawing(ctx context.Context, text string, source, derived map[string]any) ([]TextOutline, []TextDecorationRect, error) {
	return d.decodeTextDrawing(ctx, SavedTextOutlineRecords(text, source, derived), derived)
}

// DecodePlacedStyledTextDrawing associates the already-shaped marker with its original list style.
func (d *Document) DecodePlacedStyledTextDrawing(ctx context.Context, text string, source, derived map[string]any) ([]TextOutline, []TextDecorationRect, error) {
	glyphs, rects, err := d.DecodePlacedTextDrawing(ctx, text, derived)
	if err == nil {
		err = assignListMarkerCharacters(text, source, derived, glyphs)
	}
	return glyphs, rects, err
}

// DecodePlacedTextDrawing 读取放置缓存的字形，保留已经计算出的水平位置。
func (d *Document) DecodePlacedTextDrawing(ctx context.Context, text string, derived map[string]any) ([]TextOutline, []TextDecorationRect, error) {
	return d.decodeTextDrawing(ctx, textOutlineRecords(text, derived, true), derived)
}

func (d *Document) decodeTextDrawing(ctx context.Context, records []any, derived map[string]any) ([]TextOutline, []TextDecorationRect, error) {
	outlines, err := d.decodeTextOutlines(ctx, records)
	if err != nil || len(outlines) == 0 {
		return outlines, nil, err
	}
	rects, err := StyledTextDecorationRects(derived)
	return outlines, rects, err
}

// TextDecorationRects 返回不含字符样式编号的装饰几何。
func TextDecorationRects(derived map[string]any) ([]Bounds, error) {
	styled, err := StyledTextDecorationRects(derived)
	if err != nil {
		return nil, err
	}
	var rects []Bounds
	for _, rect := range styled {
		rects = append(rects, rect.Bounds)
	}
	return rects, nil
}

// StyledTextDecorationRects 读取 Figma 按字符样式保存的下划线或删除线矩形。
func StyledTextDecorationRects(derived map[string]any) ([]TextDecorationRect, error) {
	rows, _ := derived["decorations"].([]any)
	var result []TextDecorationRect
	for _, value := range rows {
		row, ok := value.(map[string]any)
		if !ok {
			return nil, errors.New("FIG 文字装饰记录无效")
		}
		style, _ := row["styleID"].(uint32)
		rects, _ := row["rects"].([]any)
		if len(rects) > 20_000-len(result) {
			return nil, kiwi.ErrLimit
		}
		for _, item := range rects {
			rect, _ := item.(map[string]any)
			x, xOK := rect["x"].(float32)
			y, yOK := rect["y"].(float32)
			w, wOK := rect["w"].(float32)
			h, hOK := rect["h"].(float32)
			if !xOK || !yOK || !wOK || !hOK || !finite(x) || !finite(y) || !finite(w) || !finite(h) ||
				w < 0 || h < 0 {
				return nil, errors.New("FIG 文字装饰矩形无效")
			}
			if w > 0 && h > 0 {
				result = append(result, TextDecorationRect{Bounds: Bounds{X: x, Y: y, Width: w, Height: h}, StyleID: style})
			}
		}
	}
	return result, nil
}

// CanPaintTextOutlines 检查当前原生轮廓绘制可以保留整层的文字外观。
func CanPaintTextOutlines(node Node, fills, strokes []Paint) bool {
	return CanPaintSavedGlyphDrawing(node, fills, strokes, nil)
}

// CanPaintSavedGlyphDrawing 检查字形与缓存的装饰能否用有效画笔一起还原。
func CanPaintSavedGlyphDrawing(node Node, fills, strokes []Paint, rects []Bounds) bool {
	decoration := node.TextFormat.Decoration
	decorationOK := decoration == "" || decoration == "NONE" || (decoration == "UNDERLINE" || decoration == "STRIKETHROUGH") && len(rects) != 0
	return node.Kind == "TEXT" && decorationOK &&
		!slices.ContainsFunc(strokes, func(p Paint) bool { return p.Visible && p.Opacity > 0 }) &&
		!slices.ContainsFunc(fills, func(p Paint) bool {
			if !p.Visible || p.Opacity <= 0 {
				return false
			}
			if p.Bound {
				return true
			}
			switch p.Kind {
			case "SOLID", "PATTERN", "NOISE", "CUSTOM":
				return false
			case "GRADIENT_LINEAR", "GRADIENT_RADIAL", "GRADIENT_ANGULAR", "GRADIENT_DIAMOND":
				return p.Gradient == nil || len(p.Gradient.Stops) < 2
			case "IMAGE":
				return CheckImagePaint(p) != nil
			default:
				return true
			}
		})
}

// TextUTF16Length 返回 FIG 字形偏移使用的 UTF-16 码元数。
func TextUTF16Length(text string) int {
	length := 0
	for _, char := range text {
		length += utf16.RuneLen(char)
	}
	return length
}

// SavedGlyphStyles 按原文位置给轮廓关联样式，并校验保存的装饰分组。
func SavedGlyphStyles(ranges []TextStyleRange, styles map[uint32]TextRunStyle, glyphs []TextOutline, rects []TextDecorationRect) ([]uint32, error) {
	for _, rect := range rects {
		style, found := styles[rect.StyleID]
		if !found || !hasTextDecoration(style.Node) {
			return nil, errors.New("FIG 保存的装饰引用无效的字符样式")
		}
	}
	ids, err := SavedGlyphStyleIDs(ranges, styles, glyphs)
	if err != nil {
		return nil, err
	}
	if len(rects) == 0 {
		for i, id := range ids {
			if len(glyphs[i].Commands) != 0 && hasTextDecoration(styles[id].Node) {
				return nil, errors.New("FIG 缺少装饰文字的源矩形")
			}
		}
	}
	return ids, nil
}

// SavedGlyphStyleIDs maps the archived glyph positions to the active source
// runs. A caller painting decorations separately must validate each run's style.
func SavedGlyphStyleIDs(ranges []TextStyleRange, styles map[uint32]TextRunStyle, glyphs []TextOutline) ([]uint32, error) {
	result := make([]uint32, len(glyphs))
	for i, glyph := range glyphs {
		if glyph.Rotation != 0 {
			return nil, errors.New("分段文字的旋转字形需要额外路径绘制能力")
		}
		var id uint32
		if glyph.FirstCharacter != nil {
			index := *glyph.FirstCharacter
			run := sort.Search(len(ranges), func(i int) bool { return uint32(ranges[i].End) > index })
			if run == len(ranges) {
				return nil, errors.New("FIG 保存的字形超出原文范围")
			}
			id = ranges[run].StyleID
		} else if glyph.StyleID != nil {
			id = *glyph.StyleID
		} else {
			return nil, errors.New("FIG 保存的字形缺少字符位置和样式编号")
		}
		_, found := styles[id]
		if !found {
			return nil, errors.New("FIG 保存的字形引用不存在的字符样式")
		}
		result[i] = id
	}
	return result, nil
}

func hasTextDecoration(node Node) bool {
	return node.TextFormat.Decoration == "UNDERLINE" || node.TextFormat.Decoration == "STRIKETHROUGH"
}
