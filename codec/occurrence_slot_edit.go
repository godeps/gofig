package codec

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"

	"github.com/godeps/gofig/codec/kiwi"
)

// EditDefaultSlotChild 删除默认插槽的直接子层，或按同一父级的移入请求取得内容所有权。
// 返回原生插槽路径及保留子层的新路径。同一父级的移入保持原兄弟顺序。
func (d *Document) EditDefaultSlotChild(ctx context.Context, path, sameParent string) (slotPath, keptPath string, err error) {
	child, err := d.occurrenceLayoutTarget(ctx, path)
	if err != nil {
		return "", "", err
	}
	slot, owner := child.parent, child.root()
	if slot.parent != owner || slot.node.Kind != "FRAME" || slot.Scale != 1 || child.Scale != 1 {
		return "", "", errors.New("此实例子层不在可编辑的默认插槽中")
	}
	if sameParent != "" && sameParent != slot.Path {
		return "", "", errors.New("实例子层只能移入自己的插槽")
	}
	property, err := d.defaultSlotProperty(ctx, owner, slot)
	if err != nil {
		return "", "", err
	}
	if sameParent == "" {
		slot.children = slices.DeleteFunc(slot.children, func(node *occurrenceLayoutNode) bool { return node == child })
	}
	caches := make(map[string]*occurrenceLayoutNode)
	if err := d.reflowOccurrenceStack(ctx, slot, caches); err != nil {
		return "", "", err
	}
	paths := make(map[string]*occurrenceLayoutNode)
	err = d.Edit(func(draft *Document) error {
		err := draft.writeDefaultSlot(ctx, owner, slot, property, caches, paths)
		if err != nil {
			return err
		}
		for _, copy := range paths {
			caches[copy.Path] = copy
		}
		return draft.checkOccurrenceLayoutEdit(ctx, owner, slot, caches)
	})
	if err != nil {
		return "", "", err
	}
	if moved := paths[path]; moved != nil {
		return slot.Path, moved.Path, nil
	}
	return slot.Path, "", nil
}

func (d *Document) defaultSlotProperty(ctx context.Context, owner, slot *occurrenceLayoutNode) (ID, error) {
	property, value, err := d.slotProperty(ctx, owner, slot)
	if err != nil {
		return ID{}, err
	}
	if value.Assigned || value.SlotContent != nil {
		return ID{}, errors.New("该插槽已有放置赋值")
	}
	return property, nil
}

func (d *Document) slotProperty(ctx context.Context, owner, slot *occurrenceLayoutNode) (ID, ComponentPropertyValue, error) {
	refs, err := d.componentReferences(ctx, slot.node.ID)
	if err != nil {
		return ID{}, ComponentPropertyValue{}, err
	}
	if len(refs) != 1 || refs[0].Field != "SLOT_CONTENT_ID" {
		return ID{}, ComponentPropertyValue{}, errors.New("实例子层的父级不是绑定插槽")
	}
	bindings, err := d.InstancePropertyBindings(ctx, owner.node.ID, owner.Definition, nil)
	if err != nil {
		return ID{}, ComponentPropertyValue{}, err
	}
	property := refs[0].ID
	value := bindings[property]
	if !value.Slot {
		return ID{}, ComponentPropertyValue{}, errors.New("实例缺少插槽属性")
	}
	return property, value, nil
}

func (d *Document) writeDefaultSlot(
	ctx context.Context,
	owner, slot *occurrenceLayoutNode,
	property ID,
	caches, copies map[string]*occurrenceLayoutNode,
) error {
	internal := slices.IndexFunc(d.pages, func(id ID) bool { return d.nodeRef(id).Internal })
	if internal < 0 {
		return errors.New("文档缺少保存插槽内容的内部画布")
	}
	if len(d.records) >= kiwi.MaxNodeRecords {
		return kiwi.ErrLimit
	}
	id, err := d.allocateID()
	if err != nil {
		return err
	}
	backing := Node{ID: id, Name: slot.node.Name, Kind: "FRAME", Visible: true,
		Parent: d.pages[internal], HasParent: true, Position: "!", IsSlotContent: true,
		Width: slot.node.Width, Height: slot.node.Height, HasSize: true,
		Transform: [6]float32{1, 0, 0, 0, 1, 0}}
	fields := rootFields(backing)
	fields["parentIndex"] = encodeParent(backing.Parent, backing.Position)
	fields["isSlotContent"] = true
	fields["size"] = map[string]any{"x": backing.Width, "y": backing.Height}
	fields["transform"] = encodeMatrix(backing.Transform)
	if err := d.appendNode(ctx, &backing, fields); err != nil {
		return err
	}
	d.hasSlotStorage = true
	for _, child := range slot.children {
		if err := d.copyDefaultSlotLayer(ctx, &backing, child, slot.Path, copies); err != nil {
			return err
		}
	}
	for source := range copies {
		delete(caches, source)
	}
	if err := d.writeOccurrenceLayoutCaches(ctx, owner, caches); err != nil {
		return err
	}
	placement := d.nodeRef(owner.node.ID)
	raw, err := d.addSlotAssignment(ctx, d.records[placement.recordIndex], property, id)
	if err != nil {
		return err
	}
	d.records[placement.recordIndex] = raw
	return nil
}

