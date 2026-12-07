package preview

import (
	"context"
	"fmt"
	"math"
	"slices"

	figcodec "github.com/godeps/gofig/codec"
	figrender "github.com/godeps/gofig/render"
)

// 实例的新排版只使用当前覆盖的字面量和继承样式，不借用主图层的字形。
func (b *frameBuilder) drawLiveOccurrenceInlineText(ctx context.Context, node figcodec.Node, transform [6]float32,
	source map[string]any, paints []figcodec.Paint, occurrence figcodec.InstanceOccurrence, scope *figcodec.VariableScope,
) (bool, error) {
	if node.Text != "" && source["lines"] == nil && !figcodec.HasTextRuns(source) {
		return false, nil
	}
	for _, edit := range slices.Backward(occurrence.Edits) {
		if edit.TextData != nil && !edit.IsDerivedRecord() {
			if edit.PlacementUnits() != 1 {
				return false, nil
			}
			break
		}
	}
	for key := range source {
		switch key {
		case "characters", "lines", "characterStyleIDs", "styleOverrideTable":
		default:
			return false, nil
		}
	}
	if err := b.doc.CheckOccurrenceInlineTextBase(ctx, occurrence); err != nil {
		return false, nil
	}
	liveList := figcodec.LiveList(source, nil)
	if node.TextFormat.Truncate && !liveList {
		return false, nil
	}
	if err := b.doc.CheckNativeTextRuns(ctx, node, source, nil); err != nil {
		return true, err
	}
	strokes, err := b.layerPaints(ctx, node.ID, &occurrence, true)
	if err != nil {
		return true, err
	}
	if err := b.resolvePaintVariables(ctx, node.ID, strokes, scope); err != nil {
		return true, err
	}
	paints = slices.Clone(paints)
	if err := b.resolvePaintVariables(ctx, node.ID, paints, scope); err != nil {
		return true, err
	}
	if node.Text == "" && !liveList {
		return true, nil
	}
	if b.layout == nil || b.layout.renderer == nil {
		return true, fmt.Errorf("实例文字图层 %s 需要 Skia 重算排版", node.ID)
	}
	if liveList {
		return true, b.drawLiveList(ctx, node, transform, source, nil, paints, strokes, scope)
	}
	ranges, styles, err := b.styles.NativeTextRuns(ctx, node, source, nil, scope)
	if err != nil {
		return true, err
	}
	if err := validateLiveTextRuns(node.ID, ranges, styles); err != nil {
		return true, err
	}
	if _, err := b.styles.TextRunPaints(ctx, node.ID, styles, paints, strokes, scope); err != nil {
		return true, err
	}
	for _, paint := range paints {
		if !visiblePaint(paint) {
			continue
		}
		colors, err := b.styles.TextRunPaints(ctx, node.ID, styles, []figcodec.Paint{paint}, strokes, scope)
		if err != nil {
			return true, err
		}
		draw := styledTextDraw(node, ranges, styles, colors, 1)
		if _, _, ok := b.layout.renderer.MeasureTextBox(ctx, draw, node.Width); !ok {
			return true, fmt.Errorf("无法排版实例文字图层 %s", node.ID)
		}
		draw.Transform = transform
		if err := b.setTextPaint(ctx, node.ID, &draw, paint); err != nil {
			return true, err
		}
		if paint.Kind == "SOLID" {
			for _, run := range draw.TextRuns {
				draw.CastsShadow = draw.CastsShadow || run.ARGB>>24 > 0
				draw.OpaquePaint = draw.OpaquePaint || run.ARGB>>24 == 255
			}
		}
		b.frame.Draws = append(b.frame.Draws, draw)
		if err := b.checkDrawLimit(0); err != nil {
			return true, err
		}
	}
	return true, b.drawStrokes(ctx, node, shapeDraw(node, transform, figrender.Text, nil), strokes, &occurrence)
}

// OccurrenceInlineTextExportHeight 使用与绘制相同的行预算计算实例文字的导出高度。
func (v *LayoutView) OccurrenceInlineTextExportHeight(ctx context.Context, layer VisibleGeometry) (float32, error) {
	occurrence := layer.Occurrence
	if occurrence == nil || !occurrence.HasInheritedSingleLineTruncation() || v.renderer == nil {
		return 0, nil
	}
	for _, edit := range slices.Backward(occurrence.Edits) {
		if edit.TextMetrics != nil {
			return 0, nil
		}
		if edit.TextData == nil {
			continue
		}
		source := figcodec.PlacedTextParagraphs(edit.TextData)
		text, literal := source["characters"].(string)
		if !literal || edit.IsDerivedRecord() || edit.PlacementUnits() != 1 || !figcodec.LiveList(source, nil) {
			return 0, nil
		}
		if err := v.document.CheckOccurrenceInlineTextBase(ctx, *occurrence); err != nil {
			return 0, nil
		}
		node := layer.Node
		node.Text = text
		// 字符样式长度和段落使用放置的变量作用域，画笔不改变行框。
		_, _, height, err := v.liveList(ctx, node, source, nil, nil, nil, layer.scope)
		return float32(math.Ceil(float64(height))), err
	}
	return 0, nil
}
