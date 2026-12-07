package preview

import (
	"context"
	"fmt"
	"slices"

	"github.com/godeps/gofig/codec"
	"github.com/godeps/gofig/codec/kiwi"
	"github.com/godeps/gofig/render"
)

// 没有显式轴时，脱离字号的光学尺寸来自作者保存的具名字体实例。
// 用新字符和该实例重新排版，旧字符的字形与行框不能参与绘制。
func (b *frameBuilder) drawReboundNamedText(ctx context.Context, node codec.Node, transform [6]float32,
	source map[string]any, paints []codec.Paint, occurrence codec.InstanceOccurrence, scope *codec.VariableScope, font map[string]any) error {
	if err := codec.CheckComponentTextData(source); err != nil {
		return err
	}
	if len(occurrence.FillOutline.Paths) != 0 || len(occurrence.StrokeOutline.Paths) != 0 {
		return fmt.Errorf("新字符不能使用原实例的矢量轮廓")
	}
	if font == nil {
		style, err := b.styles.TextStyle(ctx, node.ID)
		if err != nil {
			return err
		}
		font, _ = style.Fields["fontName"].(map[string]any)
	}
	if font == nil {
		err := b.doc.VisitFields(ctx, node.ID, func(f *kiwi.Field, raw []byte) error {
			if f.Name != "fontName" {
				return nil
			}
			value, err := f.DecodeValue(ctx, raw, 1024)
			font, _ = value.(map[string]any)
			return err
		})
		if err != nil {
			return err
		}
	}
	ps, _ := font["postscript"].(string)
	if ps == "" || font["family"] != node.FontFamily || font["style"] != node.FontStyle {
		return fmt.Errorf("换字图层 %s 缺少匹配的具名字体实例", node.ID)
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
		return fmt.Errorf("更换字符的具名字体需要重新计算描边轮廓")
	}
	draw := TextDraw(node)
	draw.Transform = transform
	draw.NamedPostScript = ps
	if draw.Characters == "" {
		return nil
	}
	if err := b.checkNamedTextLayout(ctx, node, draw); err != nil {
		return err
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

func (b *frameBuilder) checkNamedTextLayout(ctx context.Context, node codec.Node, draw render.Draw) error {
	if b.layout == nil || b.layout.renderer == nil {
		return fmt.Errorf("图层 %s 需要 Skia 验证具名字体", node.ID)
	}
	if _, _, ok := b.layout.renderer.MeasureTextBox(ctx, draw, max(node.Width, 1)); !ok {
		return fmt.Errorf("图层 %s 的具名字体无法排版当前字符", node.ID)
	}
	return nil
}
