package preview

import (
	"context"
	"fmt"
	"slices"

	"github.com/godeps/gofig/codec"
)

// A placed binding can override a literal after its archived character and glyph
// caches were written. Shape the effective characters and metrics without changing
// the source text, variable declarations or instance overrides in the output FIG.
func (b *frameBuilder) drawResolvedText(ctx context.Context, node codec.Node, transform [6]float32,
	source map[string]any, paints []codec.Paint, occurrence codec.InstanceOccurrence, scope *codec.VariableScope) error {
	if err := codec.CheckComponentTextData(source); err != nil {
		return err
	}
	if len(occurrence.StrokeOutline.Paths) != 0 {
		return fmt.Errorf("重新排版的实例文字需要重建描边轮廓")
	}
	strokes, err := b.layerPaints(ctx, node.ID, &occurrence, true)
	if err != nil {
		return err
	}
	if err := b.resolvePaintVariables(ctx, node.ID, strokes, scope); err != nil {
		return err
	}
	paints = slices.Clone(paints)
	if err := b.resolvePaintVariables(ctx, node.ID, paints, scope); err != nil {
		return err
	}
	if node.HasStrokeWidth() && slices.ContainsFunc(strokes, visiblePaint) {
		return fmt.Errorf("重新排版的实例文字需要重建描边轮廓")
	}
	if node.Text == "" {
		return nil
	}
	if len(node.FontAxes) == 0 && (node.HasFontAxes || node.DetachedOpticalSize && node.NamedOpticalFace() == "") {
		return node.ArchivedFontLayoutError()
	}
	if b.layout == nil || b.layout.renderer == nil {
		return fmt.Errorf("实例文字图层 %s 需要 Skia 重算排版", node.ID)
	}
	node, err = MeasureTextSize(ctx, b.layout.renderer, node)
	if err != nil {
		return err
	}
	draw := TextDraw(node)
	draw.Transform = transform
	if _, _, ok := b.layout.renderer.MeasureTextBox(ctx, draw, max(node.Width, 1)); !ok {
		return fmt.Errorf("无法排版实例文字图层 %s", node.ID)
	}
	for _, paint := range paints {
		if !visiblePaint(paint) {
			continue
		}
		if err := b.setTextPaint(ctx, node.ID, &draw, paint); err != nil {
			return err
		}
		b.frame.Draws = append(b.frame.Draws, draw)
	}
	return b.checkDrawLimit(0)
}
