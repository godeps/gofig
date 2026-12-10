package codec

import (
	"context"
	"fmt"
	"slices"
)

// 居中的无填充矢量在半径为零时会改画中心线；正半径才使用原稿描边。
func (n Node) savedCenterVectorStroke() bool {
	return n.Kind == "VECTOR" && n.StrokeAlign == "CENTER" && n.HasStrokeWidth() && !n.IndependentCorners &&
		strokeLength(n.Radius) && n.Radius > 0 && n.CornerSmoothing >= 0 && n.CornerSmoothing <= 1
}

func (edit InstanceEdit) usesPlacedVectorRadius(before, node Node, derived InstanceEdit) bool {
	if before.Kind != "VECTOR" || node.Kind != "VECTOR" || edit.CornerRadius == nil ||
		!derived.IsDerivedRecord() || len(edit.Path) == 0 || !slices.Equal(edit.Path, derived.Path) ||
		edit.SeparateCorners != nil || edit.CornerRadii != [4]*float32{} || edit.CornerSmoothing != nil {
		return false
	}
	// 零半径没有改变已有的填充轮廓，仍须由相同路径的派生记录证明它存在。
	if before.Radius == 0 && node.Radius == 0 && *edit.CornerRadius == 0 &&
		!node.IndependentCorners && node.CornerSmoothing == 0 && len(derived.FillGeometry) != 0 {
		return true
	}
	// 正半径的居中矢量描边画已保存的轮廓。
	return node.savedCenterVectorStroke() && node.StrokeWeight > 0 && node.CornerSmoothing == 0 &&
		!node.IsMask && !node.ClipsContent && len(node.Children) == 0 &&
		*edit.CornerRadius > 0 &&
		derived.VectorNetwork == nil && derived.FillGeometry == nil && validPlacedVectorStroke(derived.StrokeGeometry)
}

func validPlacedVectorStroke(paths []GeometryPath) bool {
	return len(paths) == 1 && paths[0].Style == 0 && !paths[0].unknownWinding &&
		len(paths[0].Commands) != 0 && (paths[0].WindingRule == "NONZERO" || paths[0].WindingRule == "EVENODD")
}

// CheckSavedVectorSmoothing 检查放置前的矢量是否确实用保存的轮廓绘制平滑圆角。
func (r *StyleResolver) CheckSavedVectorSmoothing(ctx context.Context, node Node) error {
	if node.savedCenterVectorStroke() {
		return r.checkSavedVectorCornerStroke(ctx, node)
	}
	return r.checkSavedVectorCornerFill(ctx, node)
}

func (r *StyleResolver) checkSavedVectorCornerFill(ctx context.Context, node Node) error {
	unsupported := fmt.Errorf("矢量的平滑圆角需要验证原稿填充或描边轮廓")
	source := r.document.nodeRef(node.ID)
	if source == nil || source.Kind != "VECTOR" || node.Kind != "VECTOR" ||
		!strokeLength(node.Radius) || !finite(node.CornerSmoothing) ||
		node.CornerSmoothing < 0 || node.CornerSmoothing > 1 || node.IsMask || node.ClipsContent ||
		len(node.Children) != 0 || r.document.IsBooleanOperand(node.ID) {
		return unsupported
	}
	fills, err := r.Paints(ctx, node.ID, false)
	if err != nil {
		return err
	}
	strokes, err := r.Paints(ctx, node.ID, true)
	if err != nil {
		return err
	}
	visible := func(paint Paint) bool { return paint.Visible }
	if !slices.ContainsFunc(fills, visible) || slices.ContainsFunc(strokes, visible) {
		return unsupported
	}
	network, err := r.document.VectorNetwork(ctx, node.ID)
	if err != nil {
		return err
	}
	if network == nil || len(network.Regions) != 1 || network.hasOpenEdges() ||
		network.Regions[0].HasFillOverride() || network.HasActiveStrokeStyles() ||
		node.IndependentCorners && !network.savedRectangleRadii(*source, node) {
		return unsupported
	}
	paths, _, err := r.document.savedGeometry(ctx, node.ID, false, true)
	if err != nil {
		return err
	}
	if len(paths) != 1 || paths[0].WindingRule != network.Regions[0].WindingRule {
		return unsupported
	}
	if err := network.ResolveFillPathStyles(paths); err != nil {
		return err
	}
	if network.Regions[0].HasFillOverride() {
		return unsupported
	}
	effects, err := r.Effects(ctx, node.ID)
	if err != nil {
		return err
	}
	if len(effects) != 0 {
		return unsupported
	}
	// 与 CanvasKit 的矢量填充一致，平滑度保留在节点上，绘制采用完整的已存路径。
	return nil
}

