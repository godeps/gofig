package preview

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	figcodec "github.com/godeps/gofig/codec"
	figrender "github.com/godeps/gofig/render"
)

func (b *frameBuilder) drawTextRuns(ctx context.Context, node figcodec.Node, transform [6]float32,
	source, derived map[string]any, paints []figcodec.Paint, occurrence *figcodec.InstanceOccurrence,
	scope *figcodec.VariableScope, textChanged bool) error {
	if textChanged || occurrence != nil && (occurrence.TextChanged ||
		len(occurrence.FillOutline.Paths) != 0 || len(occurrence.StrokeOutline.Paths) != 0) {
		return fmt.Errorf("分段文字的实例或变量覆盖需要字符级排版")
	}
	source, derived = figcodec.NativeTextIndexes(node.Text, source, derived)
	if err := b.doc.CheckNativeTextRuns(ctx, node, source, derived); err != nil {
		return err
	}
	ranges, styles, err := b.styles.NativeTextRuns(ctx, node, source, derived, scope)
	if err != nil {
		return err
	}
	strokes, err := b.layerPaints(ctx, node.ID, occurrence, true)
	if err != nil {
		return err
	}
	paints = slices.Clone(paints)
	if err := b.resolvePaintVariables(ctx, node.ID, paints, scope); err != nil {
		return err
	}
	baseColors, err := b.styles.TextRunPaints(ctx, node.ID, styles, paints, strokes, scope)
	if err != nil {
		return err
	}
	glyphs, rects, err := b.doc.DecodeSourceTextDrawing(ctx, node, source, derived)
	if err != nil {
		return err
	}
	scale := float32(1)
	if occurrence != nil {
		scale = occurrence.Scale
	}
	// 旧服务编辑路径文字后会同时保留旧路径与旧字形缓存。
	livePaint := occurrence == nil && len(glyphs) > 0 && !node.HasVectorData &&
		b.canShapePaintedRuns(ctx, node, ranges, styles, baseColors, paints, glyphs)
	if livePaint || node.HasVectorData && node.HasStrokeWidth() && len(strokes) != 0 && b.layout.renderer != nil && b.layout.renderer.HasFontFamily(node.FontFamily) {
		glyphs, rects = nil, nil
		derived = nil
	}
	stroke := func() error {
		if err := b.resolvePaintVariables(ctx, node.ID, strokes, scope); err != nil {
			return err
		}
		return b.drawStrokes(ctx, node, shapeDraw(node, transform, figrender.Text, nil), strokes, occurrence)
	}
	if len(glyphs) != 0 {
		ids, err := figcodec.SavedGlyphStyles(ranges, styles, glyphs, rects)
		if err != nil {
			return err
		}
		transform = multiply(transform, [6]float32{scale, 0, 0, 0, scale, 0})
		weight, _ := figcodec.RecordedFontFace(node.FontFamily, node.FontStyle, nil)
		for _, paint := range paints {
			if !visiblePaint(paint) {
				continue
			}
			colors, err := b.styles.TextRunPaints(ctx, node.ID, styles, []figcodec.Paint{paint}, strokes, scope)
			if err != nil {
				return err
			}
			if err := b.drawStyledOutlines(ctx, node, transform, glyphs, rects, ids, paint, colors, styles, weight); err != nil {
				return err
			}
		}
		return stroke()
	}
	if records, _ := derived["glyphs"].([]any); len(records) != 0 {
		return fmt.Errorf("分段文字的源字形缺少可绘制的轮廓")
	}
	if node.Text == "" {
		return nil
	}
	if err := validateLiveTextRuns(node.ID, ranges, styles); err != nil {
		return err
	}
	for _, paint := range paints {
		if !visiblePaint(paint) {
			continue
		}
		colors, err := b.styles.TextRunPaints(ctx, node.ID, styles, []figcodec.Paint{paint}, strokes, scope)
		if err != nil {
			return err
		}
		draw := styledTextDraw(scaleTextMetrics(node, scale), ranges, styles, colors, scale)
		if draw.NamedPostScript != "" || slices.ContainsFunc(draw.TextRuns, func(r figrender.TextRun) bool { return r.NamedPostScript != "" }) {
			if err := b.checkNamedTextLayout(ctx, node, draw); err != nil {
				return err
			}
		}
		draw.Transform = transform
		if err := b.setTextPaint(ctx, node.ID, &draw, paint); err != nil {
			return err
		}
		if paint.Kind == "SOLID" {
			for _, run := range draw.TextRuns {
				draw.CastsShadow = draw.CastsShadow || run.ARGB>>24 != 0
				draw.OpaquePaint = draw.OpaquePaint || run.ARGB>>24 == 255
			}
		}
		b.frame.Draws = append(b.frame.Draws, draw)
		if err := b.checkDrawLimit(0); err != nil {
			return err
		}
	}
	return stroke()
}

