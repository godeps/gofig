package codec

import (
	"context"
	"fmt"
	"math"
	"slices"

	"github.com/godeps/gofig/codec/kiwi"
)

// StrokeShape 描述存档的描边轮廓，或生成描边所用的中心路径和端点样式。
type StrokeShape struct {
	Outlines       []GeometryPath
	Clip           *GeometryPath
	Centerline     []byte
	Cap            string
	ExplicitJoin   bool
	Brush          bool
	MiterLimit     *float32
	Dashes         []float32
	Sides          *[4]float32
	Radii          [4]float32
	FittedLine     bool
	UniformCorners bool
}

// StrokeShape 为预览和兼容检查选择同一种描边表示。
func (d *Document) StrokeShape(ctx context.Context, node Node) (StrokeShape, error) {
	node = node.nativeFallbackNode()
	source := d.nodeRef(node.ID)
	useOutlines := source == nil || node.Kind == "VECTOR" || node.Kind == "LINE" ||
		source.Width == node.Width && source.Height == node.Height && source.Radius == node.Radius &&
			source.StrokeWeight == node.StrokeWeight && source.StrokeAlign == node.StrokeAlign &&
			source.StrokeJoin == node.StrokeJoin && source.IndependentStrokeWeights == node.IndependentStrokeWeights &&
			source.IndependentCorners == node.IndependentCorners && source.CornerSmoothing == node.CornerSmoothing && source.ResolvedCornerRadii() == node.ResolvedCornerRadii()
	if source != nil && (node.Kind == "VECTOR" || node.Kind == "LINE") {
		outline := OccurrenceOutline{Source: node.ID, Scale: GeometryScale(
			[2]float32{source.Width, source.Height}, [2]float32{node.Width, node.Height})}
		return d.strokeShapeFor(ctx, node, outline, outline, ID{}, nil, useOutlines, 1, 1, InstanceEdit{})
	}
	return d.strokeShape(ctx, node, useOutlines)
}

// HasStrokeWidth 保留独立边宽，哪怕存档的统一宽度为零。
func (n Node) HasStrokeWidth() bool {
	return n.StrokeWeight != 0 || n.IndependentStrokeWeights
}

var strokeSideFields = [...]string{"borderTopWeight", "borderRightWeight", "borderBottomWeight", "borderLeftWeight"}

func strokeLength(value float32) bool {
	return finite(value) && value >= 0 && value <= 1e7
}

func (d *Document) strokeShape(ctx context.Context, node Node, useOutlines bool) (StrokeShape, error) {
	source := OccurrenceOutline{Source: node.ID, Scale: [2]float64{1, 1}}
	return d.strokeShapeFor(ctx, node, source, source, ID{}, nil, useOutlines, 1, 1, InstanceEdit{})
}

