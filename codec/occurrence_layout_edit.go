package codec

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/godeps/gofig/codec/kiwi"
)

type occurrenceLayoutNode struct {
	InstanceOccurrence
	parent   *occurrenceLayoutNode
	children []*occurrenceLayoutNode
	node     Node
}

func (d *Document) occurrenceLayoutTarget(ctx context.Context, path string) (*occurrenceLayoutNode, error) {
	owner, relative, ok := strings.Cut(path, "/")
	id, err := ParseID(owner)
	if !ok || err != nil || relative == "" || len(path) > 8192 {
		return nil, errors.New("实例子层路径无效")
	}
	for layer := d.nodeRef(id); layer != nil; layer = d.nodeRef(layer.Parent) {
		if layoutEditProtected(layer) {
			return nil, errors.New("实例放置或其父级不可编辑")
		}
		if !layer.HasParent {
			break
		}
	}
	var target, parent *occurrenceLayoutNode
	placement, _ := d.Node(id)
	err = d.walkInstance(ctx, placement, func(o InstanceOccurrence, children func() error) error {
		current := &occurrenceLayoutNode{InstanceOccurrence: o, node: o.Layer, parent: parent}
		if parent != nil {
			parent.children = append(parent.children, current)
		}
		if o.Path == path {
			target = current
		}
		parent = current
		err := children()
		parent = current.parent
		return err
	}, occurrenceWalkOptions{savedLayout: true})
	if err != nil {
		return nil, err
	}
	if target == nil || target.parent == nil {
		return nil, fmt.Errorf("找不到实例子层 %s", path)
	}
	for current := target; current != nil; current = current.parent {
		if layoutEditProtected(&current.node) {
			return nil, errors.New("实例子层或其父级不可编辑")
		}
	}
	return target, nil
}

func layoutEditProtected(node *Node) bool {
	return node.Internal || node.Locked || node.IsMask || node.Kind == "BOOLEAN_OPERATION" || node.IsFittedGroup()
}

func (n *occurrenceLayoutNode) root() *occurrenceLayoutNode {
	for n.parent != nil {
		n = n.parent
	}
	return n
}

func (n *occurrenceLayoutNode) layoutGeometry() map[string]*occurrenceLayoutNode {
	nodes := make(map[string]*occurrenceLayoutNode)
	var collect func(*occurrenceLayoutNode)
	collect = func(current *occurrenceLayoutNode) {
		nodes[current.Path] = current
		for _, child := range current.children {
			collect(child)
		}
	}
	collect(n)
	return nodes
}

func (d *Document) reflowOccurrenceInlineText(
	ctx context.Context,
	target *occurrenceLayoutNode,
	measured Node,
	caches map[string]*occurrenceLayoutNode,
) error {
	if !isTranslation(target.node.Transform) {
		return errors.New("实例 Markdown 无法重排带变换的文字")
	}
	target.node.Width, target.node.Height = measured.Width, measured.Height
	caches[target.Path] = target
	if err := d.reflowOccurrenceStack(ctx, target.parent, caches); err != nil {
		return err
	}
	for _, current := range caches {
		if current.Scale != 1 || current.slotLayout {
			return fmt.Errorf("实例子层 %s 的布局需要插槽或缩放专用写回", current.Path)
		}
	}
	return nil
}

// EditOccurrenceLayout 保存实例子层的布局声明和重排几何，仅修改外层实例的记录。
func (d *Document) EditOccurrenceLayout(
	ctx context.Context,
	path string,
	change func(node, parent Node) (Node, error),
) (Node, error) {
	target, err := d.occurrenceLayoutTarget(ctx, path)
	if err != nil {
		return Node{}, err
	}
	next, err := change(target.node, target.parent.node)
	if err != nil {
		return Node{}, err
	}
	// 插槽的真实子层属于赋值记录，不可用组件路径声明覆盖这些子层。
	if target.Scale != 1 || target.slotLayout {
		return Node{}, errors.New("该实例子层的布局需要插槽或缩放专用写回")
	}
	fields, err := occurrenceLayoutClaims(target.node, next)
	if err != nil || len(fields) == 0 {
		return target.node, err
	}
	containerChanged := !target.node.Stack.Equal(next.Stack)
	childChanged := target.node.LayoutGrow != next.LayoutGrow || target.node.LayoutAlign != next.LayoutAlign
	target.node = next
	caches := make(map[string]*occurrenceLayoutNode)
	if containerChanged {
		if err := d.reflowOccurrenceStack(ctx, target, caches); err != nil {
			return Node{}, err
		}
	}
	if childChanged && target.parent.node.autoLayout() && !next.LayoutAbsolute {
		if err := d.reflowOccurrenceStack(ctx, target.parent, caches); err != nil {
			return Node{}, err
		}
	}
	err = d.Edit(func(draft *Document) error {
		owner := target.root()
		if err := draft.writeOccurrenceLayout(ctx, owner, target, fields, caches); err != nil {
			return err
		}
		return draft.checkOccurrenceLayoutEdit(ctx, owner, target, caches)
	})
	return target.node, err
}

