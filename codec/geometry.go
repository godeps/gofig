package codec

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
)

// GeometryChange 描述原位修改的坐标、尺寸和基本显示属性。
type GeometryChange struct {
	X, Y, Width, Height *float32
	Opacity, Radius     *float32
	Visible             *bool
	// CornerRadii 按左上、右上、右下、左下排列，nil 保留该角原有设置。
	CornerRadii        [4]*float32
	IndependentCorners *bool
	PointCount         *uint32
	StarInnerRadius    *float32
	CornerSmoothing    *float32
}

var cornerRadiusFields = [...]string{
	"rectangleTopLeftCornerRadius", "rectangleTopRightCornerRadius", "rectangleBottomRightCornerRadius", "rectangleBottomLeftCornerRadius",
}

// HasCustomCorners 报告图层是否启用了独立圆角或保存了平滑度。
func (n Node) HasCustomCorners() bool {
	return n.IndependentCorners || n.CornerSmoothing != 0
}

// ResolvedCornerRadii 返回四角保存的值，未显式保存的角继承统一半径。
func (n Node) ResolvedCornerRadii() [4]float32 {
	radii := n.CornerRadii
	for i, set := range n.CornerRadiiSet {
		if !set {
			radii[i] = n.Radius
		}
	}
	return radii
}

// SameCornerShape compares effective corners for a variable change. A uniform
// radius on a rounded rectangle saturates at half its shorter side.
func (n Node) SameCornerShape(other Node) bool {
	if n.IndependentCorners != other.IndependentCorners || n.CornerSmoothing != other.CornerSmoothing {
		return false
	}
	a, b := n.ResolvedCornerRadii(), other.ResolvedCornerRadii()
	if n.Radius == other.Radius && a == b {
		return true
	}
	if n.Kind != other.Kind || !n.SupportsRectCorners() || n.UniformContainerFill() ||
		n.Width != other.Width || n.Height != other.Height || n.Width <= 0 || n.Height <= 0 {
		return false
	}
	if !n.IndependentCorners {
		a, b = [4]float32{n.Radius, n.Radius, n.Radius, n.Radius}, [4]float32{other.Radius, other.Radius, other.Radius, other.Radius}
	}
	limit := min(n.Width, n.Height) / 2
	return a == [4]float32{a[0], a[0], a[0], a[0]} && b == [4]float32{b[0], b[0], b[0], b[0]} &&
		a[0] >= limit && b[0] >= limit
}

// SupportsRectCorners 判断原生预览是否使用矩形轮廓绘制这种图层。
func (n Node) SupportsRectCorners() bool {
	if kind, fallback := n.NativeFallbackKind(); fallback {
		return kind == "RECTANGLE"
	}
	switch n.Kind {
	case "FRAME":
		return n.ComponentSet || !n.ResizeToFit || n.Stack.Direction != "" && n.Stack.Direction != "NONE"
	case "INSTANCE", "SECTION", "SYMBOL", "RECTANGLE", "ROUNDED_RECTANGLE":
		return true
	default:
		return false
	}
}

// UniformContainerFill 对应 CanvasKit renderSection 和 renderComponentSet 的统一圆角内容边界。
func (n Node) UniformContainerFill() bool { return n.Kind == "SECTION" || n.ComponentSet }

// LocalizeToolPosition maps the plugin's nearest container coordinates through fitted
// groups and Boolean operations to the direct parent used by the FIG record.
func (d *Document) LocalizeToolPosition(node Node, change GeometryChange) GeometryChange {
	if change.X == nil && change.Y == nil {
		return change
	}
	group := [6]float32{1, 0, 0, 0, 1, 0}
	for parent := d.nodeRef(node.Parent); parent != nil && (parent.IsFittedGroup() || parent.Kind == "BOOLEAN_OPERATION"); parent = d.nodeRef(parent.Parent) {
		group = multiplyTransform(parent.Transform, group)
	}
	if group == ([6]float32{1, 0, 0, 0, 1, 0}) {
		return change
	}
	m := multiplyTransform(group, node.Transform)
	if change.X != nil {
		m[2] = *change.X
	}
	if change.Y != nil {
		m[5] = *change.Y
	}
	if inv, ok := inverseTransform(group); ok {
		m = multiplyTransform(inv, m)
	}
	// In an axis-aligned group only the explicitly edited axis needs updating.
	if change.X != nil || group[1] != 0 {
		change.X = &m[2]
	}
	if change.Y != nil || group[3] != 0 {
		change.Y = &m[5]
	}
	return change
}