// OccurrenceStrokeShape 解析实例的有效描边，并将轮廓、裁切和中心路径转到放置坐标。
func (d *Document) OccurrenceStrokeShape(ctx context.Context, occurrence InstanceOccurrence) (StrokeShape, error) {
	node, fill, stroke := occurrence.Layer.nativeFallbackNode(), occurrence.FillOutline, occurrence.StrokeOutline
	placedVectorRadius := node.Kind == "VECTOR" &&
		slices.ContainsFunc(occurrence.Edits, func(edit InstanceEdit) bool { return edit.CornerRadius != nil })
	if placedVectorRadius && (!node.savedCenterVectorStroke() || !validPlacedVectorStroke(stroke.Paths)) {
		return StrokeShape{}, fmt.Errorf("矢量圆角覆盖缺少有效放置的描边轮廓")
	}
	useOutlines := fill.Paths == nil
	if useOutlines && stroke.Paths == nil && node.Kind != "VECTOR" && node.Kind != "LINE" {
		source, _ := d.Node(stroke.Source)
		placed := ScaleInstancePlacement(source, float32(stroke.Scale[0]))
		useOutlines = stroke.Scale[0] == stroke.Scale[1] &&
			placed.Width == node.Width && placed.Height == node.Height && placed.Radius == node.Radius &&
			placed.ResolvedCornerRadii() == node.ResolvedCornerRadii() && placed.IndependentCorners == node.IndependentCorners &&
			placed.CornerSmoothing == node.CornerSmoothing && placed.StrokeWeight == node.StrokeWeight &&
			placed.StrokeAlign == node.StrokeAlign && placed.StrokeJoin == node.StrokeJoin
	}
	style := effectiveStrokeEdit(occurrence.Edits)
	for _, edit := range occurrence.Edits {
		if edit.changesStrokeOutline(node) && stroke.Paths == nil {
			useOutlines = false
		}
	}
	shape, err := d.strokeShapeFor(ctx, node, fill, stroke, occurrence.Definition, nil, useOutlines, occurrence.PlacementScale, occurrence.Scale, style)
	if err == nil && placedVectorRadius {
		if len(shape.Dashes) != 0 {
			return StrokeShape{}, fmt.Errorf("矢量圆角覆盖需要重新计算虚线中心路径")
		}
		bounds, hasPoints, err := PathCoordinateBounds(ctx, shape.Outlines[0].Commands)
		if err != nil {
			return StrokeShape{}, err
		}
		if !hasPoints || bounds[0] == bounds[2] || bounds[1] == bounds[3] {
			return StrokeShape{}, fmt.Errorf("矢量圆角覆盖的放置描边轮廓没有面积")
		}
	}
	return shape, err
}

// StrokeAttributes resolves the authored cap, join presence, dash lengths and side
// weights without requesting a drawable outline. JSX exposes this metadata even
// when a brush or vertex paint cannot be recreated by its stroke shorthand.
func (d *Document) StrokeAttributes(ctx context.Context, node Node, placed *InstanceOccurrence) (StrokeShape, error) {
	var style InstanceEdit
	var definition ID
	outer, inner := float32(1), float32(1)
	if placed != nil {
		style = effectiveStrokeEdit(placed.Edits)
		definition, outer, inner = placed.Definition, placed.PlacementScale, placed.Scale
	}
	shape, err := d.readStrokeAttributes(ctx, node, definition, nil, outer, inner, style)
	if err == nil && shape.Sides != nil && node.variableStrokeSides != nil {
		for i, weight := range node.variableStrokeSides {
			if weight != nil {
				shape.Sides[i] = *weight
			}
		}
	}
	return shape, err
}

func effectiveStrokeEdit(edits []InstanceEdit) InstanceEdit {
	var style InstanceEdit
	for _, edit := range edits {
		if edit.StrokeJoin != nil {
			style.StrokeJoin = edit.StrokeJoin
		}
		if edit.StrokeCap != nil {
			style.StrokeCap = edit.StrokeCap
		}
		if edit.StrokeMiterLimit != nil {
			style.StrokeMiterLimit = edit.StrokeMiterLimit
		}
		if edit.DashPattern != nil {
			style.DashPattern = edit.DashPattern
			style.placementUnits = edit.PlacementUnits()
		}
		for i, weight := range edit.BorderWidths {
			if weight != nil {
				placed := *weight * edit.PlacementUnits()
				style.BorderWidths[i] = &placed
			}
		}
	}
	return style
}