func (d *Document) copyDefaultSlotLayer(
	ctx context.Context,
	parent *Node,
	copyOf *occurrenceLayoutNode,
	prefix string,
	copies map[string]*occurrenceLayoutNode,
) error {
	node := copyOf.node
	if layoutEditProtected(&node) || copyOf.Definition != (ID{}) || node.Kind == "CONNECTOR" {
		return fmt.Errorf("默认插槽子层 %s 不能独立复制", copyOf.Path)
	}
	for _, edit := range copyOf.Edits {
		other := edit
		other.Path, other.Size, other.Transform, other.derivedRecord = nil, nil, nil, false
		other.origin, other.placementUnits = occurrenceOrigin{}, 0
		if edit.IsDerivedRecord() {
			for stroke, paths := range [][]GeometryPath{edit.FillGeometry, edit.StrokeGeometry} {
				if len(paths) == 0 {
					continue
				}
				source, err := d.Geometry(ctx, node.ID, stroke == 1)
				if err != nil {
					return err
				}
				if !reflect.DeepEqual(source, paths) {
					return fmt.Errorf("默认插槽子层 %s 的放置轮廓与源记录不同", copyOf.Path)
				}
			}
			other.FillGeometry, other.StrokeGeometry = nil, nil
		}
		// 直接复制源记录只保留源属性。存在放置覆盖时需要专门的复制语义。
		if !reflect.ValueOf(other).IsZero() {
			return fmt.Errorf("默认插槽子层 %s 含无法复制的放置覆盖", copyOf.Path)
		}
	}
	refs, err := d.componentReferences(ctx, node.ID)
	if err != nil {
		return err
	}
	if len(refs) != 0 || len(d.records) >= kiwi.MaxNodeRecords {
		return fmt.Errorf("默认插槽子层 %s 含组件引用或超过记录限制", copyOf.Path)
	}
	id, err := d.allocateID()
	if err != nil {
		return err
	}
	position := nextPosition(d, parent)
	fields := map[string]any{
		"guid": encodeID(id), "parentIndex": encodeParent(parent.ID, position),
		"size":      map[string]any{"x": node.Width, "y": node.Height},
		"transform": encodeMatrix(node.Transform),
	}
	if node.OverrideKey != nil {
		fields["overrideKey"] = nil
	}
	raw, err := d.encodePatch(ctx, d.nodeRef(node.ID), fields)
	if err != nil {
		return err
	}
	layer := node
	layer.ID, layer.Parent, layer.Position, layer.OverrideKey = id, parent.ID, position, nil
	layer.Children = nil
	d.storeCreatedNode(&layer, raw)
	parent.Children = append(parent.Children, id)
	copies[copyOf.Path] = &occurrenceLayoutNode{
		InstanceOccurrence: InstanceOccurrence{Path: prefix + "/" + id.String()}, node: layer,
	}
	for _, child := range copyOf.children {
		if err := d.copyDefaultSlotLayer(ctx, &layer, child, prefix, copies); err != nil {
			return err
		}
	}
	return nil
}