// SetGeometry 修改已存在的图层，并根据自由布局约束调整受影响的后代。
func (d *Document) SetGeometry(ctx context.Context, id ID, change GeometryChange) error {
	return d.changeGeometry(ctx, id, change, true)
}

// SetDerivedGeometry 保存自动排版产生的尺寸和位置，同时保留变量声明。
func (d *Document) SetDerivedGeometry(ctx context.Context, id ID, change GeometryChange) error {
	return d.changeGeometry(ctx, id, change, false)
}

func (d *Document) changeGeometry(ctx context.Context, id ID, change GeometryChange, explicit bool) error {
	if !d.routingConnectors && len(d.connectorIDs) != 0 &&
		(change.X != nil || change.Y != nil || change.Width != nil || change.Height != nil) {
		return d.EditWithConnectorRouting(ctx, nil, func(draft *Document) error {
			return draft.changeGeometry(ctx, id, change, explicit)
		})
	}
	var literal GeometryChange
	if explicit {
		literal = change
	}
	node := d.mutableNode(id)
	if node == nil {
		return fmt.Errorf("FIG 图层不存在: %s", id)
	}
	if change.Radius != nil && node.Radius != *change.Radius && node.Kind == "VECTOR" && d.IsBooleanOperand(id) {
		return fmt.Errorf("FIG 布尔操作数 %s 需要重新计算矢量圆角", id)
	}
	if node.Kind == "CONNECTOR" && (change.X != nil || change.Y != nil || change.Width != nil || change.Height != nil) {
		return errors.New("连接线的位置和尺寸由端点与控制点决定")
	}
	resized := change.Width != nil && node.Width != *change.Width || change.Height != nil && node.Height != *change.Height
	if resized && node.Kind == "TEXT_PATH" {
		return fmt.Errorf("路径文字 %s 需要按新尺寸重新排版", node.ID)
	}
	if resized && node.Stack.Direction == "GRID" && node.Kind != "INSTANCE" {
		if !node.HasSize {
			return fmt.Errorf("FIG 网格 %s 缺少源尺寸", node.ID)
		}
		return d.Edit(func(draft *Document) error {
			node := draft.mutableNode(id)
			before := [2]float32{node.Width, node.Height}
			if err := draft.setGeometry(ctx, node, change, literal); err != nil {
				return err
			}
			return draft.reflowNode(ctx, node, &before, nil)
		})
	}
	if !resized || len(node.Children) == 0 && node.Kind != "VECTOR" && node.Kind != "LINE" && node.Kind != "INSTANCE" {
		return d.setGeometry(ctx, node, change, literal)
	}
	return d.Edit(func(draft *Document) error {
		return draft.resizeGeometry(ctx, draft.nodeRef(id), change, false, literal)
	})
}