func (d *Document) readStrokeAttributes(ctx context.Context, node Node, definition ID, record []byte, outer, inner float32, style InstanceEdit) (StrokeShape, error) {
	var shape StrokeShape
	unsupported := func(feature string) error { return fmt.Errorf("描边特性「%s」", feature) }
	if node.IndependentStrokeWeights {
		shape.Sides = new([4]float32)
	}
	shape.ExplicitJoin = style.StrokeJoin != nil
	fieldScale := inner
	if style.StrokeCap != nil {
		shape.Cap = *style.StrokeCap
	}
	shape.MiterLimit = style.StrokeMiterLimit
	if style.DashPattern != nil {
		var err error
		shape.Dashes, err = scaledDashPattern(style.DashPattern, style.PlacementUnits())
		if err != nil {
			return shape, err
		}
	}
	readStyle := func(field *kiwi.Field, raw []byte) error {
		switch field.Name {
		case "strokeJoin":
			shape.ExplicitJoin = true
		case "strokeCap":
			if style.StrokeCap != nil {
				return nil
			}
			var err error
			shape.Cap, err = readEnum(ctx, field, raw)
			if err == nil && !supportsStrokeCap(shape.Cap) {
				return unsupported("该描边端点")
			}
			return err
		case "dashPattern":
			if style.DashPattern != nil {
				return nil
			}
			items, err := field.DecodeValue(ctx, raw, 65_536)
			if err != nil {
				return err
			}
			pattern, ok := items.([]any)
			if !ok {
				return unsupported("有效的虚线间隔")
			}
			shape.Dashes, err = scaledDashPattern(pattern, fieldScale)
			return err
		case "miterLimit":
			if style.StrokeMiterLimit != nil {
				return nil
			}
			limit, err := readScalar[float32](ctx, field, raw)
			if err == nil && !strokeLength(limit) {
				return unsupported("有效的尖角限制")
			}
			shape.MiterLimit = &limit
			return err
		case "brushType", "scatterStrokeSettings", "stretchStrokeSettings", "scatterBrushTransforms":
			shape.Brush = true
		default:
			if i := slices.Index(strokeSideFields[:], field.Name); i >= 0 && shape.Sides != nil {
				weight, err := readScalar[float32](ctx, field, raw)
				if err == nil && !strokeLength(weight) {
					return unsupported("有效的独立边框宽度")
				}
				shape.Sides[i] = weight * fieldScale
				return err
			}
		}
		return nil
	}
	var readErr error
	if record != nil {
		readErr = d.node.Visit(ctx, record, readStyle)
	} else {
		readErr = d.visitStrokeFields(ctx, node.ID, definition, func(field *kiwi.Field, raw []byte, placed bool) error {
			fieldScale = inner
			if placed {
				fieldScale = outer
			}
			return readStyle(field, raw)
		})
	}
	if readErr != nil {
		return StrokeShape{}, readErr
	}
	if shape.Sides != nil {
		for i, weight := range style.BorderWidths {
			if weight != nil {
				shape.Sides[i] = *weight
			}
		}
	}
	return shape, nil
}