func occurrenceLayoutClaims(before, next Node) (map[string]any, error) {
	if before.Stack.Direction != next.Stack.Direction || before.Stack.Flow != next.Stack.Flow ||
		before.LayoutAbsolute != next.LayoutAbsolute || before.TextFormat != next.TextFormat {
		return nil, errors.New("该实例布局变更无法可靠保存")
	}
	fields := make(map[string]any)
	for _, field := range []struct {
		name string
		from string
		to   string
	}{
		{"stackPrimaryAlignItems", before.Stack.Justify, next.Stack.Justify},
		{"stackCounterAlignItems", before.Stack.Align, next.Stack.Align},
		{"stackCounterAlignContent", before.Stack.AlignContent, next.Stack.AlignContent},
		{"stackPrimarySizing", before.Stack.PrimarySize, next.Stack.PrimarySize},
		{"stackCounterSizing", before.Stack.CounterSize, next.Stack.CounterSize},
		{"stackChildAlignSelf", before.LayoutAlign, next.LayoutAlign},
	} {
		if field.from != field.to {
			fields[field.name] = field.to
		}
	}
	for _, field := range []struct {
		name string
		from float32
		to   float32
	}{
		{"stackSpacing", before.Stack.Gap, next.Stack.Gap},
		{"stackVerticalPadding", before.Stack.Padding[0], next.Stack.Padding[0]},
		{"stackPaddingRight", before.Stack.Padding[1], next.Stack.Padding[1]},
		{"stackPaddingBottom", before.Stack.Padding[2], next.Stack.Padding[2]},
		{"stackHorizontalPadding", before.Stack.Padding[3], next.Stack.Padding[3]},
		{"stackChildPrimaryGrow", before.LayoutGrow, next.LayoutGrow},
	} {
		if !finite(field.to) || field.to < 0 {
			return nil, errors.New("实例布局距离和扩张比例必须为非负有限值")
		}
		if field.from != field.to {
			fields[field.name] = field.to
		}
	}
	return fields, nil
}

func (d *Document) reflowOccurrenceStack(
	ctx context.Context,
	container *occurrenceLayoutNode,
	caches map[string]*occurrenceLayoutNode,
) error {
	for current := container; current != nil && current.node.autoLayout(); current = current.parent {
		size, err := d.measureOccurrenceStack(ctx, current, caches)
		if err != nil {
			return err
		}
		node := &current.node
		if size == [2]float32{node.Width, node.Height} {
			return nil
		}
		node.Width, node.Height = size[0], size[1]
		caches[current.Path] = current
		if node.LayoutAbsolute {
			break
		}
	}
	return nil
}