func (d *Document) setGeometry(ctx context.Context, node *Node, change GeometryChange, literal GeometryChange) error {
	replacement := make(map[string]any)
	transform := node.Transform
	// An authored move replaces the saved affine placement with the editable
	// scene orientation. Name, paint and size edits retain the source matrix.
	if literal.X != nil || literal.Y != nil {
		transform, _ = node.SceneAffineTransform()
	}
	if change.X != nil {
		transform[2] = *change.X
	}
	if change.Y != nil {
		transform[5] = *change.Y
	}
	if change.X != nil || change.Y != nil {
		if !finite(transform[2]) || !finite(transform[5]) {
			return errors.New("FIG 坐标无效")
		}
		replacement["transform"] = encodeMatrix(transform)
	}
	width, height := node.Width, node.Height
	if change.Width != nil {
		width = *change.Width
	}
	if change.Height != nil {
		height = *change.Height
	}
	if change.Width != nil || change.Height != nil {
		if !finite(width) || !finite(height) || width < 0 || height < 0 {
			return errors.New("FIG 尺寸无效")
		}
		replacement["size"] = map[string]any{"x": width, "y": height}
	}
	if change.Opacity != nil {
		if !finite(*change.Opacity) || *change.Opacity < 0 || *change.Opacity > 1 {
			return errors.New("FIG 透明度无效")
		}
		replacement["opacity"] = *change.Opacity
	}
	if change.Radius != nil {
		if !finite(*change.Radius) || *change.Radius < 0 {
			return errors.New("FIG 圆角参数无效")
		}
		if *change.Radius == 0 && node.savedCenterVectorStroke() && node.CornerSmoothing > 0 &&
			NewStyleResolver(d).CheckSavedVectorSmoothing(ctx, *node) == nil {
			return errors.New("平滑矢量的零半径描边需要重建中心路径")
		}
		replacement["cornerRadius"] = *change.Radius
	}
	independent, smoothing := node.IndependentCorners, node.CornerSmoothing
	radii, authored := node.CornerRadii, node.CornerRadiiSet
	if change.CornerRadii != [4]*float32{} || change.IndependentCorners != nil || change.CornerSmoothing != nil {
		if !node.SupportsRectCorners() && (!node.IsPolygon() || change.CornerRadii != [4]*float32{} || change.IndependentCorners != nil) {
			if change.CornerRadii != [4]*float32{} || change.IndependentCorners != nil || node.Kind != "VECTOR" {
				return errors.New("该 FIG 图层不支持编辑矩形的独立和平滑圆角")
			}
			if err := NewStyleResolver(d).CheckSavedVectorSmoothing(ctx, *node); err != nil {
				return err
			}
		}
		for i, radius := range change.CornerRadii {
			if radius == nil {
				continue
			}
			if !finite(*radius) || *radius < 0 || *radius > 10_000_000 {
				return errors.New("FIG 独立圆角参数无效")
			}
			radii[i], authored[i] = *radius, true
			replacement[cornerRadiusFields[i]] = *radius
			independent = true
		}
		if change.IndependentCorners != nil {
			independent = *change.IndependentCorners
		}
		if independent != node.IndependentCorners {
			replacement["rectangleCornerRadiiIndependent"] = independent
		}
		if change.CornerSmoothing != nil {
			smoothing = *change.CornerSmoothing
			if !finite(smoothing) || smoothing < 0 || smoothing > 1 {
				return errors.New("FIG 圆角平滑度须在 0 到 1 之间")
			}
			replacement["cornerSmoothing"] = smoothing
		}
	}
	count, ratio := node.PointCount, node.StarInnerRadius
	if change.PointCount != nil {
		if !node.IsPolygon() || *change.PointCount < 3 || *change.PointCount > 60 {
			return errors.New("多边形或星形的点数须在 3 和 60 之间")
		}
		count = *change.PointCount
		if count != node.PointCount {
			replacement["count"] = count
		}
	}
	if change.StarInnerRadius != nil {
		if node.Kind != "STAR" || !finite(*change.StarInnerRadius) || *change.StarInnerRadius < 0 || *change.StarInnerRadius > 1 {
			return errors.New("星形的内半径比例须在 0 到 1 之间")
		}
		ratio = *change.StarInnerRadius
		if ratio != node.StarInnerRadius {
			replacement["starInnerScale"] = ratio
		}
	}
	polygonChanged := count != node.PointCount || ratio != node.StarInnerRadius
	switch node.Kind {
	case "FRAME", "INSTANCE", "SECTION", "RECTANGLE", "ROUNDED_RECTANGLE", "SYMBOL", "ELLIPSE", "REGULAR_POLYGON", "STAR":
		if polygonChanged || width != node.Width || height != node.Height || change.Radius != nil && *change.Radius != node.Radius ||
			independent != node.IndependentCorners || smoothing != node.CornerSmoothing || radii != node.CornerRadii {
			outlines, err := d.Geometry(ctx, node.ID, true)
			if err != nil {
				return err
			}
			if len(outlines) != 0 {
				if slices.ContainsFunc(outlines, func(path GeometryPath) bool { return path.Style != 0 }) {
					return errors.New("无法调整含独立区域样式的描边轮廓")
				}
			}
			dashes, err := lookupField(ctx, d.node, d.records[node.recordIndex], "dashPattern")
			if err != nil {
				return err
			}
			if len(outlines) != 0 || node.HasStrokeWidth() && (dashes != nil || node.IndependentStrokeWeights) {
				updated := *node
				updated.Width, updated.Height = width, height
				updated.PointCount, updated.StarInnerRadius = count, ratio
				updated.IndependentCorners, updated.CornerSmoothing = independent, smoothing
				updated.CornerRadii, updated.CornerRadiiSet = radii, authored
				if change.Radius != nil {
					updated.Radius = *change.Radius
				}
				if _, err := d.strokeShape(ctx, updated, false); err != nil {
					return fmt.Errorf("无法调整 FIG 描边轮廓: %w", err)
				}
			}
			if len(outlines) != 0 {
				// 形状参数变化后清除旧轮廓，由 FIG 和原生预览重新构建。
				replacement["strokeGeometry"] = nil
			}
			if d.node.Field("fillGeometry") != nil {
				replacement["fillGeometry"] = nil
			}
		}
	}
	if change.Visible != nil {
		replacement["visible"] = *change.Visible
	}
	var unbound map[string][]byte
	if literal != (GeometryChange{}) && node.hasVariableBindings {
		var fields []string
		for _, edit := range []struct {
			set   bool
			field string
		}{
			{literal.X != nil, "X_POSITION"}, {literal.Y != nil, "Y_POSITION"},
			{literal.Width != nil, "WIDTH"}, {literal.Height != nil, "HEIGHT"},
			{literal.Opacity != nil, "OPACITY"}, {literal.Radius != nil, "CORNER_RADIUS"},
			{literal.Visible != nil, "VISIBLE"},
			{literal.CornerRadii[0] != nil, "RECTANGLE_TOP_LEFT_CORNER_RADIUS"},
			{literal.CornerRadii[1] != nil, "RECTANGLE_TOP_RIGHT_CORNER_RADIUS"},
			{literal.CornerRadii[2] != nil, "RECTANGLE_BOTTOM_RIGHT_CORNER_RADIUS"},
			{literal.CornerRadii[3] != nil, "RECTANGLE_BOTTOM_LEFT_CORNER_RADIUS"},
		} {
			if edit.set {
				fields = append(fields, edit.field)
			}
		}
		var err error
		unbound, err = d.unbindProperties(ctx, node, fields...)
		if err != nil {
			return err
		}
	}
	cornersChanged := independent != node.IndependentCorners || radii != node.CornerRadii || authored != node.CornerRadiiSet || smoothing != node.CornerSmoothing
	affectsOperands := polygonChanged || cornersChanged || len(unbound) != 0 ||
		transform != node.Transform || width != node.Width || height != node.Height ||
		change.Visible != nil && *change.Visible != node.Visible || change.Radius != nil && *change.Radius != node.Radius
	affectsOwnResult := change.Radius != nil && (*change.Radius != node.Radius || len(unbound) != 0)
	if affectsOperands || affectsOwnResult {
		start := d.nodeRef(node.Parent)
		if affectsOwnResult && node.Kind == "BOOLEAN_OPERATION" {
			start = node
		}
		if err := d.checkPlacedBooleanEdits(ctx, start); err != nil {
			return err
		}
	}
	if err := d.patchWithRaw(ctx, node, replacement, unbound); err != nil {
		return err
	}
	if affectsOperands {
		d.invalidateBooleansAbove(node)
	}
	if affectsOwnResult && node.Kind == "BOOLEAN_OPERATION" {
		d.invalidateBoolean(node.ID)
	}
	node.Transform, node.Width, node.Height = transform, width, height
	node.HasSize = node.HasSize || change.Width != nil || change.Height != nil
	if change.Opacity != nil {
		node.Opacity = *change.Opacity
	}
	if change.Radius != nil {
		node.Radius = *change.Radius
	}
	node.PointCount, node.StarInnerRadius = count, ratio
	node.CornerRadii, node.CornerRadiiSet = radii, authored
	node.IndependentCorners, node.CornerSmoothing = independent, smoothing
	if change.Visible != nil {
		node.Visible = *change.Visible
	}
	return nil
}

