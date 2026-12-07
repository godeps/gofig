package preview

import (
	"context"
	"fmt"
	"slices"

	figcodec "github.com/godeps/gofig/codec"
	figrender "github.com/godeps/gofig/render"
)

func (b *frameBuilder) drawBoolean(ctx context.Context, node figcodec.Node, transform [6]float32,
	occurrence *figcodec.InstanceOccurrence, scope *figcodec.VariableScope, includeStrokes bool) error {
	source, _ := b.doc.Node(node.ID)
	sourceScale := float32(1)
	if occurrence != nil {
		sourceScale = occurrence.Scale
	}
	if node.Radius != source.Radius*sourceScale ||
		occurrence == nil && (node.Width != source.Width || node.Height != source.Height) {
		return fmt.Errorf("布尔图层 %s 的有效属性需要重算结果轮廓", node.ID)
	}
	if err := b.checkBooleanVariableOperands(ctx, source, scope); err != nil {
		return err
	}
	paths, err := b.doc.BooleanPaintGeometry(ctx, node.ID)
	if err != nil {
		return err
	}
	scale := [2]float64{1, 1}
	if occurrence != nil {
		outline := occurrence.FillOutline
		scale = outline.Scale
		if outline.Paths != nil {
			paths = outline.Paths
		} else if node.Width != source.Width*occurrence.Scale || node.Height != source.Height*occurrence.Scale {
			return fmt.Errorf("实例 %s 的尺寸覆盖缺少重算后的布尔轮廓", occurrence.Path)
		}
	}
	fills, err := b.resolvedLayerPaints(ctx, node, occurrence, scope, false)
	if err != nil {
		return err
	}
	for i := range fills {
		if fills[i].Kind == "SOLID" {
			fills[i].Color.A = 1
		}
	}
	if err := checkBooleanPaints(fills); err != nil {
		return err
	}
	var strokes []figcodec.Paint
	if includeStrokes {
		strokes, err = b.resolvedLayerPaints(ctx, node, occurrence, scope, true)
		if err != nil {
			return err
		}
		if err := checkBooleanPaints(strokes); err != nil {
			return err
		}
	}
	if len(paths) == 0 || !slices.ContainsFunc(fills, visiblePaint) &&
		(node.StrokeWeight <= 0 || !slices.ContainsFunc(strokes, visiblePaint)) {
		return nil
	}
	result, err := booleanResultPath(ctx, paths, scale)
	if err != nil {
		return err
	}
	if len(result.Commands) == 0 {
		return nil
	}
	shape := figrender.Draw{Op: figrender.Path, Width: node.Width, Height: node.Height, Transform: transform}
	if err := b.drawVectorPaints(ctx, node.ID, shape, fills, []figcodec.GeometryPath{result}, [2]float64{1, 1}); err != nil {
		return err
	}
	if node.StrokeWeight > 0 && slices.ContainsFunc(strokes, visiblePaint) {
		var stroke figcodec.StrokeShape
		if occurrence == nil {
			stroke, err = b.doc.StrokeShape(ctx, node)
		} else {
			stroke, err = b.doc.OccurrenceStrokeShape(ctx, *occurrence)
		}
		if err != nil {
			return err
		}
		if err := b.drawBooleanStrokes(ctx, node, shape, strokes, result, stroke); err != nil {
			return err
		}
	}
	return b.checkDrawLimit(0)
}

// booleanResultPath 把存档中的多个结果区域合成一次绘制的路径。每个区域保留
// 自己的绕组规则参与并集，避免逐区域着色令半透明画笔在交叠处重复合成。
func booleanResultPath(ctx context.Context, paths []figcodec.GeometryPath, scale [2]float64) (figcodec.GeometryPath, error) {
	if len(paths) == 1 {
		path := paths[0]
		// Boolean results take the owner's paints. Region style IDs only select paints on vectors.
		path.Style = 0

		if scale != ([2]float64{1, 1}) {
			var err error
			path.Commands, err = figcodec.ScalePath(ctx, path.Commands, scale[0], scale[1])
			if err != nil {
				return figcodec.GeometryPath{}, err
			}
		}
		return path, nil
	}
	operands := make([]figrender.PathOperand, len(paths))
	for i, path := range paths {

		operands[i] = figrender.PathOperand{
			Shape: figrender.Path, Matrix: [6]float32{float32(scale[0]), 0, 0, 0, float32(scale[1]), 0},
			Data: path.Commands, EvenOdd: path.WindingRule == "EVENODD",
		}
	}
	combined, err := figrender.CombinePaths(ctx, figrender.PathUnion, operands)
	if err != nil {
		return figcodec.GeometryPath{}, fmt.Errorf("合并布尔结果轮廓: %w", err)
	}
	winding := "NONZERO"
	if combined.EvenOdd {
		winding = "EVENODD"
	}
	return figcodec.GeometryPath{Commands: combined.Data, WindingRule: winding}, nil
}

