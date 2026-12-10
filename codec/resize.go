package codec

import (
	"context"
	"errors"
	"fmt"
	"math"

	"github.com/godeps/gofig/codec/kiwi"
)

// Resize 修改源图层尺寸，并在同一事务中保存受影响的自动布局。
// keepRatio 用于单轴编辑，脚本式 resize 则重新捕获已有的锁。
// allowLayout 可限制可重排的祖先容器，空函数表示整个文档均可编辑。
func (d *Document) Resize(ctx context.Context, id ID, change GeometryChange, keepRatio bool, allowLayout func(ID) bool) error {
	return d.resize(ctx, id, change, keepRatio, allowLayout, nil)
}

// ResizeWithTextMeasure 执行脚本式尺寸修改，并在单独修改自动排版文字的宽度时重测高度。
func (d *Document) ResizeWithTextMeasure(ctx context.Context, id ID, change GeometryChange, allowLayout func(ID) bool, measureText func(Node) (float32, error)) error {
	return d.resize(ctx, id, change, false, allowLayout, measureText)
}

func (d *Document) resize(ctx context.Context, id ID, change GeometryChange, keepRatio bool, allowLayout func(ID) bool, measureText func(Node) (float32, error)) error {
	apply := d.Edit
	if !d.routingConnectors && len(d.connectorIDs) != 0 {
		apply = func(edit func(*Document) error) error { return d.EditWithConnectorRouting(ctx, allowLayout, edit) }
	}
	return apply(func(draft *Document) error {
		node := draft.mutableNode(id)
		if node == nil || !node.HasSize || node.Kind == "CANVAS" || node.Kind == "DOCUMENT" {
			return fmt.Errorf("FIG 图层 %s 没有可编辑的尺寸", id)
		}
		if node.Kind == "CONNECTOR" {
			return errors.New("连接线的尺寸由端点与控制点决定")
		}
		for parent := node; parent.HasParent; {
			parent = draft.mutableNode(parent.Parent)
			if parent == nil {
				return fmt.Errorf("FIG 图层 %s 的父级不存在", id)
			}
			if parent.Kind == "INSTANCE" {
				return fmt.Errorf("FIG 实例内部图层 %s 的尺寸由主组件决定", id)
			}
		}
		return draft.resizeDimensions(ctx, node, change, keepRatio, allowLayout, measureText)
	})
}