// Delete 移除原生图层及其子树。图层身份仍在源文件记录中保留。
func (d *Document) Delete(ctx context.Context, id ID) error {
	if !d.routingConnectors && len(d.connectorIDs) != 0 {
		return d.EditWithConnectorRouting(ctx, nil, func(draft *Document) error { return draft.Delete(ctx, id) })
	}
	root := d.nodeRef(id)
	if root == nil || root.Kind == "DOCUMENT" || root.Kind == "CANVAS" || !root.HasParent {
		return errors.New("图层无法从文档中删除")
	}
	if err := d.checkPlacedBooleanEdits(ctx, root); err != nil {
		return err
	}
	ids := []ID{id}
	for i := 0; i < len(ids); i++ {
		ids = append(ids, d.nodeRef(ids[i]).Children...)
	}
	patched := make([][]byte, len(ids))
	for i, child := range ids {
		raw, err := d.encodePatch(ctx, d.nodeRef(child), map[string]any{"phase": "REMOVED"})
		if err != nil {
			return err
		}
		patched[i] = raw
	}
	if parent := d.mutableNode(root.Parent); parent != nil {
		parent.Children = slices.DeleteFunc(parent.Children, func(child ID) bool { return child == id })
		d.invalidateBooleansFrom(parent)
	}
	removed := make(map[ID]bool, len(ids))
	for i, child := range ids {
		d.records[d.nodeRef(child).recordIndex] = patched[i]
		d.removeNode(child)
		delete(d.dirtyBooleans, child)
		delete(d.generatedAppearance, child)
		removed[child] = true
	}
	d.order = slices.DeleteFunc(d.order, func(child ID) bool { return removed[child] })
	d.connectorIDs = slices.DeleteFunc(d.connectorIDs, func(child ID) bool { return removed[child] })
	d.edited = true
	return nil
}