// The imported vector retains its separate rectangle fields and authoring
// vertices. A closed four-sided network proves which corner each saved radius
// belongs to before the renderer paints the original filled outline.
func (network *VectorNetwork) savedRectangleRadii(source, node Node) bool {
	if !source.IndependentCorners || source.CornerRadii != node.CornerRadii ||
		node.CornerRadiiSet != [4]bool{true, true, true, true} || node.Width <= 0 || node.Height <= 0 ||
		len(network.Vertices) != 4 || len(network.Segments) != 4 || len(network.Regions) != 1 ||
		len(network.Regions[0].Loops) != 1 || len(network.Regions[0].Loops[0]) != 4 {
		return false
	}
	corners := [4]VectorPoint{{}, {X: float64(node.Width)}, {X: float64(node.Width), Y: float64(node.Height)}, {Y: float64(node.Height)}}
	var seen [4]bool
	for _, vertex := range network.Vertices {
		i := slices.Index(corners[:], vertex.VectorPoint)
		if i < 0 || seen[i] || vertex.CornerRadius == nil || !strokeLength(*vertex.CornerRadius) ||
			*vertex.CornerRadius != node.CornerRadii[i] {
			return false
		}
		seen[i] = true
	}
	var joined [4][4]bool
	for _, segment := range network.Segments {
		if segment.Start >= 4 || segment.End >= 4 || segment.Start == segment.End || segment.TangentStart != (VectorPoint{}) || segment.TangentEnd != (VectorPoint{}) {
			return false
		}
		i, j := min(segment.Start, segment.End), max(segment.Start, segment.End)
		a, b := network.Vertices[i], network.Vertices[j]
		if joined[i][j] || a.X != b.X && a.Y != b.Y {
			return false
		}
		joined[i][j] = true
	}
	return true
}

// CheckSavedVectorCornerBinding 验证图层圆角变量可保留为编辑声明，而绘制仍使用保存的局部轮廓。
func (r *StyleResolver) CheckSavedVectorCornerBinding(ctx context.Context, node Node, scope *VariableScope, declaration map[string]any) error {
	const field = "CORNER_RADIUS"
	unsupported := fmt.Errorf("图层属性 %q 的变量绑定需要可验证的矢量轮廓", field)
	center := node.savedCenterVectorStroke()
	if !center && (node.Kind != "VECTOR" || node.StrokeAlign != "OUTSIDE" || !node.HasStrokeWidth() || node.HasCustomCorners()) {
		return unsupported
	}
	binding, err := ParsePropertyBinding(field, declaration)
	if err != nil {
		return err
	}
	value, _, err := scope.PropertyValue(field, binding)
	if err != nil {
		return err
	}
	if radius, ok := value.(float32); !ok || !strokeLength(radius) || center && radius == 0 {
		return unsupported
	}
	if err := r.checkSavedVectorCornerStroke(ctx, node); err != nil {
		return fmt.Errorf("图层属性 %q: %w", field, err)
	}
	return nil
}

func (r *StyleResolver) checkSavedVectorCornerStroke(ctx context.Context, node Node) error {
	unsupported := fmt.Errorf("矢量圆角需要可验证的原稿描边轮廓")
	source := r.document.nodeRef(node.ID)
	if source == nil || source.StrokeAlign != node.StrokeAlign || node.IsMask || node.ClipsContent || len(node.Children) != 0 || r.document.IsBooleanOperand(node.ID) {
		return unsupported
	}
	fills, err := r.Paints(ctx, node.ID, false)
	if err != nil {
		return err
	}
	network, err := r.document.VectorNetwork(ctx, node.ID)
	if err != nil {
		return err
	}
	if slices.ContainsFunc(fills, func(paint Paint) bool { return paint.Visible }) || network != nil && slices.ContainsFunc(network.Regions, VectorRegion.HasFillOverride) {
		return unsupported
	}
	effects, err := r.Effects(ctx, node.ID)
	if err != nil {
		return err
	}
	shape, err := r.document.StrokeShape(ctx, node)
	if err != nil {
		return err
	}
	if len(effects) != 0 || len(shape.Dashes) != 0 || len(shape.Outlines) == 0 {
		return unsupported
	}
	return nil
}