// 旧画布在所需字体齐全时为非纯色文字及带装饰的区间重新排版。来源不明的字形、路径文字
// 和缺失的字族仍需用文件记录的位置，避免用替代字体绘制保存字形。
func (b *frameBuilder) canShapePaintedRuns(ctx context.Context, node figcodec.Node, ranges []figcodec.TextStyleRange,
	styles map[uint32]figcodec.TextRunStyle, colors map[uint32]figcodec.Paint, paints []figcodec.Paint,
	glyphs []figcodec.TextOutline) bool {
	if b.layout.renderer == nil || slices.ContainsFunc(glyphs, func(g figcodec.TextOutline) bool {
		return g.Rotation != 0 || g.Emoji != ""
	}) {
		return false
	}
	complex := func(p figcodec.Paint) bool { return visiblePaint(p) && p.Kind != "SOLID" }
	painted := slices.ContainsFunc(paints, complex)
	for _, style := range styles {
		decoration := style.Node.TextFormat.Decoration
		painted = painted || slices.ContainsFunc(style.Fills, complex) || decoration != "" && decoration != "NONE"
		if !b.layout.renderer.HasFontFamily(style.Node.FontFamily) {
			return false
		}
	}
	if !painted || validateLiveTextRuns(node.ID, ranges, styles) != nil {
		return false
	}
	draw := styledTextDraw(node, ranges, styles, colors, 1)
	_, _, ok := b.layout.renderer.MeasureTextBox(ctx, draw, max(node.Width, 1))
	return ok
}

func validateLiveTextRuns(id figcodec.ID, ranges []figcodec.TextStyleRange, styles map[uint32]figcodec.TextRunStyle) error {
	for _, span := range ranges {
		style := styles[span.StyleID]
		if err := style.Node.ArchivedFontLayoutError(); err != nil && len(style.Node.FontAxes) == 0 {
			weight, italic := figcodec.RecordedFontFace(style.Node.FontFamily, style.Node.FontStyle, nil)
			if style.Node.NamedOpticalFace() == "" || weight != style.Weight || italic != style.Italic {
				return fmt.Errorf("图层 %s 文字轮廓: %w", id, err)
			}
		}
	}
	return nil
}

func styledTextDraw(node figcodec.Node, ranges []figcodec.TextStyleRange, styles map[uint32]figcodec.TextRunStyle,
	paints map[uint32]figcodec.Paint, scale float32) figrender.Draw {
	draw := TextDraw(node)
	if len(ranges) == 0 {
		return draw
	}
	// 只在原文位置切分；显示大小写可以改变 UTF-8 字节数和字形数。
	offsets := textRunOffsets(node.Text, ranges)
	parts := displayTextRuns(node.Text, ranges, styles, offsets)
	var text strings.Builder
	draw.TextRuns = make([]figrender.TextRun, 0, len(ranges))
	for i, span := range ranges {
		if parts[i] == "" {
			continue
		}
		text.WriteString(parts[i])
		style := styles[span.StyleID]
		styled := scaleTextMetrics(style.Node, scale)
		paint := paints[span.StyleID]
		draw.TextRuns = append(draw.TextRuns, figrender.TextRun{
			End: text.Len(), ARGB: argb(paint.Color, paint.Opacity),
			FontFamily: styled.FontFamily, NamedPostScript: styled.NamedOpticalFace(), FontSize: styled.FontSize,
			FontWeight: uint16(style.Weight), FontItalic: style.Italic, FontFeatures: renderFontFeatures(styled.FontFeatures), FontAxes: renderFontAxes(styled.FontAxes), DetachedOpticalSize: styled.DetachedOpticalSize,
			LineHeight: styled.LineHeight.Pixels(styled.FontSize), LetterSpacing: styled.LetterSpacing.Pixels(styled.FontSize),
			Decoration: styled.TextFormat.Decoration, DecorationPaint: decorationPaint(styled.TextFormat),
		})
	}
	draw.Characters = text.String()
	return draw
}

func textRunOffsets(text string, ranges []figcodec.TextStyleRange) []int {
	offsets := make([]int, len(ranges)+1)
	unit, run := 0, 0
	for offset, char := range text {
		if unit == ranges[run].End {
			run++
			offsets[run] = offset
		}
		unit += utf16.RuneLen(char)
	}
	offsets[len(ranges)] = len(text)
	return offsets
}

func displayTextRuns(text string, ranges []figcodec.TextStyleRange, styles map[uint32]figcodec.TextRunStyle, offsets []int) []string {
	parts := make([]string, len(ranges))
	for start := 0; start < len(ranges); {
		mode := styles[ranges[start].StyleID].Node.TextFormat.Case
		end := start + 1
		for end < len(ranges) && styles[ranges[end].StyleID].Node.TextFormat.Case == mode {
			end++
		}
		shown := figcodec.DisplayTextCase(text[offsets[start]:offsets[end]], mode, figcodec.TextContinuesWord(text, offsets[start]))
		if end == start+1 {
			parts[start] = shown
			start = end
			continue
		}
		if mode == "" || mode == "ORIGINAL" {
			for i := start; i < end; i++ {
				parts[i] = text[offsets[i]:offsets[i+1]]
			}
			start = end
			continue
		}
		counts := make([]int, end-start)
		var count int
		for i := start; i < end; i++ {
			parts[i] = figcodec.DisplayTextCase(text[offsets[i]:offsets[i+1]], mode, figcodec.TextContinuesWord(text, offsets[i]))
			counts[i-start] = utf8.RuneCountInString(parts[i])
			count += counts[i-start]
		}
		// 同一大小写片段整体转换以保留词尾形态（如希腊 sigma）。
		if count == utf8.RuneCountInString(shown) {
			for i, size := range counts {
				var offset int
				for range size {
					_, n := utf8.DecodeRuneInString(shown[offset:])
					offset += n
				}
				parts[i+start], shown = shown[:offset], shown[offset:]
			}
		}
		start = end
	}
	return parts
}

func defaultTextFills(paints []figcodec.Paint) []figcodec.Paint {
	if len(paints) == 0 {
		return []figcodec.Paint{{Kind: "SOLID", Color: figcodec.Color{A: 1}, Visible: true, Opacity: 1}}
	}
	return paints
}
