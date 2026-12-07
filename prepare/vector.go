package prepare

import (
	"context"
	"fmt"
	"maps"
	"math"
	"slices"

	figcodec "github.com/godeps/gofig/codec"
)

func (p *sceneProjection) projectVector(ctx context.Context, id figcodec.ID, layer map[string]any) error {
	network, err := p.document.VectorNetwork(ctx, id)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrUnsupported, err)
	}
	fills, err := p.document.Geometry(ctx, id, false)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrUnsupported, err)
	}
	strokes, err := p.document.Geometry(ctx, id, true)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrUnsupported, err)
	}
	node, _ := p.document.Node(id)
	if node.SceneKind() == "VECTOR" {
		if err := network.ResolveFillPathStyles(fills); err != nil {
			return fmt.Errorf("%w: %w", ErrUnsupported, err)
		}
	}
	if network != nil {
		if p.vectorSources == nil {
			p.vectorSources = make(map[figcodec.ID]figcodec.VectorNetworkSource)
		}
		p.vectorSources[id] = network.CoordinateSource()
		if err := p.projectVectorNetwork(ctx, id, layer, network); err != nil {
			return err
		}
		switch {
		case len(fills) == len(network.Regions):
			for i := range fills {
				fills[i].WindingRule = network.Regions[i].WindingRule
			}
		case len(fills) == 1 && len(network.Regions) > 0:
			rule := network.Regions[0].WindingRule
			same := true
			for _, region := range network.Regions {
				same = same && region.WindingRule == rule
			}
			if same {
				fills[0].WindingRule = rule
			}
		}
	}
	layer["fillGeometry"], layer["strokeGeometry"] = projectGeometry(fills), projectGeometry(strokes)
	return nil
}

func (p *sceneProjection) projectVectorNetwork(ctx context.Context, id figcodec.ID, layer map[string]any, network *figcodec.VectorNetwork) error {
	if p.nativeBlock == "" && network.HasActiveStrokeStyles() {
		p.nativeBlock = "矢量网络的共享描边样式"
	}
	regions := make([]map[string]any, 0, len(network.Regions))
	for _, region := range network.Regions {
		data := map[string]any{"windingRule": region.WindingRule, "loops": region.Loops}
		paints := slices.Clone(region.Paints)
		var sharedFill figcodec.ID
		if region.FillStyle != nil || region.StrokeStyle != nil {
			node := figcodec.Node{ID: id}
			styles, sources, err := p.applyStyleReferences(ctx, &node, map[string]any{
				"styleIdForFill": maps.Clone(region.FillStyle), "styleIdForStrokeFill": maps.Clone(region.StrokeStyle),
			})
			if err != nil {
				return err
			}
			sharedFill = styles["fillStyleId"]
			if sources.fill != id {
				paints, err = p.document.Fills(ctx, sources.fill)
				if err != nil {
					return err
				}
			} else if len(region.FillStyle) != 0 && paints == nil && p.nativeBlock == "" {
				if _, err := p.styles.VectorRegionPaints(ctx, region); err != nil {
					p.nativeBlock = err.Error()
				}
			}
		}
		if paints != nil {
			p.recordPaintDependencies(id, paints)
			// The native renderer resolves these paints again in the actual occurrence's scope.
			if _, err := p.resolvePaints(ctx, id, paints, nil); err != nil {
				return err
			}
			if p.nativeBlock == "" && slices.ContainsFunc(paints, func(paint figcodec.Paint) bool {
				return requiresPaintBlend(paint) || paint.Visible && paint.Opacity > 0 && paint.Kind == "IMAGE"
			}) {
				p.nativeBlock = "矢量区域的图片填充或混合模式"
			}
			fills, err := p.projectPaints(paints)
			if err != nil {
				return err
			}
			data["fills"] = fills
			if sharedFill != (figcodec.ID{}) {
				data["fillStyleId"] = sharedFill.String()
			}
		}
		regions = append(regions, data)
	}
	layer["vectorNetwork"] = map[string]any{"vertices": network.Vertices, "segments": network.Segments, "regions": regions}
	return nil
}

