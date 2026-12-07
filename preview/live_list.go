package preview

import (
	"context"
	"fmt"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/godeps/gofig/codec"
	"github.com/godeps/gofig/render"
)

func (b *frameBuilder) drawLiveList(ctx context.Context, node codec.Node, transform [6]float32,
	source, derived map[string]any, fills, strokes []codec.Paint, scope *codec.VariableScope,
) error {
	var draws []render.Draw
	var height float32
	fills = slices.Clone(fills)
	if err := b.resolvePaintVariables(ctx, node.ID, fills, scope); err != nil {
		return err
	}
	for _, paint := range defaultTextFills(fills) {
		if !visiblePaint(paint) {
			continue
		}
		paintDraws, _, measured, err := b.layout.liveList(ctx, node, source, derived, []codec.Paint{paint}, strokes, scope)
		if err != nil {
			return err
		}
		height = measured
		for i := range paintDraws {
			if paint.Kind == "SOLID" {
				blend, ok := render.ParseBlendMode(paint.BlendMode)
				if paint.Bound || !ok {
					return fmt.Errorf("列表文字填充需要变量或混合模式渲染")
				}
				paintDraws[i].Blend = blend
			} else if err := b.setTextPaint(ctx, node.ID, &paintDraws[i], paint); err != nil {
				return err
			}
		}
		draws = append(draws, paintDraws...)
	}
	var offset float32
	gap := node.Height - height
	if node.HangingList {
		gap = max(0, gap)
	}
	switch node.TextFormat.Vertical {
	case "CENTER":
		offset = gap / 2
	case "BOTTOM":
		offset = gap
	}
	for _, draw := range draws {
		draw.Transform[5] += offset
		draw.Transform = multiply(transform, draw.Transform)
		b.frame.Draws = append(b.frame.Draws, draw)
	}
	if err := b.checkDrawLimit(0); err != nil {
		return err
	}
	return b.drawStrokes(ctx, node, shapeDraw(node, transform, render.Text, nil), strokes, nil)
}

func (v *LayoutView) measureLiveList(ctx context.Context, node codec.Node, source, derived map[string]any) (float32, float32, error) {
	fills, err := v.styles.Paints(ctx, node.ID, false)
	if err != nil {
		return 0, 0, err
	}
	strokes, err := v.styles.Paints(ctx, node.ID, true)
	if err != nil {
		return 0, 0, err
	}
	_, width, height, err := v.liveList(ctx, node, source, derived, fills, strokes, nil)
	return width, height, err
}

// HangingListExportHeight 返回固定文字框在栅格导出中的高度，包含越过下边缘的行。
// 左右边缘使用文字框的名义宽度，悬挂标记不扩大导出范围。
func (v *LayoutView) HangingListExportHeight(ctx context.Context, node codec.Node) (float32, error) {
	if node.TextFormat.AutoResize == "HEIGHT" || node.TextFormat.AutoResize == "WIDTH_AND_HEIGHT" {
		return node.Height, nil
	}
	source, derived, err := v.document.TextData(ctx, node.ID)
	if err != nil {
		return 0, err
	}
	if codec.LiveList(source, derived) || node.TextFormat.Truncate && v.shapesList(node, source, derived) {
		_, height, err := v.measureLiveList(ctx, node, source, derived)
		return max(node.Height, float32(math.Ceil(float64(height)))), err
	}
	return codec.ArchivedListExportHeight(node, source, derived)
}

func (v *LayoutView) shapesList(node codec.Node, source, derived map[string]any) bool {
	return codec.LiveList(source, derived) || node.HasHangingList(source) &&
		v.renderer != nil && (node.TextFormat.Truncate || v.renderer.HasFontFamily(node.FontFamily))
}