func (d *Document) resizeDimensions(ctx context.Context, node *Node, change GeometryChange, keepRatio bool, allowLayout func(ID) bool, measureText func(Node) (float32, error)) error {
	if err := node.SizingError(); err != nil {
		return err
	}
	width, height := node.Width, node.Height
	if change.Width != nil {
		width = *change.Width
	}
	if change.Height != nil {
		height = *change.Height
	}
	if !finite(width) || !finite(height) || width < 0 || height < 0 || change.Width == nil && change.Height == nil {
		return errors.New("FIG 尺寸无效")
	}
	fixWidth, fixHeight := change.Width != nil, change.Height != nil
	if keepRatio {
		if fixWidth == fixHeight {
			return errors.New("保持宽高比的 FIG 尺寸编辑需要单个轴")
		}
		if ratio := node.EnforcedAspectRatio(); ratio > 0 {
			if fixWidth {
				height = float32(float64(width) / ratio)
			} else {
				width = float32(float64(height) * ratio)
			}
			fixWidth, fixHeight = true, true
		}
	}
	if node.Kind == "VECTOR" && width == 0 && height == 0 {
		return errors.New("FIG 矢量图层不能同时具有零宽和零高")
	}
	if !keepRatio {
		// 脚本 resize 使用 Figma 的最小尺寸，直线仍能保有零高度。
		width = max(width, 0.0001)
		if node.Kind != "LINE" || height != 0 {
			height = max(height, 0.0001)
		}
		fixWidth, fixHeight = width != node.Width, height != node.Height
	}
	chain := []*Node{node}
	for current := node; current.HasParent; {
		ancestor := d.nodeRef(current.Parent)
		if ancestor == nil || !ancestor.autoLayout() || current.LayoutAbsolute {
			break
		}
		chain = append(chain, ancestor)
		current = ancestor
	}
	before := [2]float32{node.Width, node.Height}
	measureHeight := node.Kind == "TEXT" && before[0] != width && !fixHeight &&
		(node.TextFormat.AutoResize == "WIDTH_AND_HEIGHT" || node.TextFormat.AutoResize == "HEIGHT")
	if measureHeight && measureText == nil {
		return fmt.Errorf("FIG 图层 %s 的宽度变更需要重测自动高度文字", node.ID)
	}
	var parent *Node
	if keepRatio && len(chain) > 1 {
		parent = chain[1]
	}
	if err := d.fixResizedAxes(ctx, node, parent, fixWidth, fixHeight); err != nil {
		return err
	}
	recaptured := !keepRatio && node.TargetAspectRatio != nil && *node.TargetAspectRatio != (AspectRatioTarget{X: width, Y: height})
	if recaptured {
		if err := d.SetTargetAspectRatio(ctx, node.ID, &AspectRatioTarget{X: width, Y: height}); err != nil {
			return err
		}
	}
	literal := change
	if measureHeight {
		input := *node
		input.Width = width
		measured, err := measureText(input)
		if err != nil {
			return err
		}
		height = measured
	}
	change.Width, change.Height = &width, &height
	var explicitBefore *[2]float32
	if node.autoLayout() && node.Kind != "INSTANCE" && before != ([2]float32{width, height}) {
		// 先求出容器最终尺寸，再一次性放置受自由约束的子层。
		explicitBefore = &before
		if err := d.setGeometry(ctx, node, change, literal); err != nil {
			return err
		}
	} else if err := d.resizeGeometry(ctx, node, change, false, literal); err != nil {
		return err
	}
	reflowParent := recaptured && len(chain) > 1 && (node.LayoutGrow > 0 || node.stretchesIn(chain[1]))
	if before == ([2]float32{width, height}) && !keepRatio && !reflowParent {
		return nil
	}
	for i, container := range chain {
		if i > 0 && allowLayout != nil && !allowLayout(container.ID) {
			return errors.New("调整此图层的尺寸会重排选区以外的自动布局，请选择容器")
		}
		previous := [2]float32{container.Width, container.Height}
		if err := d.reflowNode(ctx, container, explicitBefore, nil); err != nil {
			return err
		}
		explicitBefore = nil
		if i > 0 && previous == ([2]float32{container.Width, container.Height}) {
			break
		}
	}
	return nil
}

func (d *Document) fixResizedAxes(ctx context.Context, node, parent *Node, width, height bool) error {
	values := make(map[string]any)
	layout := node.Stack
	if layout.Direction == "HORIZONTAL" || layout.Direction == "VERTICAL" {
		horizontal := layout.Direction == "HORIZONTAL"
		if (horizontal && width || !horizontal && height) && layout.PrimarySize != "FIXED" {
			layout.PrimarySize, values["stackPrimarySizing"] = "FIXED", "FIXED"
		}
		if (horizontal && height || !horizontal && width) && layout.CounterSize != "FIXED" {
			layout.CounterSize, values["stackCounterSizing"] = "FIXED", "FIXED"
		}
	}
	if layout.Direction == "GRID" && height && isHugSize(layout.CounterSize) {
		layout.CounterSize, values["stackCounterSizing"] = "FIXED", "FIXED"
	}
	grow, align := node.LayoutGrow, node.LayoutAlign
	if parent != nil && parent.Stack.Direction != "GRID" {
		row := parent.Stack.Direction == "HORIZONTAL"
		if (row && width || !row && height) && grow > 0 {
			grow, values["stackChildPrimaryGrow"] = 0, float32(0)
		}
		if (row && height || !row && width) && node.stretchesIn(parent) {
			align = "AUTO"
			if parent.Stack.Align == "STRETCH" {
				align = "MIN"
			}
			values["stackChildAlignSelf"] = align
		}
	}
	textSize := node.TextFormat.AutoResize
	if node.Kind == "TEXT" {
		switch {
		case height && (textSize == "HEIGHT" || textSize == "WIDTH_AND_HEIGHT"):
			textSize = "NONE"
		case width && textSize == "WIDTH_AND_HEIGHT":
			textSize = "HEIGHT"
		}
		if textSize != node.TextFormat.AutoResize {
			values["textAutoResize"] = textSize
		}
	}
	if err := d.patchFields(ctx, node, values); err != nil {
		return err
	}
	node.Stack, node.LayoutGrow, node.LayoutAlign, node.TextFormat.AutoResize = layout, grow, align, textSize
	return nil
}