func (d *Document) measureOccurrenceStack(
	ctx context.Context,
	current *occurrenceLayoutNode,
	caches map[string]*occurrenceLayoutNode,
) ([2]float32, error) {
	node := current.node
	if node.Stack.Direction != "HORIZONTAL" && node.Stack.Direction != "VERTICAL" ||
		layoutEditProtected(&node) || current.Scale != 1 {
		return [2]float32{}, errors.New("实例布局需要普通横向或纵向容器")
	}
	if err := d.checkOccurrenceFlowInput(ctx, current.InstanceOccurrence); err != nil {
		return [2]float32{}, err
	}
	views := make([]Node, 0, len(current.children))
	for _, child := range current.children {
		if err := d.checkOccurrenceFlowInput(ctx, child.InstanceOccurrence); err != nil {
			return [2]float32{}, err
		}
		views = append(views, child.node)
	}
	var held [2]bool
	if parent := current.parent; parent != nil && parent.node.autoLayout() && !node.LayoutAbsolute {
		row := parent.node.Stack.Direction == "HORIZONTAL"
		held = [2]bool{row && node.LayoutGrow > 0 || !row && node.stretchesIn(&parent.node),
			!row && node.LayoutGrow > 0 || row && node.stretchesIn(&parent.node)}
	}
	// 按有效放置的祖先继承方向，避免从主组件所在页面取值。
	for ancestor := current; ancestor != nil; ancestor = ancestor.parent {
		if flow := ancestor.node.Stack.Flow; flow == "RTL" || flow == "LTR" {
			node.Stack.Flow = flow
			break
		}
	}
	if node.Stack.Flow == "" || node.Stack.Flow == "AUTO" {
		node.Stack.Flow = d.layoutFlow(d.nodeRef(current.root().node.Parent))
	}
	// 与插槽排版一样，场景布局不读取归档的 bordersTakeSpace。
	if node.Stack.unsupportedReflow == "bordersTakeSpace" {
		node.Stack.unsupportedReflow = ""
	}
	size, positions, err := d.MeasureStack(ctx, node, views, held)
	if err != nil {
		return [2]float32{}, err
	}
	for _, child := range current.children {
		next := &child.node
		placement, ok := positions[next.ID]
		if !ok {
			continue
		}
		if err := child.checkOccurrenceLayoutPlacement(placement); err != nil {
			return [2]float32{}, err
		}
		next.Transform[2], next.Transform[5] = placement.X, placement.Y
		next.Width, next.Height = placement.Width, placement.Height
		caches[child.Path] = child
	}
	return [2]float32{size.Width, size.Height}, nil
}

func (d *Document) checkOccurrenceFlowInput(ctx context.Context, current InstanceOccurrence) error {
	node := current.Layer
	sources := []Node{node}
	if current.Definition != (ID{}) {
		definition, _ := d.Node(current.Definition)
		sources = append(sources, definition)
	}
	for _, source := range sources {
		bindings, err := d.PropertyBindings(ctx, source)
		if err != nil {
			return err
		}
		if hasFlowBindings(bindings) {
			return fmt.Errorf("实例子层 %s 的布局由绑定控制", current.Path)
		}
	}
	for _, edit := range current.Edits {
		bindings, err := edit.PropertyVariableEntries()
		if err != nil {
			return err
		}
		if hasFlowBindings(bindings) {
			return fmt.Errorf("实例子层 %s 的布局由放置绑定控制", current.Path)
		}
	}
	return nil
}

func (n *occurrenceLayoutNode) checkOccurrenceLayoutPlacement(placement StackPlacement) error {
	node := n.node
	if placement.X == node.Transform[2] && placement.Y == node.Transform[5] &&
		placement.Width == node.Width && placement.Height == node.Height {
		return nil
	}
	if layoutEditProtected(&node) || !isTranslation(node.Transform) {
		return fmt.Errorf("无法重排实例子层 %s", n.Path)
	}
	if placement.Width == node.Width && placement.Height == node.Height {
		return nil
	}
	if len(n.children) != 0 || len(node.Children) != 0 || n.Definition != (ID{}) || !node.SupportsRectCorners() && node.Kind != "ELLIPSE" ||
		len(n.FillOutline.Paths) > 0 || len(n.StrokeOutline.Paths) > 0 {
		return fmt.Errorf("实例子层 %s 的重排需要重建轮廓或子树", n.Path)
	}
	return nil
}

func (d *Document) writeOccurrenceLayout(
	ctx context.Context,
	owner, target *occurrenceLayoutNode,
	fields map[string]any,
	caches map[string]*occurrenceLayoutNode,
) error {
	id := owner.node.ID
	ref, err := d.instanceGeometryWritePath(ctx, id, strings.TrimPrefix(target.Path, owner.Path+"/"))
	if err != nil {
		return err
	}
	record, err := d.paletteInstanceRecord(ctx, id)
	if err != nil {
		return err
	}
	def := record.array.RecordArrayElement()
	encoded := make(map[string][]byte, len(fields))
	for field, value := range fields {
		encoded[field], err = encodeOccurrenceField(ctx, def, field, value)
		if err != nil {
			return err
		}
	}
	index, exists := record.last[InstancePathKey(ref)]
	var row []byte
	if exists {
		row = record.rows[index]
	}
	row, err = instancePaletteRow(ctx, def, ref, row, nil)
	if err != nil {
		return err
	}
	row, err = def.Rewrite(ctx, row, encoded)
	if err != nil {
		return err
	}
	if exists {
		record.rows[index] = row
	} else {
		if len(record.rows) >= min(paletteLimit, 20_000) {
			return kiwi.ErrLimit
		}
		record.rows = append(record.rows, row)
	}
	raw, err := record.array.EncodeRecords(record.rows)
	if err != nil {
		return err
	}
	symbol, err := record.definition.Rewrite(ctx, record.symbol, map[string][]byte{record.array.Name: raw})
	if err != nil {
		return err
	}
	if err := d.writeOccurrenceLayoutCaches(ctx, owner, caches); err != nil {
		return err
	}
	physical := d.nodeRef(id)
	saved, err := d.node.Rewrite(ctx, d.records[physical.recordIndex], map[string][]byte{"symbolData": symbol})
	if err != nil {
		return err
	}
	d.records[physical.recordIndex], d.edited = saved, true
	return nil
}