func (v *LayoutView) liveList(ctx context.Context, n codec.Node, source, derived map[string]any, fills, strokes []codec.Paint, scope *codec.VariableScope) ([]render.Draw, float32, float32, error) {
	if v.renderer == nil {
		return nil, 0, 0, fmt.Errorf("live list %s requires a text renderer", n.ID)
	}
	archived := !codec.LiveList(source, derived)
	if archived {
		// 已发布 worker 在字体就绪时绘制实时段落。先核对存档，再以现有字体重排。
		source, derived = codec.NativeTextIndexes(n.Text, source, derived)
	}
	if err := v.document.CheckNativeTextRuns(ctx, n, source, derived); err != nil {
		return nil, 0, 0, err
	}
	ps, err := codec.LiveParagraphs(n, source)
	if err != nil {
		return nil, 0, 0, err
	}
	ranges, styles, err := v.styles.NativeTextRuns(ctx, n, source, derived, scope)
	if err != nil {
		return nil, 0, 0, err
	}
	if err = validateLiveTextRuns(n.ID, ranges, styles); err != nil {
		return nil, 0, 0, err
	}
	paints, err := v.styles.TextRunPaints(ctx, n.ID, styles, fills, strokes, scope)
	if err != nil {
		return nil, 0, 0, err
	}
	// Imported paragraphs with a saved outline retain their exact recorded face. For a live
	// paragraph the editor falls through to its registered Inter face when the requested
	// family is unavailable. Keep the editable typeface in the document unchanged.
	if archived {
		for _, span := range ranges {
			family := styles[span.StyleID].Node.FontFamily
			if !v.renderer.HasFontFamily(family) {
				return nil, 0, 0, fmt.Errorf("归档悬挂列表 %s 缺少分段字体 %q", n.ID, family)
			}
		}
	} else if v.renderer.HasFontFamily("Inter") {
		for id, style := range styles {
			if style.Node.NamedOpticalFace() == "" && !v.renderer.HasFontFamily(style.Node.FontFamily) {
				style.Node.FontFamily = "Inter"
				styles[id] = style
			}
		}
	}
	whole := styledTextDraw(n, ranges, styles, paints, 1)
	texts := strings.Split(whole.Characters, "\n")
	if len(texts) != len(ps) {
		return nil, 0, 0, fmt.Errorf("list text no longer matches its paragraphs")
	}
	options := listLayoutOptions{width: max(1, n.Width), hanging: n.HangingList}
	if n.TextFormat.Truncate {
		options.lineLimit = int(n.TextFormat.MaxLines)
		if options.lineLimit == 0 && n.TextFormat.AutoResize != "HEIGHT" && n.TextFormat.AutoResize != "WIDTH_AND_HEIGHT" {
			options.maxHeight = n.Height
		}
	}
	if n.TextFormat.AutoResize == "WIDTH_AND_HEIGHT" {
		options.width = 1e6
		_, w, _, err := layoutList(ctx, v.renderer, whole, ps, texts, options)
		if err != nil {
			return nil, 0, 0, err
		}
		options.width = max(1, float32(math.Ceil(float64(w))))
	}
	return layoutList(ctx, v.renderer, whole, ps, texts, options)
}

func paragraphRunAt(runs []render.TextRun, pos int) int {
	return sort.Search(len(runs), func(i int) bool { return runs[i].End > pos })
}

func listBlock(whole render.Draw, start int, text string) render.Draw {
	d := whole
	d.TextRuns = nil
	d.ParagraphSpacing, d.ParagraphIndent = 0, 0
	d.Truncate, d.MaxLines = false, 0
	d.TextValign = "TOP"
	d.Characters = text
	i := paragraphRunAt(whole.TextRuns, start)
	if text == "" {
		d.Characters = " "
		i = min(i, len(whole.TextRuns)-1)
		if i >= 0 {
			r := whole.TextRuns[i]
			r.End = 1
			d.TextRuns = []render.TextRun{r}
		}
		return d
	}
	end := start + len(text)
	for ; i < len(whole.TextRuns); i++ {
		r := whole.TextRuns[i]
		r.End = min(end, r.End) - start
		if r.End > 0 {
			d.TextRuns = append(d.TextRuns, r)
		}
		if whole.TextRuns[i].End >= end {
			break
		}
	}
	return d
}

