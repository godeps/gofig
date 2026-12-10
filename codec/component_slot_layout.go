package codec

import (
	"context"
	"fmt"
	"reflect"
	"slices"
)

// 插槽替换后的子树可能使父容器和兄弟节点重排。先收集放置而非改写源节点，
// 再用与常规图层相同的布局引擎按实际子项求值，最后以请求的绘制顺序访问。
type slotPlacement struct {
	layer    InstanceOccurrence
	children []*slotPlacement
}

func (w *occurrenceWalk) walkSlotLayout(ctx context.Context, source Node, visitor func(InstanceOccurrence, func() error) error) error {
	var root, parent *slotPlacement
	paintOrder := w.paintOrder
	w.paintOrder = false
	drawing := w.drawing
	visible := true
	if drawing != nil {
		w.drawing = func() bool { return visible && drawing() }
	}
	w.visit = func(layer InstanceOccurrence, children func() error) error {
		current := &slotPlacement{layer: layer}
		previous := parent
		if parent == nil {
			root = current
		} else {
			current.layer.SlotComponent = current.layer.SlotComponent || parent.layer.SlotComponent
			parent.children = append(parent.children, current)
		}
		parent = current
		previousVisible := visible
		visible = visible && layer.Layer.Visible && !layer.Layer.Internal && layer.Layer.Opacity > 0
		err := children()
		visible = previousVisible
		parent = previous
		return err
	}
	if err := w.layer(ctx, source, source.ID.String(), nil, 0, occurrenceFlowMove{}); err != nil {
		return err
	}
	if _, err := root.reflow(ctx, w.document); err != nil {
		return err
	}
	return root.walk(paintOrder, visitor)
}

func (p *slotPlacement) reflow(ctx context.Context, doc *Document) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	changed := p.layer.slotLayout
	for _, child := range p.children {
		dirty, err := child.reflow(ctx, doc)
		if err != nil {
			return false, err
		}
		changed = changed || dirty
	}
	node := &p.layer.Layer
	if !changed || !node.autoLayout() || len(p.children) == 0 {
		return changed, nil
	}
	children := make([]Node, 0, len(p.children))
	for _, child := range p.children {
		children = append(children, child.layer.Layer)
	}
	// FIG 存储了置换实例与插槽框的最终尺寸；求解使用这两个固定轴并重新放置流内子层。
	_, placements, err := doc.MeasureStack(ctx, *node, children, [2]bool{true, true})
	if err != nil {
		return false, fmt.Errorf("实例插槽 %s 自动布局: %w", p.layer.Path, err)
	}
	for _, child := range p.children {
		n := &child.layer.Layer
		if xy, ok := placements[n.ID]; ok {
			before := *n
			n.Transform[2], n.Transform[5], n.Width, n.Height = xy.X, xy.Y, xy.Width, xy.Height
			child.layer.scaleVectorOutlines(before)
		}
	}
	return true, nil
}

func (p *slotPlacement) walk(paintOrder bool, visit func(InstanceOccurrence, func() error) error) error {
	return visit(p.layer, func() error {
		order := slices.All(p.children)
		if paintOrder && p.layer.Layer.Stack.ReversesPaintOrder() &&
			!slices.ContainsFunc(p.children, func(child *slotPlacement) bool { return child.layer.Layer.IsMask }) {
			order = slices.Backward(p.children)
		}
		for _, child := range order {
			if err := child.walk(paintOrder, visit); err != nil {
				return err
			}
		}
		return nil
	})
}

// 已切换变体或从外层插槽复制出的实例可能保留旧框的几何缓存。
// 同时核对活动赋值、原框身份和路径所属组件，避免给另一处同名图层应用缓存。
func (r *instancePathResolver) slotCachePath(ctx context.Context, geometry InstanceGeometry, edit InstanceEdit, missing missingInstanceSegment) (bool, error) {
	d := r.document
	if !d.hasSlotStorage || !edit.IsDerivedRecord() || missing.index != 0 || missing.scope == nil || len(edit.Path) == 0 {
		return false, nil
	}
	cache := edit
	cache.Path, cache.Size, cache.FillGeometry, cache.StrokeGeometry, cache.Transform, cache.derivedRecord = nil, nil, nil, nil, nil, false
	if !reflect.ValueOf(cache).IsZero() {
		return false, nil
	}
	owner, original := d.nodeRef(geometry.Owner), d.nodeRef(missing.id)
	if owner == nil || original == nil || original.Kind != "FRAME" {
		return false, nil
	}
	refs, err := d.componentReferences(ctx, original.ID)
	if err != nil {
		return false, err
	}
	if !slices.ContainsFunc(refs, func(ref ComponentPropertyReference) bool { return ref.Field == "SLOT_CONTENT_ID" }) {
		return false, nil
	}
	values, err := r.definitions.InstancePropertyBindings(ctx, owner.ID, geometry.Definition, nil)
	if err != nil {
		return false, err
	}
	hasContent := false
	for _, value := range values {
		if value.SlotContent != nil {
			hasContent = true
			break
		}
	}
	if !hasContent {
		return false, nil
	}
	if len(edit.Path) == 1 {
		previous := d.nodeRef(original.Parent)
		active := d.nodeRef(geometry.Definition)
		return previous != nil && active != nil && active.HasParent && previous.Kind == "SYMBOL" && previous.ID != active.ID && previous.Parent == active.Parent && d.nodeRef(active.Parent) != nil && d.nodeRef(active.Parent).ComponentSet, nil
	}
	if len(edit.Path) != 3 || edit.Path[1] != owner.ID || !d.Within(geometry.Definition, edit.Path[2]) {
		return false, nil
	}
	parent := d.nodeRef(owner.Parent)
	if parent == nil || !parent.IsSlotContent {
		return false, nil
	}
	targets, err := d.componentReferences(ctx, edit.Path[2])
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(targets, func(ref ComponentPropertyReference) bool {
		return ref.Field == "SLOT_CONTENT_ID" && values[ref.ID].SlotContent != nil
	}), nil
}