// ReplaceSlot 将已添加的新图层放到旧图层的顺序位置，再移除旧子树。
func (d *Document) ReplaceSlot(ctx context.Context, previous, replacement ID) error {
	if !d.routingConnectors && len(d.connectorIDs) != 0 {
		return d.EditWithConnectorRouting(ctx, nil, func(draft *Document) error {
			return draft.ReplaceSlot(ctx, previous, replacement)
		})
	}
	old, next := d.nodeRef(previous), d.mutableNode(replacement)
	if old == nil || next == nil || old.ID == next.ID || !old.HasParent || !next.HasParent || old.Parent != next.Parent {
		return errors.New("替换图层须位于同一个画布容器")
	}
	parent := d.mutableNode(old.Parent)
	if parent == nil {
		return errors.New("待替换的图层缺少父级")
	}
	index := slices.Index(parent.Children, previous)
	if index < 0 {
		return errors.New("待替换的图层不在父级子项中")
	}
	patched, err := d.encodePatch(ctx, next, map[string]any{"parentIndex": encodeParent(old.Parent, old.Position)})
	if err != nil {
		return err
	}
	if err := d.Delete(ctx, previous); err != nil {
		return err
	}
	d.records[next.recordIndex], next.Position = patched, old.Position
	parent.Children = slices.DeleteFunc(parent.Children, func(id ID) bool { return id == replacement })
	parent.Children = slices.Insert(parent.Children, min(index, len(parent.Children)), replacement)
	return nil
}

// Reparent 把图层追加到新容器，并按原页面坐标保存仿射位置。
func (d *Document) Reparent(ctx context.Context, id, newParent ID) error {
	return d.reparent(ctx, id, newParent, true)
}

// AppendLayerTo 把图层追加到新容器，并保留图层在容器内的局部变换。
func (d *Document) AppendLayerTo(ctx context.Context, id, newParent ID) error {
	return d.reparent(ctx, id, newParent, false)
}

func (d *Document) reparent(ctx context.Context, id, newParent ID, preserveWorld bool) error {
	if !d.routingConnectors && len(d.connectorIDs) != 0 {
		return d.EditWithConnectorRouting(ctx, nil, func(draft *Document) error {
			return draft.reparent(ctx, id, newParent, preserveWorld)
		})
	}
	node, parent := d.mutableNode(id), d.mutableNode(newParent)
	if node == nil || parent == nil || !node.HasParent || node.Kind == "CANVAS" ||
		!layerContainer(parent.Kind) && (preserveWorld || parent.Kind != "SYMBOL" && parent.Kind != "SECTION") ||
		d.Within(id, newParent) {
		return errors.New("图层不能移动到该容器")
	}
	if d.parentDepth(newParent)+d.subtreeDepth(id) > 256 {
		return errors.New("移动后的 FIG 图层嵌套超过 256 层")
	}
	if err := d.checkPlacedBooleanEdits(ctx, d.nodeRef(node.Parent), parent); err != nil {
		return err
	}
	local := node.Transform
	position := nextPosition(d, parent)
	values := map[string]any{"parentIndex": encodeParent(newParent, position)}
	if preserveWorld {
		world := d.worldTransform(id)
		inverse, ok := inverseTransform(d.worldTransform(newParent))
		if !ok {
			return errors.New("目标容器没有有效的坐标变换")
		}
		local = multiplyTransform(inverse, world)
		values["transform"] = encodeMatrix(local)
		if node.Kind == "CONNECTOR" && node.Parent != newParent {
			if err := d.rebaseConnectorControls(ctx, node, newParent, values); err != nil {
				return err
			}
		}
	}
	if err := d.patchFields(ctx, node, values); err != nil {
		return err
	}
	if previous := d.mutableNode(node.Parent); previous != nil {
		previous.Children = slices.DeleteFunc(previous.Children, func(child ID) bool { return child == id })
		d.invalidateBooleansFrom(previous)
	}
	node.Parent, node.Position, node.Transform = newParent, position, local
	parent.Children = append(parent.Children, id)
	d.invalidateBooleansFrom(parent)
	return nil
}