// 路径样式取自原矢量网络；放置记录仅替换本次绘制的轮廓，不改变原组件。
func (p *sceneProjection) applyPlacedPathStyles(ctx context.Context, node figcodec.Node, layer map[string]any, saved figcodec.InstanceEdit) error {
	styled := func(path figcodec.GeometryPath) bool { return path.Style != 0 }
	if slices.ContainsFunc(saved.StrokeGeometry, styled) && p.nativeBlock == "" {
		p.nativeBlock = "实例描边路径带有独立区域样式"
	}
	if !slices.ContainsFunc(saved.FillGeometry, styled) {
		return nil
	}
	if node.SceneKind() != "VECTOR" {
		if p.nativeBlock == "" {
			p.nativeBlock = "实例填充路径与原矢量网络不对应"
		}
		return nil
	}
	network, err := saved.SavedVectorRegions()
	if err != nil {
		if p.nativeBlock == "" {
			p.nativeBlock = err.Error()
		}
		return nil
	}
	if network == nil {
		network, err = p.document.VectorNetwork(ctx, node.ID)
		if err != nil {
			return err
		}
	}
	paths := slices.Clone(saved.FillGeometry)
	if err := network.ResolveFillPathStyles(paths); err != nil {
		if p.nativeBlock == "" {
			p.nativeBlock = err.Error()
		}
		return nil
	}
	if !slices.ContainsFunc(network.Regions, figcodec.VectorRegion.HasFillOverride) {
		return nil
	}
	if len(paths) != len(network.Regions) {
		if p.nativeBlock == "" {
			p.nativeBlock = "保存的实例轮廓无法对应矢量区域的独立填充"
		}
		return nil
	}
	// 已投影的顶点可能经过放置缩放，这里只更新区域的有效颜料。
	placed, ok := layer["vectorNetwork"].(map[string]any)
	if !ok {
		return fmt.Errorf("%w: 图层 %s 的实例填充没有已投影矢量网络", ErrUnsupported, node.ID)
	}
	projected := make(map[string]any)
	if err := p.projectVectorNetwork(ctx, node.ID, projected, network); err != nil {
		return err
	}
	copy := maps.Clone(placed)
	copy["regions"] = projected["vectorNetwork"].(map[string]any)["regions"]
	layer["vectorNetwork"] = copy
	return nil
}

func projectGeometry(paths []figcodec.GeometryPath) []map[string]any {
	result := make([]map[string]any, 0, len(paths))
	for _, path := range paths {
		result = append(result, map[string]any{
			"windingRule":  path.WindingRule,
			"commandsBlob": storedBytes(path.Commands),
		})
	}
	return result
}

func scaledOutlineSize(size [2]float64, factor float64) [2]float64 {
	return [2]float64{size[0] * factor, size[1] * factor}
}

func resizeOutlineSize(size, before, after [2]float64, constraints [2]string) [2]float64 {
	// 路径、矢量网络和场景字段共用同一次放置计算的双精度尺寸。
	for axis, constraint := range constraints {
		switch constraint {
		case "SCALE":
			if before[axis] > 0 {
				size[axis] *= after[axis] / before[axis]
			}
		case "STRETCH":
			size[axis] = max(0, size[axis]+(after[axis]-before[axis]))
		}
	}
	return size
}

type outlineResizeStep struct {
	factor        float64
	before, after [2]float64
}

// Each instance applies its freeform constraints before the outer instance
// scales those coordinates. Retain that order down a structurally swapped tree.
func placeNestedOutlineSize(size [2]float64, steps []outlineResizeStep, constraints [2]string, resizable bool) ([2]float64, []outlineResizeStep) {
	children := make([]outlineResizeStep, 0, len(steps))
	for _, step := range steps {
		before := scaledOutlineSize(size, step.factor)
		size = before
		if resizable && step.before != step.after {
			size = resizeOutlineSize(before, step.before, step.after, constraints)
		}
		children = append(children, outlineResizeStep{factor: step.factor, before: before, after: size})
	}
	return size, children
}

type inheritedOutline struct {
	Paths []map[string]any
	Scale [2]float64
}

type instanceOutlines [2]inheritedOutline