func (d *Document) resizeGeometry(ctx context.Context, node *Node, change GeometryChange, fromLayout bool, literal GeometryChange) error {
	before := [2]float32{node.Width, node.Height}
	if err := d.setGeometry(ctx, node, change, literal); err != nil {
		return err
	}
	after := [2]float32{node.Width, node.Height}
	if before == after {
		return nil
	}
	if node.Kind == "INSTANCE" {
		structure, err := d.InstanceComponentStructure(ctx, node.ID)
		if err != nil || structure.MissingDefinition {
			return err
		}
		definition := d.nodeRef(structure.Definition)
		if definition == nil || definition.Kind != "SYMBOL" || len(d.SceneSourceChildren(*node)) != 0 {
			return fmt.Errorf("调整 FIG 实例 %s 的尺寸需要可解析的主组件", node.ID)
		}
		return d.checkInstanceResize(definition, [2]float32{definition.Width, definition.Height}, after)
	}
	if node.Kind == "VECTOR" || node.Kind == "LINE" {
		if err := d.resizeVectorGeometry(ctx, node, before, after); err != nil {
			return fmt.Errorf("调整矢量图层 %s 的轮廓: %w", node.ID, err)
		}
	}
	return d.resizeChildren(ctx, node, before, after, fromLayout)
}