func (d *Document) strokeShapeFor(ctx context.Context, node Node, fill, stroke OccurrenceOutline, definition ID, record []byte, useOutlines bool, outer, inner float32, style InstanceEdit) (StrokeShape, error) {
	var shape StrokeShape
	unsupported := func(feature string) error { return fmt.Errorf("描边特性「%s」", feature) }
	rectangular := false
	switch node.Kind {
	case "FRAME", "INSTANCE", "SECTION", "RECTANGLE", "ROUNDED_RECTANGLE", "SYMBOL":
		rectangular = true
	case "BOOLEAN_OPERATION", "ELLIPSE", "VECTOR", "LINE", "REGULAR_POLYGON", "STAR", "TEXT_PATH", "TEXT":
	default:
		return shape, unsupported("该图层类型的描边")
	}
	if node.HasCustomCorners() && !node.SupportsRectCorners() && (!node.IsPolygon() || node.IndependentCorners) && !node.savedCenterVectorStroke() {
		return shape, unsupported("该形状的独立或平滑圆角")
	}
	switch node.StrokeAlign {
	case "CENTER", "INSIDE", "OUTSIDE":
	default:
		return shape, unsupported("该描边对齐方式")
	}
	switch node.StrokeJoin {
	case "", "MITER", "ROUND", "BEVEL":
	default:
		return shape, unsupported("该描边连接方式")
	}
	if !strokeLength(node.StrokeWeight) {
		return shape, unsupported("有效的描边宽度")
	}
	if !strokeLength(node.Width) || !strokeLength(node.Height) || !strokeLength(node.Radius) {
		return shape, unsupported("有效的描边尺寸与圆角")
	}
	if node.IndependentStrokeWeights && !rectangular {
		return shape, unsupported("该形状的独立边框宽度")
	}
	var err error
	shape, err = d.readStrokeAttributes(ctx, node, definition, record, outer, inner, style)
	if err != nil {
		return StrokeShape{}, err
	}
	if shape.Brush {
		return StrokeShape{}, unsupported("笔刷轮廓")
	}
	if shape.Sides != nil && node.variableStrokeSides != nil {
		for i, weight := range node.variableStrokeSides {
			if weight == nil || *weight == shape.Sides[i] {
				continue
			}
			if stroke.Paths != nil {
				return StrokeShape{}, unsupported("独立边框变量需要重算保存的实例描边")
			}
			shape.Sides[i] = *weight
			useOutlines = false
		}
	}
	radii := node.ResolvedCornerRadii()
	smooth := node.CornerSmoothing > 0 && (node.IndependentCorners && slices.Max(radii[:]) > 0 || !node.IndependentCorners && node.Radius > 0)
	if node.UniformContainerFill() && !smooth && len(shape.Dashes) == 0 && (node.ComponentSet || shape.Sides == nil) {
		// CanvasKit 为集合和分区的普通描边构造与填充相同的 RRect。
		shape.UniformCorners = true
		node.IndependentCorners, node.CornerSmoothing = false, 0
		shape.Sides, useOutlines = nil, false
	}
	// Boolean contours change when operands move. Resolve the live result before stroking it.
	if node.Kind == "BOOLEAN_OPERATION" {
		useOutlines = false
	} else {
		shape.Outlines = stroke.Paths
	}
	if shape.Outlines == nil && useOutlines {
		var err error
		shape.Outlines, err = d.Geometry(ctx, stroke.Source, true)
		if err != nil {
			return StrokeShape{}, err
		}
	}
	if node.Kind == "TEXT_PATH" && len(shape.Outlines) == 0 {
		return StrokeShape{}, unsupported("文字描边缺少已保存的轮廓")
	}
	shape.Radii = node.ResolvedCornerRadii()
	if !node.IndependentCorners {
		shape.Radii = [4]float32{node.Radius, node.Radius, node.Radius, node.Radius}
	}
	if !finite(node.CornerSmoothing) || node.CornerSmoothing < 0 || node.CornerSmoothing > 1 ||
		slices.ContainsFunc(shape.Radii[:], func(radius float32) bool { return !strokeLength(radius) }) {
		return StrokeShape{}, unsupported("有效的描边圆角")
	}
	if node.savedCenterVectorStroke() && node.CornerSmoothing > 0 && (len(shape.Dashes) != 0 || len(shape.Outlines) == 0) {
		return StrokeShape{}, unsupported("平滑矢量的原稿实线轮廓")
	}
	if (node.IndependentCorners || node.CornerSmoothing > 0) && !rectangular && !node.IsPolygon() && !node.savedCenterVectorStroke() {
		return StrokeShape{}, unsupported("该形状的独立或平滑圆角")
	}
	if rectangular && len(shape.Outlines) == 0 && node.CornerSmoothing > 0 && (shape.Sides != nil || len(shape.Dashes) > 0) {
		return StrokeShape{}, unsupported("重建带平滑圆角的虚线或独立边框")
	}
	if slices.ContainsFunc(shape.Outlines, func(path GeometryPath) bool { return path.Style != 0 }) {
		return StrokeShape{}, unsupported("轮廓的独立区域样式")
	}
	if len(shape.Outlines) != 0 && stroke.Scale != ([2]float64{1, 1}) {
		shape.Outlines = slices.Clone(shape.Outlines)
		for i, path := range shape.Outlines {
			commands, err := ScalePath(ctx, path.Commands, stroke.Scale[0], stroke.Scale[1])
			if err != nil {
				return StrokeShape{}, err
			}
			shape.Outlines[i].Commands = commands
		}
	}
	needsClip := node.StrokeAlign != "CENTER"
	if (node.Kind == "TEXT" || node.Kind == "TEXT_PATH") && node.StrokeAlign == "OUTSIDE" {
		// 文本轮廓已包含外侧笔画；其填充由字符路径独立绘制。
		needsClip = false
	}
	if node.IsPolygon() && fill.Paths == nil {
		path, err := node.PolygonOutline()
		if err != nil {
			return StrokeShape{}, err
		}
		if len(shape.Outlines) == 0 {
			shape.Centerline = path.Commands
		}
		if needsClip {
			shape.Clip = &path
		}
	}
	if node.Kind == "VECTOR" || node.Kind == "LINE" {
		network, err := d.VectorNetwork(ctx, node.ID)
		if err != nil {
			return StrokeShape{}, err
		}
		if network != nil && network.HasActiveStrokeStyles() {
			return StrokeShape{}, unsupported("矢量网络的共享描边样式")
		}
		if network != nil && slices.ContainsFunc(network.Vertices, func(vertex VectorVertex) bool {
			return !supportsStrokeCap(vertex.StrokeCap) && !(vertex.StrokeCap == "CIRCLE_FILLED" && validPlacedVectorStroke(shape.Outlines))
		}) {
			return StrokeShape{}, unsupported("矢量网络的独立端点")
		}
		if len(shape.Outlines) == 0 && fill.Paths == nil {
			if node.Kind == "LINE" && network == nil {
				shape.FittedLine = true
			} else if node.Radius == 0 && network != nil {
				shape.Centerline, err = network.openStrokePath(ctx)
				if err != nil {
					return StrokeShape{}, err
				}
			}
			if len(shape.Centerline) == 0 && !shape.FittedLine {
				// 编辑后的复合操作数可以缺少独立描边缓存。
				// 编辑校验与重开归档都从可编辑网络重建描边。
				if node.Kind != "VECTOR" || network == nil || !d.IsBooleanOperand(node.ID) || stroke.Scale != ([2]float64{1, 1}) {
					return StrokeShape{}, unsupported("可重建的矢量中心路径")
				}
				if node.StrokeWeight > 0 {
					shape.Outlines, err = operandVectorStrokeOutlines(ctx, node, network, shape)
					if err != nil {
						return StrokeShape{}, err
					}
					if len(shape.Outlines) == 0 {
						return StrokeShape{}, unsupported("可重建的矢量描边轮廓")
					}
				}
			}
			if len(shape.Centerline) != 0 && stroke.Scale != ([2]float64{1, 1}) {
				shape.Centerline, err = ScalePath(ctx, shape.Centerline, stroke.Scale[0], stroke.Scale[1])
				if err != nil {
					return StrokeShape{}, err
				}
			}
		}
		if node.Kind == "LINE" || fill.Paths == nil && network != nil && network.hasOpenEdges() {
			needsClip = false
		}
	}
	// 派生填充改变了轮廓，描边须使用同一放置下的裁切或中心路径。
	usesDerivedCenterline := node.Kind != "BOOLEAN_OPERATION" && len(shape.Outlines) == 0 && fill.Paths != nil
	if len(shape.Outlines) != 0 && needsClip && shape.Clip == nil || usesDerivedCenterline {
		fills := fill.Paths
		var err error
		if fills == nil {
			fills, err = d.Geometry(ctx, fill.Source, false)
			if err != nil {
				return StrokeShape{}, err
			}
		}
		var path GeometryPath
		switch {
		case len(fills) == 1 && fills[0].Style == 0:
			path = fills[0]
		case len(fills) > 1 && !usesDerivedCenterline:
			// Each source region has its own winding rule. Union their enclosed areas
			// for clipping without dropping holes or joining separate centerlines.
			union, err := unionGeometry(ctx, fills)
			if err != nil {
				return StrokeShape{}, err
			}
			if len(union.Data) == 0 {
				return StrokeShape{}, unsupported("有效的多区域裁切轮廓")
			}
			path = GeometryPath{Commands: union.Data, WindingRule: "NONZERO"}
			if union.EvenOdd {
				path.WindingRule = "EVENODD"
			}
		default:
			return StrokeShape{}, unsupported("用于描边对齐的单一填充轮廓")
		}
		if fill.Scale != ([2]float64{1, 1}) {
			path.Commands, err = ScalePath(ctx, path.Commands, fill.Scale[0], fill.Scale[1])
			if err != nil {
				return StrokeShape{}, err
			}
		}
		if usesDerivedCenterline {
			shape.Centerline = path.Commands
		}
		if needsClip {
			shape.Clip = &path
		}
	}
	if len(shape.Outlines) == 0 && len(shape.Dashes) > 0 {
		length := 4 * float64(node.Width+node.Height)
		if len(shape.Centerline) != 0 {
			// 控制点折线是贝塞尔弧长的上界。
			length = 0
			var previous [2]float64
			err := visitPath(ctx, shape.Centerline, func(axis int, coordinate float32, _ []byte) error {
				value := float64(coordinate)
				length += math.Abs(previous[axis] - value)
				previous[axis] = value
				return nil
			})
			if err != nil {
				return StrokeShape{}, err
			}
		}
		period := 0.0
		for _, interval := range shape.Dashes {
			period += float64(interval)
		}
		if (8+length/period)*float64(len(shape.Dashes)) > 200_000 {
			return StrokeShape{}, unsupported("虚线间隔的绘制预算")
		}
	}
	return shape, nil
}