func markerDraw(whole render.Draw, run render.TextRun, p codec.ListParagraph) render.Draw {
	d := whole
	d.TextRuns = nil
	d.Characters = p.Marker
	d.FontFamily, d.NamedPostScript, d.FontSize = run.FontFamily, run.NamedPostScript, run.FontSize
	d.FontWeight, d.FontItalic = run.FontWeight, run.FontItalic
	d.LineHeight, d.LetterSpacing, d.ARGB = run.LineHeight, run.LetterSpacing, run.ARGB
	d.FontFeatures = run.FontFeatures
	d.Decoration = "NONE"
	if p.Ordered {
		d.FontFeatures = slices.DeleteFunc(slices.Clone(d.FontFeatures), func(f render.FontFeature) bool { return strings.EqualFold(f.Tag, "tnum") })
		d.FontFeatures = append(d.FontFeatures, render.FontFeature{Tag: "TNUM", Enabled: true})
	}
	d.TextRTL = false
	d.TextAlign, d.TextValign = "LEFT", "TOP"
	d.ParagraphIndent, d.ParagraphSpacing = 0, 0
	d.Truncate, d.MaxLines = false, 0
	return d
}

type listLayoutOptions struct {
	width, maxHeight float32
	lineLimit        int
	hanging          bool
}

type listBlockLayout struct {
	body, marker render.Draw
	metrics      render.ParagraphMetrics
	space        float32
	offsets      []float32
}

func layoutList(ctx context.Context, r *render.Renderer, whole render.Draw, ps []codec.ListParagraph, texts []string, options listLayoutOptions) ([]render.Draw, float32, float32, error) {
	blocks, longest, err := measureListBlocks(ctx, r, whole, ps, texts, options)
	if err != nil {
		return nil, 0, 0, err
	}
	height, placed := placeListBlocks(blocks)
	if options.maxHeight > 0 {
		if lines := listLinesWithinHeight(blocks, options.maxHeight, placed); lines > 0 {
			options.lineLimit, options.maxHeight = lines, 0
			return layoutList(ctx, r, whole, ps, texts, options)
		}
	}
	var draws []render.Draw
	for _, block := range blocks {
		if len(block.offsets) == 0 {
			draws = append(draws, block.body)
		} else {
			pieces, err := splitListBlock(ctx, r, block)
			if err != nil {
				return nil, 0, 0, err
			}
			draws = append(draws, pieces...)
		}
		if block.marker.Characters != "" {
			draws = append(draws, block.marker)
		}
	}
	return draws, longest, height, nil
}