func (d *Document) patchFields(ctx context.Context, node *Node, updates map[string]any) error {
	if len(updates) == 0 {
		return nil
	}
	patched, err := d.encodePatch(ctx, node, updates)
	if err != nil {
		return err
	}
	d.records[node.recordIndex] = patched
	d.edited = true
	if value, specified := updates["variableModeBySetMap"]; specified {
		node.hasVariableModes = value != nil
	}
	for _, key := range consumptionFields {
		if updates[key] != nil {
			node.hasVariableBindings = true
		}
	}
	return nil
}

func (d *Document) encodePatch(ctx context.Context, node *Node, updates map[string]any, raw ...map[string][]byte) ([]byte, error) {
	encoded := make(map[string][]byte, len(updates))
	if len(raw) > 0 {
		maps.Copy(encoded, raw[0])
	}
	for name, value := range updates {
		field := d.node.Field(name)
		if field == nil {
			return nil, fmt.Errorf("文件 schema 不支持修改字段 %q", name)
		}
		if value == nil {
			encoded[name] = nil
			continue
		}
		data, err := field.EncodeValue(ctx, value)
		if err != nil {
			return nil, err
		}
		encoded[name] = data
	}
	return d.node.Rewrite(ctx, d.records[node.recordIndex], encoded)
}

func (d *Document) parentDepth(id ID) int {
	depth := 0
	for node := d.nodeRef(id); node != nil; node = d.nodeRef(node.Parent) {
		depth++
		if !node.HasParent {
			break
		}
	}
	return depth
}

func (d *Document) subtreeDepth(id ID) int {
	var maxDepth int
	var visit func(ID, int)
	visit = func(id ID, depth int) {
		maxDepth = max(maxDepth, depth)
		for _, child := range d.nodeRef(id).Children {
			visit(child, depth+1)
		}
	}
	visit(id, 1)
	return maxDepth
}

func (d *Document) worldTransform(id ID) [6]float32 {
	transform := [6]float32{1, 0, 0, 0, 1, 0}
	for node := d.nodeRef(id); node != nil; node = d.nodeRef(node.Parent) {
		transform = multiplyTransform(node.Transform, transform)
		if !node.HasParent {
			break
		}
	}
	return transform
}

// WorldTransform 返回指定图层在页面坐标中的仿射变换。
func (d *Document) WorldTransform(id ID) ([6]float32, bool) {
	if d.nodeRef(id) == nil {
		return [6]float32{}, false
	}
	return d.worldTransform(id), true
}

func multiplyTransform(a, b [6]float32) [6]float32 {
	return [6]float32{
		a[0]*b[0] + a[1]*b[3], a[0]*b[1] + a[1]*b[4], a[0]*b[2] + a[1]*b[5] + a[2],
		a[3]*b[0] + a[4]*b[3], a[3]*b[1] + a[4]*b[4], a[3]*b[2] + a[4]*b[5] + a[5],
	}
}

func inverseTransform(m [6]float32) ([6]float32, bool) {
	determinant := m[0]*m[4] - m[1]*m[3]
	if determinant == 0 || !finite(determinant) {
		return [6]float32{}, false
	}
	inverse := [6]float32{
		m[4] / determinant, -m[1] / determinant, (m[1]*m[5] - m[4]*m[2]) / determinant,
		-m[3] / determinant, m[0] / determinant, (m[3]*m[2] - m[0]*m[5]) / determinant,
	}
	for _, value := range inverse {
		if !finite(value) {
			return [6]float32{}, false
		}
	}
	return inverse, true
}
