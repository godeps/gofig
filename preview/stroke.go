package preview

import (
	"context"
	"slices"

	figcodec "github.com/godeps/gofig/codec"
	figrender "github.com/godeps/gofig/render"
)

func visiblePaint(paint figcodec.Paint) bool {
	return paint.Visible && paint.Opacity > 0
}

func (b *frameBuilder) drawStrokes(ctx context.Context, node figcodec.Node, base figrender.Draw, paints []figcodec.Paint,
	occurrence *figcodec.InstanceOccurrence) error {
	if len(b.patternStack) != 0 || !node.HasStrokeWidth() || !slices.ContainsFunc(paints, visiblePaint) {
		return nil
	}
	var shape figcodec.StrokeShape
	var err error
	if occurrence == nil {
		shape, err = b.doc.StrokeShape(ctx, node)
	} else {
		shape, err = b.doc.OccurrenceStrokeShape(ctx, *occurrence)
	}
	if err != nil {
		return err
	}
	if shape.Sides != nil && *shape.Sides == ([4]float32{}) {
		return nil
	}
	if shape.UniformCorners {
		base.IndependentCorners, base.CornerSmoothing, base.CornerRadii = false, 0, [4]float32{}
	}
	base.ShadowStroke, base.StrokeAlign = true, node.StrokeAlign
	// 编辑器对未附原始描边轮廓的普通文字按文本框边缘着色。
	if node.Kind == "TEXT" && len(shape.Outlines) == 0 && len(shape.Centerline) == 0 {
		base.Op = figrender.Rectangle
	}
	if len(shape.Outlines) != 0 || len(shape.Centerline) != 0 {
		if len(shape.Outlines) != 0 && base.Op != figrender.Path && (occurrence == nil || occurrence.StrokeOutline.Paths == nil) {
			for _, paint := range paints {
				if visiblePaint(paint) {
					if err := figcodec.CheckStrokePaint(paint); err != nil {
						return err
					}
				}
			}
		}
		// 路径自身描述轮廓，矩形圆角参数仅用于绘制解析形状。
		base.Op, base.Arc = figrender.Path, nil
		base.IndependentCorners, base.CornerSmoothing, base.CornerRadii = false, 0, [4]float32{}
	}
	if shape.Clip != nil {
		b.frame.Draws = append(b.frame.Draws, figrender.Draw{
			Op: figrender.BeginClip, Transform: base.Transform, EvenOdd: shape.Clip.WindingRule == "EVENODD",
			Encoded: shape.Clip.Commands, ClipOutside: node.StrokeAlign == "OUTSIDE", ShadowStroke: true,
		})
	}
	if len(shape.Outlines) != 0 {
		if err := b.drawVectorPaints(ctx, node.ID, base, paints, shape.Outlines, [2]float64{1, 1}); err != nil {
			return err
		}
	} else if err := b.drawStrokeCenterline(node, base, paints, shape); err != nil {
		return err
	}
	if shape.Clip != nil {
		b.frame.Draws = append(b.frame.Draws, figrender.Draw{Op: figrender.EndGroup, ShadowStroke: true})
	}
	return b.checkDrawLimit(0)
}

func (b *frameBuilder) drawStrokeCenterline(node figcodec.Node, base figrender.Draw, paints []figcodec.Paint, shape figcodec.StrokeShape) error {
	base.StrokeWidth, base.StrokeAlign, base.StrokeJoin = node.StrokeWeight, node.StrokeAlign, node.StrokeJoin
	base.StrokeCap, base.StrokeMiterLimit = shape.Cap, shape.MiterLimit
	base.StrokeDashes, base.StrokeSides, base.StrokeRadii = shape.Dashes, shape.Sides, shape.Radii
	base.FittedLine = shape.FittedLine
	if len(shape.Centerline) != 0 {
		base.StrokeAlign, base.Encoded = "CENTER", shape.Centerline
		if shape.Clip != nil {
			base.StrokeWidth *= 2
		}
	}
	for _, paint := range paints {
		if !visiblePaint(paint) {
			continue
		}
		if err := figcodec.CheckStrokePaint(paint); err != nil {
			return err
		}
		base.ARGB = argb(paint.Color, paint.Opacity)
		setShadowPaint(&base, paint)
		b.frame.Draws = append(b.frame.Draws, base)
	}
	return nil
}