func measureListBlocks(ctx context.Context, r *render.Renderer, whole render.Draw, ps []codec.ListParagraph, texts []string, options listLayoutOptions) ([]listBlockLayout, float32, error) {
	offsets := make([]int, len(texts))
	digits := 1
	for i, p := range ps {
		if i > 0 {
			offsets[i] = offsets[i-1] + len(texts[i-1]) + 1
		}
		if p.Ordered && p.Level == 1 {
			digits = max(digits, len(strconv.Itoa(p.Ordinal)))
		}
	}
	var longest float32
	blocks := make([]listBlockLayout, 0, len(ps))
	remaining := options.lineLimit
	for i, p := range ps {
		if options.lineLimit > 0 && remaining == 0 {
			break
		}
		if err := ctx.Err(); err != nil {
			return nil, 0, err
		}
		block := listBlock(whole, offsets[i], texts[i])
		if p.Direction != "" {
			block.TextRTL = p.Direction == "RTL"
		}
		var marker render.Draw
		var markerMetrics render.ParagraphMetrics
		var inset float32
		if p.Level == 0 {
			block.ParagraphIndent = p.Indent
		} else {
			ri := min(paragraphRunAt(whole.TextRuns, offsets[p.Group]), len(whole.TextRuns)-1)
			if ri < 0 {
				return nil, 0, fmt.Errorf("列表标记缺少字体")
			}
			marker = markerDraw(whole, whole.TextRuns[ri], p)
			var ok bool
			markerMetrics, ok = r.MeasureParagraph(ctx, marker, 1e6)
			if !ok {
				return nil, 0, fmt.Errorf("无法排版列表标记 %q", p.Marker)
			}
			unit := 1.5 * marker.FontSize
			inset = unit * float32(p.Level)
			if options.hanging {
				inset -= unit
			}
			if p.Ordered && digits > 1 {
				advance := markerMetrics.DigitAdvance
				if advance == 0 {
					advance = .6 * marker.FontSize
				}
				inset += float32(digits-1) * advance
			}
		}
		block.Width = max(1, options.width-inset)
		// 每段按剩余预算排版。恰好用尽预算时隐藏后续段落，当前段不加省略号。
		block.Truncate, block.MaxLines = remaining > 0, int32(remaining)
		m, ok := r.MeasureParagraph(ctx, block, block.Width)
		if !ok {
			return nil, 0, fmt.Errorf("无法排版列表第 %d 段", i+1)
		}
		if remaining > 0 {
			remaining -= len(m.Lines)
		}
		block.Height = m.Height
		x := inset
		if block.TextRTL {
			x = 0
		}
		block.Transform = [6]float32{1, 0, x, 0, 1, 0}
		for _, run := range block.TextRuns {
			block.CastsShadow = block.CastsShadow || run.ARGB>>24 > 0
			block.OpaquePaint = block.OpaquePaint || run.ARGB>>24 == 255
		}
		var space float32
		if i > 0 {
			space = ps[i-1].Spacing
			if p.Level > 0 && ps[i-1].Level > 0 {
				space = ps[i-1].ListSpacing
			}
		}
		if p.Level > 0 {
			placeListMarker(&marker, markerMetrics, block, m.Lines[0], p.Ordered)
		}
		blocks = append(blocks, listBlockLayout{body: block, marker: marker, metrics: m, space: space})
		if !options.hanging || texts[i] != "" {
			longest = max(longest, m.Width+inset)
		}
	}
	return blocks, longest, nil
}

func placeListMarker(marker *render.Draw, m render.ParagraphMetrics, block render.Draw, first render.ParagraphLine, ordered bool) {
	start := block.Transform[2] + first.Left
	x := start - marker.FontSize*.75 - m.Width/2
	if ordered {
		x = start - marker.FontSize/3 - m.Width
	}
	if block.TextRTL {
		start += first.Width
		x = start + marker.FontSize*.75 - m.Width/2
		if ordered {
			x = start + marker.FontSize/3
		}
	}
	marker.Width = float32(math.Ceil(float64(m.Width))) + 1
	marker.Height = m.Height
	marker.Transform = [6]float32{1, 0, x, 0, 1, first.Baseline - m.Lines[0].Baseline}
	marker.CastsShadow = marker.ARGB>>24 > 0
	marker.OpaquePaint = marker.ARGB>>24 == 255
}

func sameListMetric(a, b float32) bool {
	return math.Abs(float64(a-b)) < .01
}

// 行框不同时，每条基线按当前行高和段间距从上一条基线推进。
func placeListBlocks(blocks []listBlockLayout) (height float32, placed bool) {
	first := blocks[0].metrics.Lines[0]
	measurable, different := true, false
	for _, block := range blocks {
		for _, line := range block.metrics.Lines {
			measurable = measurable && line.BoxHeight > 0
			different = different || !sameListMetric(line.BoxHeight, first.BoxHeight) || !sameListMetric(line.BoxAscent, first.BoxAscent)
		}
	}
	placed = measurable && different
	baseline := first.BoxAscent
	for i := range blocks {
		block := &blocks[i]
		y := height + block.space
		if placed {
			lines := block.metrics.Lines
			if i > 0 {
				baseline += block.space + lines[0].BoxHeight
			}
			y = baseline - lines[0].Baseline
			var offsets []float32
			for j, line := range lines {
				if j > 0 {
					baseline += line.BoxHeight
				}
				offset := baseline - y - line.Baseline
				if offsets == nil && !sameListMetric(offset, 0) {
					offsets = make([]float32, len(lines))
				}
				if offsets != nil {
					offsets[j] = offset
				}
			}
			block.offsets = offsets
			last := lines[len(lines)-1]
			height = baseline + last.BoxHeight - last.BoxAscent
		} else {
			height = y + block.metrics.Height
		}
		block.body.Transform[5] = y
		block.marker.Transform[5] += y
	}
	return height, placed
}