func resizeInstanceOutlines(ctx context.Context, layer map[string]any, before, after [2]float64, factor float64,
	inherited *instanceOutlines, derived figcodec.InstanceEdit) (*instanceOutlines, error) {
	unit := [2]float64{1, 1}
	resize := unit
	if before[0] > 0 && before[1] > 0 {
		resize = [2]float64{after[0] / before[0], after[1] / before[1]}
	} else {
		factor = 1
	}
	if factor == 1 && resize == unit && derived.FillGeometry == nil && derived.StrokeGeometry == nil {
		return inherited, nil
	}
	var outlines instanceOutlines
	if inherited != nil {
		outlines = *inherited
	}
	for index, entry := range []struct {
		field string
		saved []figcodec.GeometryPath
	}{{"fillGeometry", derived.FillGeometry}, {"strokeGeometry", derived.StrokeGeometry}} {
		outline := &outlines[index]
		if entry.saved != nil {
			// 已保存的派生轮廓会取代这条路径及其继承比例。
			*outline = inheritedOutline{}
			continue
		}
		paths, _ := layer[entry.field].([]map[string]any)
		if len(paths) == 0 || (factor == 1 && resize == unit) {
			continue
		}
		if outline.Paths == nil {
			*outline = inheritedOutline{Paths: paths, Scale: unit}
		}
		// 先合并统一缩放，再合并约束比例。每次从存档操作码写出，嵌套时也只舍入一次。
		outline.Scale = scaledOutlineSize(outline.Scale, factor)
		outline.Scale = [2]float64{outline.Scale[0] * resize[0], outline.Scale[1] * resize[1]}
		if outline.Scale == unit {
			layer[entry.field] = outline.Paths
			*outline = inheritedOutline{}
			continue
		}
		result := make([]map[string]any, len(outline.Paths))
		for i, path := range outline.Paths {
			stored, ok := path["commandsBlob"].(storedBinary)
			if !ok {
				return nil, fmt.Errorf("实例路径缺少操作码")
			}
			bytes, err := figcodec.ScalePath(ctx, stored.Bytes, outline.Scale[0], outline.Scale[1])
			if err != nil {
				return nil, err
			}
			result[i] = maps.Clone(path)
			result[i]["commandsBlob"] = storedBytes(bytes)
		}
		layer[entry.field] = result
	}
	if outlines[0].Paths == nil && outlines[1].Paths == nil {
		return nil, nil
	}
	return &outlines, nil
}

func (p *sceneProjection) placeOccurrenceNetwork(ctx context.Context, layer map[string]any, id figcodec.ID, saved *figcodec.VectorNetworkSource, before, after [2]float64, derived *[2]float32) error {
	if derived != nil {
		after = [2]float64{float64(derived[0]), float64(derived[1])}
	}
	if before == after {
		return nil
	}
	source, ok := p.vectorSources[id]
	if saved != nil {
		source, ok = *saved, true
	}
	if !ok {
		return fmt.Errorf("缺少图层 %s 的原始可编辑矢量网络", id)
	}
	network := layer["vectorNetwork"].(map[string]any)
	vertices, _ := network["vertices"].([]figcodec.VectorVertex)
	segments, _ := network["segments"].([]figcodec.VectorSegment)
	vertices, segments = slices.Clone(vertices), slices.Clone(segments)
	if err := p.document.PlaceVectorCoordinates(ctx, source, figcodec.VectorPoint{X: after[0], Y: after[1]}, vertices, segments); err != nil {
		return err
	}
	result := maps.Clone(network)
	result["vertices"], result["segments"] = vertices, segments
	layer["vectorNetwork"] = result
	return nil
}

func resizePreparedNetwork(layer map[string]any, source, after [2]float64, saved *[2]float32) error {
	if saved != nil {
		after = [2]float64{float64(saved[0]), float64(saved[1])}
	}
	network, _ := layer["vectorNetwork"].(map[string]any)
	if network == nil || source == after {
		return nil
	}
	scale := [2]float64{1, 1}
	for i := range scale {
		if source[i] > 0 && after[i] > 0 {
			scale[i] = after[i] / source[i]
		}
	}
	vertices, _ := network["vertices"].([]figcodec.VectorVertex)
	segments, _ := network["segments"].([]figcodec.VectorSegment)
	vertices, segments = slices.Clone(vertices), slices.Clone(segments)
	for i := range vertices {
		if err := scaleVectorPoint(&vertices[i].VectorPoint, scale); err != nil {
			return err
		}
	}
	for i := range segments {
		if err := scaleVectorPoint(&segments[i].TangentStart, scale); err != nil {
			return err
		}
		if err := scaleVectorPoint(&segments[i].TangentEnd, scale); err != nil {
			return err
		}
	}
	result := maps.Clone(network)
	result["vertices"], result["segments"] = vertices, segments
	layer["vectorNetwork"] = result
	return nil
}

func scaleVectorPoint(point *figcodec.VectorPoint, scale [2]float64) error {
	x, y := point.X*scale[0], point.Y*scale[1]
	if math.IsNaN(x) || math.Abs(x) > 1e9 || math.IsNaN(y) || math.Abs(y) > 1e9 {
		return fmt.Errorf("缩放后 FIG 矢量网络坐标超出有效范围")
	}
	point.X, point.Y = x, y
	return nil
}