func (d *Document) resizeChildren(ctx context.Context, node *Node, before, after [2]float32, fromLayout bool) error {
	if before == after {
		return nil
	}
	if !fromLayout && (before[0] <= 0 || before[1] <= 0) {
		return nil
	}
	auto := node.Stack.Direction != "" && node.Stack.Direction != "NONE"
	for _, id := range d.SceneSourceChildren(*node) {
		if err := ctx.Err(); err != nil {
			return err
		}
		child := d.mutableNode(id)
		if !child.HasSize || auto && !child.LayoutAbsolute {
			continue
		}
		placed, err := PlaceSourceChild(*child, before, after, fromLayout)
		if err != nil {
			return err
		}
		var update GeometryChange
		if placed.Transform[2] != child.Transform[2] {
			update.X = &placed.Transform[2]
		}
		if placed.Transform[5] != child.Transform[5] {
			update.Y = &placed.Transform[5]
		}
		if placed.Width != child.Width {
			update.Width = &placed.Width
		}
		if placed.Height != child.Height {
			update.Height = &placed.Height
		}
		if update != (GeometryChange{}) {
			if err := d.resizeGeometry(ctx, child, update, fromLayout, GeometryChange{}); err != nil {
				return err
			}
			if (update.Width != nil || update.Height != nil) && child.autoLayout() {
				if err := d.reflowNode(ctx, child, nil, nil); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// 已保存的实例几何只支持按源约束放置，不会重新计算派生的布局或宽高比。
func (d *Document) checkInstanceResize(parent *Node, before, after [2]float32) error {
	if before == after || !parent.HasSize {
		return nil
	}
	for _, id := range parent.Children {
		child := d.nodeRef(id)
		if !child.HasSize {
			continue
		}
		if parent.autoLayout() && !child.LayoutAbsolute {
			return fmt.Errorf("调整 FIG 实例需要重排组件图层 %s", child.ID)
		}
		placed := ResizeInstanceChild(*child, before, after)
		if child.EnforcedAspectRatio() > 0 {
			authored := resizeSourceChild(*child, before, after, false)
			if authored.Width != placed.Width || authored.Height != placed.Height || authored.Transform != placed.Transform {
				return fmt.Errorf("调整 FIG 实例需要保存组件子层 %s 的派生宽高比几何", child.ID)
			}
		}
		if err := d.checkInstanceResize(child, [2]float32{child.Width, child.Height}, [2]float32{placed.Width, placed.Height}); err != nil {
			return err
		}
	}
	return nil
}

// PlaceSourceChild 将自由约束应用到源图层，供写回及有效布局视图共享。
func PlaceSourceChild(node Node, before, after [2]float32, fromLayout bool) (Node, error) {
	if !node.HasSize || before == after || !fromLayout && (before[0] <= 0 || before[1] <= 0) {
		return node, nil
	}
	if !SupportsResizeConstraint(node.HorizontalConstraint) || !SupportsResizeConstraint(node.VerticalConstraint) {
		return node, fmt.Errorf("图层 %s 的缩放约束未支持", node.ID)
	}
	if err := node.SizingError(); err != nil {
		return node, err
	}
	return resizeSourceChild(node, before, after, fromLayout), nil
}

func resizeSourceChild(node Node, before, after [2]float32, fromLayout bool) Node {
	placed := ResizeInstanceChild(node, before, after)
	if fromLayout {
		placed.Transform[2], placed.Width = layoutResizeAxis(node.Transform[2], node.Width, before[0], after[0], node.HorizontalConstraint)
		placed.Transform[5], placed.Height = layoutResizeAxis(node.Transform[5], node.Height, before[1], after[1], node.VerticalConstraint)
	}
	ratio := node.EnforcedAspectRatio()
	followsWidth := node.HorizontalConstraint == "SCALE" || node.HorizontalConstraint == "STRETCH"
	followsHeight := node.VerticalConstraint == "SCALE" || node.VerticalConstraint == "STRETCH"
	if ratio == 0 || followsWidth == followsHeight {
		return placed
	}
	if !fromLayout {
		if followsWidth {
			placed.Width = max(1, placed.Width)
		} else {
			placed.Height = max(1, placed.Height)
		}
	}
	if followsWidth {
		height := float32(float64(placed.Width) / ratio)
		placed.Transform[5] = anchorResize(placed.Transform[5], placed.Height, height, node.VerticalConstraint)
		placed.Height = height
	} else {
		width := float32(float64(placed.Height) * ratio)
		placed.Transform[2] = anchorResize(placed.Transform[2], placed.Width, width, node.HorizontalConstraint)
		placed.Width = width
	}
	if !fromLayout {
		placed.Transform[2], placed.Transform[5] = roundResize(placed.Transform[2]), roundResize(placed.Transform[5])
		placed.Width, placed.Height = roundResize(placed.Width), roundResize(placed.Height)
	}
	return placed
}

func anchorResize(position, old, size float32, constraint string) float32 {
	switch constraint {
	case "MAX":
		return position + old - size
	case "CENTER":
		return position + (old-size)/2
	default:
		return position
	}
}

func layoutResizeAxis(position, size, before, after float32, constraint string) (float32, float32) {
	delta := roundResize(after) - roundResize(before)
	switch constraint {
	case "MAX":
		return position + delta, size
	case "CENTER":
		return position + roundResize(after/2) - roundResize(before/2), size
	case "STRETCH":
		return position, float32(math.Abs(float64(size + delta)))
	case "SCALE":
		if before > 0 {
			factor := float64(after) / float64(before)
			return float32(math.Floor(float64(position)*factor*128+.5) / 128), float32(float64(size) * factor)
		}
	}
	return position, size
}

func roundResize(value float32) float32 {
	return float32(math.Floor(float64(value) + .5))
}

// GeometryScale 求图层局部轮廓从原始尺寸到放置尺寸的轴比例。
func GeometryScale(before, after [2]float32) [2]float64 {
	scale := [2]float64{1, 1}
	for axis, size := range before {
		if size > 0 {
			scale[axis] = float64(after[axis]) / float64(size)
		}
	}
	return scale
}

func (d *Document) resizeVectorGeometry(ctx context.Context, node *Node, before, after [2]float32) error {
	scale := GeometryScale(before, after)
	updates := make(map[string][]byte)
	err := d.VisitFields(ctx, node.ID, func(field *kiwi.Field, raw []byte) error {
		var result []byte
		var err error
		switch field.Name {
		case "fillGeometry", "strokeGeometry":
			for axis, size := range before {
				if size != after[axis] && (size == 0 || after[axis] == 0) {
					return fmt.Errorf("暂不能跨越零尺寸调整保存的矢量轮廓")
				}
			}
			if scale != ([2]float64{1, 1}) {
				result, err = d.transformGeometryPaths(ctx, field, raw, func(commands []byte) ([]byte, error) { return ScalePath(ctx, commands, scale[0], scale[1]) })
			}
		case "vectorData":
			for axis, size := range before {
				if size > 0 && after[axis] == 0 {
					return fmt.Errorf("暂不能将保存的矢量网络缩到零轴")
				}
			}
			result, err = vectorResizeReference(ctx, field, raw, before)
		}
		if err == nil && result != nil {
			updates[field.Name] = result
		}
		return err
	})
	if err != nil || len(updates) == 0 {
		return err
	}
	patched, err := d.node.Rewrite(ctx, d.records[node.recordIndex], updates)
	if err != nil {
		return err
	}
	d.records[node.recordIndex] = patched
	return nil
}

func (d *Document) transformGeometryPaths(ctx context.Context, field *kiwi.Field, raw []byte, transform func([]byte) ([]byte, error)) ([]byte, error) {
	var records [][]byte
	err := field.VisitRecords(ctx, raw, func(def *kiwi.Definition, record []byte) error {
		if len(records) >= 20_000 {
			return kiwi.ErrLimit
		}
		blob := def.Field("commandsBlob")
		encoded, err := lookupField(ctx, def, record, "commandsBlob")
		if err != nil {
			return err
		}
		if encoded == nil {
			records = append(records, record)
			return nil
		}
		index, err := readScalar[uint32](ctx, blob, encoded)
		if err != nil {
			return err
		}
		commands, found := d.Blob(index)
		if !found || len(d.blobs) >= 1_000_000 {
			return fmt.Errorf("FIG 路径的 Blob 无效或超出预算")
		}
		transformed, err := transform(commands)
		if err != nil {
			return err
		}
		encoded, err = blob.EncodeValue(ctx, uint32(len(d.blobs)))
		if err != nil {
			return err
		}
		patched, err := def.Rewrite(ctx, record, map[string][]byte{"commandsBlob": encoded})
		if err != nil {
			return err
		}
		d.blobs = append(d.blobs, transformed)
		records = append(records, patched)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return field.EncodeRecords(records)
}

// 矢量网络记录的是归一化坐标。旧稿没有参考尺寸时补记原尺寸，保留网络 Blob 和样式。
func vectorResizeReference(ctx context.Context, field *kiwi.Field, raw []byte, before [2]float32) ([]byte, error) {
	def := field.RecordDefinition()
	if def == nil || def.Field("normalizedSize") == nil {
		return nil, fmt.Errorf("FIG 矢量网络缺少参考尺寸字段")
	}
	sizeField := def.Field("normalizedSize")
	encoded, err := lookupField(ctx, def, raw, sizeField.Name)
	if err != nil {
		return nil, err
	}
	var measured Node
	if encoded != nil {
		if err := readSize(ctx, &measured, sizeField, encoded); err != nil {
			return nil, err
		}
	}
	width, height := measured.Width, measured.Height
	if width <= 0 && before[0] > 0 {
		width = before[0]
	}
	if height <= 0 && before[1] > 0 {
		height = before[1]
	}
	if width == measured.Width && height == measured.Height {
		return nil, nil
	}
	encoded, err = sizeField.EncodeValue(ctx, map[string]any{"x": width, "y": height})
	if err != nil {
		return nil, err
	}
	return def.Rewrite(ctx, raw, map[string][]byte{sizeField.Name: encoded})
}