// 返回首条越界行前的行数，至少保留首行。所有行均能放下时返回零。
func listLinesWithinHeight(blocks []listBlockLayout, height float32, placed bool) int {
	var count int
	for _, block := range blocks {
		for i, line := range block.metrics.Lines {
			bottom := block.body.Transform[5] + line.Baseline + line.Descent
			if placed {
				bottom = block.body.Transform[5] + line.Baseline + (line.BoxHeight - line.BoxAscent)
				if block.offsets != nil {
					bottom += block.offsets[i]
				}
			}
			if bottom > height {
				if len(blocks) == 1 && len(block.metrics.Lines) == 1 {
					return 0
				}
				return max(1, count)
			}
			count++
		}
	}
	return 0
}

func splitListBlock(ctx context.Context, r *render.Renderer, block listBlockLayout) ([]render.Draw, error) {
	if block.body.TextAlign == "JUSTIFIED" {
		// Rebuilding a soft-wrapped line separately would remove its justified word spacing.
		block.body.LineOffsets = block.offsets
		return []render.Draw{block.body}, nil
	}
	lines := block.metrics.Lines
	pieces := make([]render.Draw, 0, len(lines))
	for start := 0; start < len(lines); {
		end := start + 1
		for end < len(lines) && sameListMetric(block.offsets[start], block.offsets[end]) {
			end++
		}
		piece, ok := listLinePiece(ctx, r, block, start, end)
		if !ok && end > start+1 {
			end = start + 1
			piece, ok = listLinePiece(ctx, r, block, start, end)
		}
		if !ok {
			return nil, fmt.Errorf("无法重排列表段落的第 %d 行", start+1)
		}
		if piece.Characters != "" {
			pieces = append(pieces, piece)
		}
		start = end
	}
	return pieces, nil
}

func listLinePiece(ctx context.Context, r *render.Renderer, block listBlockLayout, from, to int) (render.Draw, bool) {
	lines := block.metrics.Lines
	start, end := lines[from].Start, lines[to-1].End
	if to == len(lines) {
		// 用最后一行之后的原文重建省略号，保留截断点的字样式。
		end = len(block.body.Characters)
	}
	if end <= start {
		return render.Draw{}, true
	}
	characters := block.body.Characters
	if end > len(characters) || !utf8.ValidString(characters[start:end]) {
		return render.Draw{}, false
	}
	piece := listBlock(block.body, start, characters[start:end])
	if from == 0 {
		piece.ParagraphIndent = block.body.ParagraphIndent
	}
	if to == len(lines) && block.metrics.Truncated {
		piece.Truncate, piece.MaxLines = true, int32(to-from)
	}
	m, ok := r.MeasureParagraph(ctx, piece, piece.Width)
	if !ok || len(m.Lines) != to-from || m.Truncated != piece.Truncate {
		return render.Draw{}, false
	}
	var dx, dy float32
	matched := false
	for i, own := range m.Lines {
		original := lines[from+i]
		if own.HasGlyph != original.HasGlyph {
			return render.Draw{}, false
		}
		if !own.HasGlyph {
			continue
		}
		x, y := original.GlyphX-own.GlyphX, original.GlyphY-own.GlyphY
		if matched && (!sameListMetric(dx, x) || !sameListMetric(dy, y)) {
			return render.Draw{}, false
		}
		dx, dy, matched = x, y, true
	}
	piece.Height = m.Height
	piece.Transform[2] += dx
	piece.Transform[5] += dy + block.offsets[from]
	return piece, true
}