func (d *Document) addSlotAssignment(ctx context.Context, original []byte, property, content ID) ([]byte, error) {
	field := d.node.Field("componentPropAssignments")
	if field == nil {
		return nil, errors.New("文件 schema 不支持插槽赋值")
	}
	previous, err := lookupField(ctx, d.node, original, field.Name)
	if err != nil {
		return nil, err
	}
	rows := make([][]byte, 0, 1)
	appendRow := func(_ *kiwi.Definition, raw []byte) error {
		rows = append(rows, raw)
		return nil
	}
	if previous != nil {
		if err := field.VisitRecords(ctx, previous, appendRow); err != nil {
			return nil, err
		}
	}
	addition, err := field.EncodeValue(ctx, []any{map[string]any{
		"defID": encodeID(property),
		"varValue": map[string]any{
			"dataType": "SLOT_CONTENT_ID", "resolvedDataType": "SLOT_CONTENT_ID",
			"value": map[string]any{"slotContentIdValue": map[string]any{"guid": encodeID(content)}},
		},
	}})
	if err != nil {
		return nil, err
	}
	if err := field.VisitRecords(ctx, addition, appendRow); err != nil {
		return nil, err
	}
	next, err := field.EncodeRecords(rows)
	if err != nil {
		return nil, err
	}
	return d.node.Rewrite(ctx, original, map[string][]byte{field.Name: next})
}

// EditClaimedSlot 在已由本次操作取得所有权的内容框中编辑真实图层并重排实例。
// 调用方负责确认内容框由当前会话取得，避免编辑导入文件里来源不明的插槽赋值。
func (d *Document) EditClaimedSlot(ctx context.Context, path string, edit func(*Document, ID, *Node) error) error {
	slot, err := d.occurrenceLayoutTarget(ctx, path)
	if err != nil {
		return err
	}
	owner := slot.root()
	if slot.parent != owner || slot.node.Kind != "FRAME" || slot.Scale != 1 {
		return errors.New("实例图层不是外层放置的可编辑插槽")
	}
	property, value, err := d.slotProperty(ctx, owner, slot)
	if err != nil {
		return err
	}
	if !value.Assigned || value.SlotContent == nil {
		return fmt.Errorf("插槽属性 %s 缺少独占内容框", property)
	}
	backing := d.nodeRef(*value.SlotContent)
	if backing == nil || !backing.IsSlotContent || d.nodeRef(backing.Parent) == nil || !d.nodeRef(backing.Parent).Internal {
		return errors.New("实例插槽没有有效的内部内容框")
	}
	return d.Edit(func(draft *Document) error {
		id := backing.ID
		before := slot.node
		if err := edit(draft, id, &slot.node); err != nil {
			return err
		}
		fields, err := occurrenceLayoutClaims(before, slot.node)
		if err != nil {
			return err
		}
		return draft.reflowClaimedSlot(ctx, id, owner, slot, fields)
	})
}

func (d *Document) reflowClaimedSlot(
	ctx context.Context,
	backingID ID,
	owner, slot *occurrenceLayoutNode,
	fields map[string]any,
) error {
	backing := d.mutableNode(backingID)
	slot.children = make([]*occurrenceLayoutNode, 0, len(backing.Children))
	for _, id := range backing.Children {
		layer := d.nodeRef(id)
		path := slot.Path + "/" + id.String()
		child := &occurrenceLayoutNode{InstanceOccurrence: InstanceOccurrence{
			Layer: *layer, Path: path, Scale: 1,
		}, node: *layer, parent: slot}
		if layer.Kind == "INSTANCE" {
			child.Definition = layer.MainSymbol
		}
		slot.children = append(slot.children, child)
	}
	caches := make(map[string]*occurrenceLayoutNode)
	if err := d.reflowOccurrenceStack(ctx, slot, caches); err != nil {
		return err
	}
	if err := d.setGeometry(ctx, backing,
		GeometryChange{Width: &slot.node.Width, Height: &slot.node.Height}, GeometryChange{}); err != nil {
		return err
	}
	for _, child := range slot.children {
		before, after := child.Layer, child.node
		if before.Transform != after.Transform || before.Width != after.Width || before.Height != after.Height {
			change := GeometryChange{X: &after.Transform[2], Y: &after.Transform[5], Width: &after.Width, Height: &after.Height}
			if err := d.setGeometry(ctx, d.mutableNode(after.ID), change, GeometryChange{}); err != nil {
				return err
			}
		}
		delete(caches, child.Path)
	}
	var err error
	if len(fields) == 0 {
		err = d.writeOccurrenceLayoutCaches(ctx, owner, caches)
	} else {
		err = d.writeOccurrenceLayout(ctx, owner, slot, fields, caches)
	}
	if err != nil {
		return err
	}
	for _, child := range slot.children {
		caches[child.Path] = child
	}
	return d.checkOccurrenceLayoutEdit(ctx, owner, slot, caches)
}
