package preview

import (
	"context"
	"fmt"
	"slices"

	figcodec "github.com/godeps/gofig/codec"
	figrender "github.com/godeps/gofig/render"
)

func (b *frameBuilder) drawVector(ctx context.Context, node figcodec.Node, transform [6]float32,
	occurrence *figcodec.InstanceOccurrence, scope *figcodec.VariableScope, includeStrokes bool) error {
	fills, err := b.resolvedLayerPaints(ctx, node, occurrence, scope, false)
	if err != nil {
		return err
	}
	strokes, err := b.resolvedLayerPaints(ctx, node, occurrence, scope, true)
	if err != nil {
		return err
	}
	shape := figrender.Draw{Op: figrender.Path, Transform: transform, Width: node.Width, Height: node.Height}
	fill := figcodec.OccurrenceOutline{Source: node.ID, Scale: [2]float64{1, 1}}
	if occurrence != nil {
		fill = occurrence.FillOutline
	} else {
		source, _ := b.doc.Node(node.ID)
		fill.Scale = figcodec.GeometryScale([2]float32{source.Width, source.Height}, [2]float32{node.Width, node.Height})
	}
	saved := fill.Paths != nil
	if fill.Paths == nil {
		fill.Paths, err = b.doc.Geometry(ctx, fill.Source, false)
		if err != nil {
			return err
		}
	}
	var network *figcodec.VectorNetwork
	if occurrence != nil {
		network, err = occurrence.SavedVectorRegions()
		if err != nil {
			return err
		}
		if network != nil && (!saved || node.HasStrokeWidth() && slices.ContainsFunc(strokes, visiblePaint)) {
			return fmt.Errorf("派生矢量网络需要原始区域填充轮廓和可确认的描边")
		}
	}
	if network == nil {
		network, err = b.doc.VectorNetwork(ctx, fill.Source)
		if err != nil {
			return err
		}
	}
	if err := b.drawVectorFills(ctx, node.ID, fill.Source, shape, fills, fill.Paths, fill.Scale, saved, scope, network); err != nil {
		return err
	}
	if !includeStrokes {
		return nil
	}
	return b.drawStrokes(ctx, node, shape, strokes, occurrence)
}

func (b *frameBuilder) drawVectorFills(ctx context.Context, owner, id figcodec.ID, shape figrender.Draw,
	fills []figcodec.Paint, paths []figcodec.GeometryPath, scale [2]float64, saved bool, scope *figcodec.VariableScope, network *figcodec.VectorNetwork) error {
	var err error
	if network != nil && network.HasActiveStrokeStyles() {
		return fmt.Errorf("矢量网络需要渲染独立共享描边样式")
	}
	source, _ := b.doc.Node(id)
	sourceKind := source.SceneKind()
	if len(paths) == 0 && (sourceKind == "LINE" && network == nil || sourceKind == "VECTOR" && network.IsStraightSegment()) {
		// 开放直线没有可填充的区域；描边仍按保存的轮廓或中心线绘制。
		return nil
	}
	if sourceKind == "VECTOR" {
		if saved {
			paths = slices.Clone(paths)
		}
		if err := network.ResolveFillPathStyles(paths); err != nil {
			return err
		}
	} else if network != nil && slices.ContainsFunc(network.Regions, func(region figcodec.VectorRegion) bool { return region.FillStyle != nil }) ||
		slices.ContainsFunc(paths, func(path figcodec.GeometryPath) bool { return path.Style != 0 }) {
		return fmt.Errorf("矢量轮廓使用了独立的区域样式")
	}
	if network == nil || len(network.Regions) == 0 {
		return b.drawVectorPaints(ctx, owner, shape, fills, paths, scale)
	}
	hasOverrides := slices.ContainsFunc(network.Regions, figcodec.VectorRegion.HasFillOverride)
	switch {
	case saved && !hasOverrides:
		return b.drawVectorPaints(ctx, owner, shape, fills, paths, scale)
	case saved && len(paths) != len(network.Regions):
		return fmt.Errorf("保存的实例轮廓无法对应矢量区域的独立填充")
	case !hasOverrides && !slices.ContainsFunc(fills, visiblePaint):
		return nil
	case !hasOverrides && len(paths) > 0 && len(paths) != len(network.Regions):
		if len(paths) == 1 {
			rule := network.Regions[0].WindingRule
			if !slices.ContainsFunc(network.Regions, func(region figcodec.VectorRegion) bool { return region.WindingRule != rule }) {
				paths[0].WindingRule = rule
			}
		}
		return b.drawVectorPaints(ctx, owner, shape, fills, paths, scale)
	case len(paths) != len(network.Regions):
		paths, err = network.RegionPaths(ctx)
		if err != nil {
			return err
		}
	}
	for i, region := range network.Regions {
		paths[i].WindingRule = region.WindingRule
	}
	if !hasOverrides {
		paths = slices.DeleteFunc(paths, func(path figcodec.GeometryPath) bool { return len(path.Commands) == 0 })
		if len(paths) == 0 {
			return nil
		}
		return b.drawVectorPaints(ctx, owner, shape, fills, paths, scale)
	}
	// 独立填充按区域顺序叠放，每个区域内保留原始的颜料顺序。
	for i, region := range network.Regions {
		path := paths[i]
		if len(path.Commands) == 0 {
			continue
		}
		paints, err := b.styles.VectorRegionPaints(ctx, region)
		if err != nil {
			return fmt.Errorf("矢量区域 %d: %w", i, err)
		}
		if paints == nil {
			paints = fills
		} else if err := b.resolvePaintVariables(ctx, id, paints, scope); err != nil {
			return fmt.Errorf("矢量区域 %d: %w", i, err)
		}
		if err := b.drawVectorPaints(ctx, owner, shape, paints, []figcodec.GeometryPath{path}, scale); err != nil {
			return err
		}
	}
	return nil
}

func (b *frameBuilder) drawVectorPaints(ctx context.Context, owner figcodec.ID, shape figrender.Draw,
	paints []figcodec.Paint, paths []figcodec.GeometryPath, scale [2]float64) error {
	if len(paints) > 0 && scale != ([2]float64{1, 1}) {
		paths = slices.Clone(paths)
		for i, path := range paths {
			commands, err := figcodec.ScalePath(ctx, path.Commands, scale[0], scale[1])
			if err != nil {
				return err
			}
			paths[i].Commands = commands
		}
	}
	for _, paint := range paints {
		if !paint.Visible || paint.Opacity <= 0 {
			continue
		}
		blend, ok := figrender.ParseBlendMode(paint.BlendMode)
		if paint.Bound || !ok || len(paths) == 0 {
			return fmt.Errorf("矢量图层需要绑定颜色或额外的轮廓渲染")
		}
		draw := shape
		draw.Blend = blend
		if err := b.applyShapePaint(ctx, owner, paint, &draw); err != nil {
			return fmt.Errorf("矢量图层填充: %w", err)
		}
		setShadowPaint(&draw, paint)
		for _, path := range paths {
			if path.Style != 0 {
				return fmt.Errorf("矢量轮廓使用了独立的区域样式")
			}
			draw.EvenOdd, draw.Encoded = path.WindingRule == "EVENODD", path.Commands
			b.frame.Draws = append(b.frame.Draws, draw)
			if err := b.checkDrawLimit(0); err != nil {
				return err
			}
		}
	}
	return nil
}