func (d *Document) writeOccurrenceLayoutCaches(
	ctx context.Context,
	owner *occurrenceLayoutNode,
	caches map[string]*occurrenceLayoutNode,
) error {
	physical := d.nodeRef(owner.node.ID)
	if _, resized := caches[owner.Path]; resized {
		if err := d.resizeOccurrenceLayoutRoot(ctx, owner); err != nil {
			return err
		}
	}
	if len(caches) == 0 || len(caches) == 1 && caches[owner.Path] != nil {
		return nil
	}
	geometry, err := d.InstanceGeometry(ctx, physical.ID)
	if err != nil {
		return err
	}
	resolved, err := d.ResolveInstanceEdits(ctx, geometry)
	if err != nil {
		return err
	}
	patches := make([]instanceGeometryPatch, 0, len(caches))
	for _, path := range slices.Sorted(maps.Keys(caches)) {
		if path == owner.Path {
			continue
		}
		ref, err := d.resolvedGeometryWritePath(resolved, strings.TrimPrefix(path, owner.Path+"/"))
		if err != nil {
			return err
		}
		n := caches[path].node
		patches = append(patches, instanceGeometryPatch{path: ref, fields: map[string]any{
			"size": map[string]any{"x": n.Width, "y": n.Height}, "transform": encodeMatrix(n.Transform),
		}})
	}
	original, err := d.encodeDerivedInstanceGeometries(ctx, d.records[physical.recordIndex], patches)
	if err != nil {
		return err
	}
	d.records[physical.recordIndex], d.edited = original, true
	return nil
}

func (d *Document) resizeOccurrenceLayoutRoot(ctx context.Context, root *occurrenceLayoutNode) error {
	physical := d.nodeRef(root.node.ID)
	if parent := d.nodeRef(physical.Parent); parent != nil && (parent.IsFittedGroup() ||
		parent.autoLayout() && !physical.LayoutAbsolute) {
		return errors.New("实例布局会重排放置外的父级")
	}
	return d.setGeometry(ctx, d.mutableNode(physical.ID),
		GeometryChange{Width: &root.node.Width, Height: &root.node.Height}, GeometryChange{})
}

func (d *Document) checkOccurrenceLayoutEdit(
	ctx context.Context,
	owner, target *occurrenceLayoutNode,
	caches map[string]*occurrenceLayoutNode,
) error {
	seen := 0
	err := d.walkInstance(ctx, *d.nodeRef(owner.node.ID), func(layer InstanceOccurrence, children func() error) error {
		expected := caches[layer.Path]
		if layer.Path == target.Path {
			expected = target
			f := layer.Layer
			if !f.Stack.Equal(target.node.Stack) || f.LayoutGrow != target.node.LayoutGrow || f.LayoutAlign != target.node.LayoutAlign {
				return fmt.Errorf("实例子层 %s 的布局声明未生效", layer.Path)
			}
		}
		if expected != nil {
			seen++
			n := expected.node
			if layer.Layer.Transform != n.Transform || layer.Layer.Width != n.Width || layer.Layer.Height != n.Height {
				return fmt.Errorf("实例子层 %s 的布局几何未生效", layer.Path)
			}
		}
		return children()
	}, occurrenceWalkOptions{savedLayout: true})
	count := len(caches)
	if caches[target.Path] == nil {
		count++
	}
	if err == nil && seen != count {
		return errors.New("实例布局写回缺少有效路径")
	}
	return err
}