// 放置记录的描边字段优先，缺省字段继承有效主组件。
func (d *Document) visitStrokeFields(ctx context.Context, id, definition ID, read func(*kiwi.Field, []byte, bool) error) error {
	if definition == (ID{}) {
		return d.VisitFields(ctx, id, func(f *kiwi.Field, raw []byte) error { return read(f, raw, false) })
	}
	placed := make(map[string]bool, 8)
	if err := d.VisitFields(ctx, id, func(field *kiwi.Field, raw []byte) error {
		switch field.Name {
		case "strokeCap", "strokeJoin", "dashPattern", "miterLimit", "borderStrokeWeightsIndependent",
			"borderTopWeight", "borderRightWeight", "borderBottomWeight", "borderLeftWeight",
			"brushType", "scatterStrokeSettings", "stretchStrokeSettings", "scatterBrushTransforms":
			placed[field.Name] = true
			return read(field, raw, true)
		}
		return nil
	}); err != nil {
		return err
	}
	return d.VisitFields(ctx, definition, func(field *kiwi.Field, raw []byte) error {
		if placed[field.Name] {
			return nil
		}
		return read(field, raw, false)
	})
}

// 显式放置使用声明所在实例的比例，源字段使用读取该字段的放置或定义比例。
func scaledDashPattern(pattern []any, scale float32) ([]float32, error) {
	out := make([]float32, len(pattern))
	for i, item := range pattern {
		interval, ok := item.(float32)
		if !ok {
			return nil, fmt.Errorf("描边特性「有效的虚线间隔」")
		}
		out[i] = interval * scale
	}
	return normalizeDashPattern(out)
}