func (b *frameBuilder) drawBooleanStrokes(ctx context.Context, node figcodec.Node, shape figrender.Draw,
	paints []figcodec.Paint, path figcodec.GeometryPath, style figcodec.StrokeShape) error {
	shape.ShadowStroke = true
	shape.StrokeWidth, shape.StrokeAlign, shape.StrokeJoin = node.StrokeWeight, "CENTER", node.StrokeJoin
	shape.StrokeCap, shape.StrokeMiterLimit = style.Cap, style.MiterLimit
	shape.StrokeDashes = style.Dashes
	if node.StrokeAlign != "CENTER" {
		b.frame.Draws = append(b.frame.Draws, figrender.Draw{
			Op: figrender.BeginClip, Transform: shape.Transform, Encoded: path.Commands,
			EvenOdd: path.WindingRule == "EVENODD", ClipOutside: node.StrokeAlign == "OUTSIDE", ShadowStroke: true,
		})
		shape.StrokeWidth *= 2
	}
	paints = slices.Clone(paints)
	for i := range paints {
		switch paints[i].Kind {
		case "SOLID", "PATTERN", "NOISE", "CUSTOM":
			paints[i].Kind = "SOLID"
			paints[i].Color.A = 1
		}
	}
	if err := b.drawVectorPaints(ctx, node.ID, shape, paints, []figcodec.GeometryPath{path}, [2]float64{1, 1}); err != nil {
		return err
	}
	if node.StrokeAlign != "CENTER" {
		b.frame.Draws = append(b.frame.Draws, figrender.Draw{Op: figrender.EndGroup, ShadowStroke: true})
	}
	return nil
}

func coveredBooleanOperand(edits []figcodec.InstanceEdit, result *figcodec.OccurrenceOutline) bool {
	if len(edits) == 0 {
		return true
	}
	for _, edit := range edits {
		if !edit.IsDerivedRecord() {
			return false
		}
	}
	last := edits[len(edits)-1]
	return result != nil && result.MatchesPlacement(last)
}

func (b *frameBuilder) checkBooleanVariableOperands(ctx context.Context, parent figcodec.Node, scope *figcodec.VariableScope) error {
	for _, id := range parent.Children {
		if err := ctx.Err(); err != nil {
			return err
		}
		source, _ := b.doc.Node(id)
		childScope := scope
		var node figcodec.Node
		var err error
		if scope == nil {
			node, err = b.layout.measure(ctx, source)
		} else {
			var variables *figcodec.VariableResolver
			variables, err = b.styles.Variables(ctx, nil)
			if err == nil {
				childScope, err = variables.LocalScope(ctx, scope, id)
			}
			if err == nil {
				var entry resolvedNode
				entry, err = b.layout.resolve(ctx, source, source, childScope, nil, 1)
				node = entry.node
			}
		}
		if err != nil {
			return err
		}
		if node.Visible != source.Visible || node.Visible &&
			(node.Transform != source.Transform || node.Width != source.Width || node.Height != source.Height ||
				node.ResolvedCornerRadii() != source.ResolvedCornerRadii() || node.StrokeWeight != source.StrokeWeight) {
			return fmt.Errorf("布尔操作数 %s 的变量需要重算结果轮廓", id)
		}
		if !node.Visible {
			continue
		}
		if err := b.layout.checkRenderBindings(ctx, source, childScope); err != nil {
			return err
		}
		if err := b.checkBooleanVariableOperands(ctx, source, childScope); err != nil {
			return err
		}
	}
	return nil
}

func checkBooleanPaints(paints []figcodec.Paint) error {
	for _, paint := range paints {
		if !paint.Visible || paint.Opacity <= 0 {
			continue
		}
		if err := figcodec.CheckBooleanPaint(paint); err != nil {
			return fmt.Errorf("布尔图层使用了未支持的填充或描边 %s: %w", paint.Kind, err)
		}
	}
	return nil
}