// 全零间隔作为实线绘制，奇数间隔复制一轮；两种情况都保留原始存档数组。
func normalizeDashPattern(pattern []float32) ([]float32, error) {
	period := 0.0
	for _, interval := range pattern {
		if !finite(interval) || interval < 0 {
			return nil, fmt.Errorf("描边特性「有效的虚线间隔」")
		}
		period += float64(interval)
	}
	if len(pattern)%2 != 0 {
		period *= 2
	}
	if len(pattern) > 65_536 || period != 0 && len(pattern)%2 != 0 && len(pattern) > 32_768 || period > math.MaxFloat32 {
		return nil, fmt.Errorf("描边特性「有效的虚线周期」")
	}
	if period == 0 {
		return nil, nil
	}
	if len(pattern)%2 != 0 {
		pattern = append(slices.Clone(pattern), pattern...)
	}
	return pattern, nil
}

func supportsStrokeCap(cap string) bool {
	switch cap {
	case "", "NONE", "ROUND", "SQUARE":
		return true
	default:
		return false
	}
}

// CheckStrokePaint 检查已解析的可见颜料能否原生绘制。
func CheckStrokePaint(paint Paint) error {
	if paint.Kind != "SOLID" || paint.Bound || paint.BlendMode != "" && paint.BlendMode != "NORMAL" {
		return fmt.Errorf("原生描边需要可解析且正常混合的纯色颜料")
	}
	return nil
}
