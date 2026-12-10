package codec

import (
	"context"
	"errors"
	"fmt"
	"iter"
	"math"
	"slices"

	"github.com/godeps/gofig/codec/kiwi"
)

// StackLayout 描述 FIG 容器保存的原生自动布局配置。
type StackLayout struct {
	Direction         string
	PrimarySize       string
	CounterSize       string
	Justify           string
	Align             string
	AlignContent      string
	Gap               float32
	CrossGap          float32
	Padding           [4]float32
	paddingSet        [4]bool
	Wrap              bool
	ReverseZIndex     bool
	Flow              string
	unsupportedReflow string
}

// Equal 比较保存的布局语义。FIG 用 NaN 表示未设置交叉轴间距。
func (layout StackLayout) Equal(other StackLayout) bool {
	if math.IsNaN(float64(layout.CrossGap)) && math.IsNaN(float64(other.CrossGap)) {
		layout.CrossGap, other.CrossGap = 0, 0
	}
	return layout == other
}

// StackLayoutState 保存可暂存的完整布局值，包括继承和重排检查所需的内部状态。
type StackLayoutState struct {
	Direction, PrimarySize, CounterSize string
	Justify, Align, AlignContent, Flow  string
	Gap, CrossGap                       float32
	Padding                             [4]float32
	PaddingSet                          [4]bool
	Wrap, ReverseZIndex                 bool
	UnsupportedReflow                   string
}

// State 返回独立于源图层的布局快照。
func (layout StackLayout) State() StackLayoutState {
	return StackLayoutState{
		Direction: layout.Direction, PrimarySize: layout.PrimarySize, CounterSize: layout.CounterSize,
		Justify: layout.Justify, Align: layout.Align, AlignContent: layout.AlignContent, Flow: layout.Flow,
		Gap: layout.Gap, CrossGap: layout.CrossGap, Padding: layout.Padding, PaddingSet: layout.paddingSet,
		Wrap: layout.Wrap, ReverseZIndex: layout.ReverseZIndex, UnsupportedReflow: layout.unsupportedReflow,
	}
}

// Layout 从暂存值恢复布局及其声明状态。
func (state StackLayoutState) Layout() StackLayout {
	return StackLayout{
		Direction: state.Direction, PrimarySize: state.PrimarySize, CounterSize: state.CounterSize,
		Justify: state.Justify, Align: state.Align, AlignContent: state.AlignContent, Flow: state.Flow,
		Gap: state.Gap, CrossGap: state.CrossGap, Padding: state.Padding, paddingSet: state.PaddingSet,
		Wrap: state.Wrap, ReverseZIndex: state.ReverseZIndex, unsupportedReflow: state.UnsupportedReflow,
	}
}

func (layout StackLayout) primaryAlignment() string {
	// FIG 的两个枚举都表示两端对齐。
	if layout.Justify == "SPACE_EVENLY" {
		return "SPACE_BETWEEN"
	}
	return layout.Justify
}

// MatchesStoredInstanceStack checks whether the active variable lengths are exactly
// the master's recorded lengths in this physical instance's own uniform scale.
func (d *Document) MatchesStoredInstanceStack(ctx context.Context, node Node, active StackLayout) (bool, error) {
	if node.Stack.Equal(active) {
		return true, nil
	}
	if node.Kind != "INSTANCE" || !node.HasSymbol {
		return false, nil
	}
	geometry, err := d.InstanceGeometry(ctx, node.ID)
	if err != nil {
		return false, err
	}
	if geometry.Scale == 1 || geometry.LayoutSnapshot.Version != 1 {
		return false, nil
	}
	entries, err := d.PropertyBindings(ctx, node)
	if err != nil {
		return false, err
	}
	stored := node.Stack
	match := func(field string, original *float32, resolved float32) {
		if *original == resolved {
			return
		}
		binding, err := ParsePropertyBinding(field, entries[field])
		if err == nil && binding.operation == "MULTIPLY" && binding.Scale == float64(geometry.Scale) &&
			sameCachedDistance(*original*geometry.Scale, resolved) {
			*original = resolved
		}
	}
	match("STACK_SPACING", &stored.Gap, active.Gap)
	match("STACK_COUNTER_SPACING", &stored.CrossGap, active.CrossGap)
	for i, field := range [...]string{"STACK_PADDING_TOP", "STACK_PADDING_RIGHT", "STACK_PADDING_BOTTOM", "STACK_PADDING_LEFT"} {
		match(field, &stored.Padding[i], active.Padding[i])
	}
	return stored.Equal(active), nil
}

// ReversesPaintOrder 表示自动布局将保存顺序中的第一项绘制在最上方。
func (layout StackLayout) ReversesPaintOrder() bool {
	return layout.ReverseZIndex && (layout.Direction == "HORIZONTAL" || layout.Direction == "VERTICAL")
}

// ChildrenInPaintOrder 按容器的叠放方向遍历子层，不改变存储或自动布局顺序。
func (n Node) ChildrenInPaintOrder() iter.Seq2[int, ID] {
	if n.Stack.ReversesPaintOrder() {
		return slices.Backward(n.Children)
	}
	return slices.All(n.Children)
}

// ChildrenInPaintOrder 结合子层类型处理已发布画布中的同级蒙版作用范围。
func (d *Document) ChildrenInPaintOrder(n Node) iter.Seq2[int, ID] {
	if n.Stack.ReversesPaintOrder() && slices.ContainsFunc(n.Children, func(id ID) bool {
		child := d.nodeRef(id)
		return child != nil && child.IsMask
	}) {
		return slices.All(n.Children)
	}
	return n.ChildrenInPaintOrder()
}

// HugAxes 返回主轴和交叉轴是否由内容决定尺寸。
func (layout StackLayout) HugAxes() (primary, counter bool) {
	primary = layout.PrimarySize == "" || isHugSize(layout.PrimarySize)
	counter = isHugSize(layout.CounterSize)
	return primary, counter
}

func isHugSize(size string) bool {
	return size == "RESIZE_TO_FIT" || size == "RESIZE_TO_FIT_WITH_IMPLICIT_SIZE"
}

// SetStackLayout 保存容器的原生布局选项。
func (d *Document) SetStackLayout(ctx context.Context, id ID, layout StackLayout, literalFields ...string) error {
	node := d.mutableNode(id)
	if node == nil || node.Kind != "FRAME" {
		return errors.New("自动布局需要一个 FIG Frame")
	}
	layout.unsupportedReflow = node.Stack.unsupportedReflow
	values, err := stackLayoutValues(layout)
	if err != nil {
		return err
	}
	if d.node.Field("stackPrimaryAlignItems") != nil {
		values["stackPrimaryAlignItems"] = values["stackJustify"]
	}
	if d.node.Field("stackCounterAlignItems") != nil {
		values["stackCounterAlignItems"] = nil
	}
	if layout.AlignContent != node.Stack.AlignContent && d.node.Field("stackCounterAlignContent") != nil {
		value := layout.AlignContent
		if value == "" {
			value = "AUTO"
		}
		values["stackCounterAlignContent"] = value
	}
	if layout.ReverseZIndex != node.Stack.ReverseZIndex {
		values["stackReverseZIndex"] = layout.ReverseZIndex
	}
	if d.node.Field("stackWrap") != nil {
		switch {
		case layout.Wrap:
			values["stackWrap"] = "WRAP"
		case node.Stack.Wrap:
			values["stackWrap"] = "NO_WRAP"
		}
	}
	raw, err := d.encodePatch(ctx, node, values)
	if err != nil {
		return err
	}
	if layout.Flow != node.Stack.Flow {
		direction := layout.Flow
		if direction == "" {
			direction = "AUTO"
		}
		plugin, err := d.patchDirection(ctx, raw, "layoutDirection", direction)
		if err != nil {
			return err
		}
		raw, err = d.node.Rewrite(ctx, raw, map[string][]byte{"pluginData": plugin})
		if err != nil {
			return err
		}
	}
	unbound, err := d.unbindProperties(ctx, node, literalFields...)
	if err != nil {
		return err
	}
	if len(unbound) != 0 {
		raw, err = d.node.Rewrite(ctx, raw, unbound)
		if err != nil {
			return err
		}
	}
	affectsOperands := !layout.Equal(node.Stack) || len(unbound) != 0
	if affectsOperands {
		if err := d.checkPlacedBooleanEdits(ctx, d.nodeRef(node.Parent)); err != nil {
			return err
		}
	}
	d.records[node.recordIndex], d.edited = raw, true
	node.Stack = layout
	if affectsOperands {
		d.invalidateBooleansAbove(node)
	}
	return nil
}

// SetStackChildAlign 保存子图层相对父容器交叉轴的独立对齐。
func (d *Document) SetStackChildAlign(ctx context.Context, id ID, alignment string) error {
	node := d.mutableNode(id)
	if node == nil || !node.HasParent {
		return errors.New("自动布局子项不存在")
	}
	if alignment == "INHERIT" {
		alignment = "AUTO"
	}
	if node.LayoutAlign != alignment {
		if err := d.checkPlacedBooleanEdits(ctx, d.nodeRef(node.Parent)); err != nil {
			return err
		}
	}
	if err := d.patchFields(ctx, node, map[string]any{"stackChildAlignSelf": alignment}); err != nil {
		return err
	}
	if node.LayoutAlign != alignment {
		d.invalidateBooleansAbove(node)
	}
	node.LayoutAlign = alignment
	return nil
}

// SetStackChild 保存子项对父级布局的扩张及定位约束。
func (d *Document) SetStackChild(ctx context.Context, id ID, grow *float32, absolute *bool) error {
	node := d.mutableNode(id)
	if node == nil || !node.HasParent {
		return errors.New("自动布局子项不存在")
	}
	values := make(map[string]any)
	if grow != nil {
		if !finite(*grow) || *grow < 0 {
			return errors.New("自动布局扩张比例无效")
		}
		values["stackChildPrimaryGrow"] = *grow
	}
	if absolute != nil {
		position := "AUTO"
		if *absolute {
			position = "ABSOLUTE"
		}
		values["stackPositioning"] = position
	}
	affectsOperands := grow != nil && *grow != node.LayoutGrow || absolute != nil && *absolute != node.LayoutAbsolute
	if affectsOperands {
		if err := d.checkPlacedBooleanEdits(ctx, d.nodeRef(node.Parent)); err != nil {
			return err
		}
	}
	if err := d.patchFields(ctx, node, values); err != nil {
		return err
	}
	if affectsOperands {
		d.invalidateBooleansAbove(node)
	}
	if grow != nil {
		node.LayoutGrow, node.layoutGrowSpecified = *grow, true
	}
	if absolute != nil {
		node.LayoutAbsolute = *absolute
	}
	return nil
}

func stackLayoutValues(layout StackLayout) (map[string]any, error) {
	if layout.Direction != "HORIZONTAL" && layout.Direction != "VERTICAL" {
		return nil, errors.New("自动布局方向无效")
	}
	if !finite(layout.Gap) || layout.Gap < 0 {
		return nil, errors.New("自动布局间隔无效")
	}
	for _, value := range layout.Padding {
		if !finite(value) || value < 0 {
			return nil, errors.New("自动布局内边距无效")
		}
	}
	if layout.PrimarySize == "" {
		layout.PrimarySize = "RESIZE_TO_FIT"
	}
	if layout.CounterSize == "" {
		layout.CounterSize = "FIXED"
	}
	if layout.Justify == "" {
		layout.Justify = "MIN"
	}
	if layout.Align == "" {
		layout.Align = "MIN"
	}
	return map[string]any{
		"stackMode": layout.Direction, "stackPrimarySizing": layout.PrimarySize, "stackCounterSizing": layout.CounterSize,
		"stackJustify": layout.Justify, "stackCounterAlign": layout.Align,
		"stackSpacing": layout.Gap, "stackVerticalPadding": layout.Padding[0], "stackPaddingRight": layout.Padding[1],
		"stackPaddingBottom": layout.Padding[2], "stackHorizontalPadding": layout.Padding[3],
	}, nil
}

func readStack(ctx context.Context, node *Node, fields []kiwi.EncodedField) error {
	var base float32
	var primaryAlign, counterAlign string
	var explicit [4]bool
	for _, item := range fields {
		field, raw := item.Field, item.Data
		var err error
		switch field.Name {
		case "stackMode":
			node.Stack.Direction, err = readEnum(ctx, field, raw)
		case "stackPrimarySizing":
			node.Stack.PrimarySize, err = readEnum(ctx, field, raw)
		case "stackCounterSizing":
			node.Stack.CounterSize, err = readEnum(ctx, field, raw)
		case "stackJustify":
			node.Stack.Justify, err = readEnum(ctx, field, raw)
		case "stackPrimaryAlignItems":
			primaryAlign, err = readEnum(ctx, field, raw)
		case "stackCounterAlign":
			node.Stack.Align, err = readEnum(ctx, field, raw)
		case "stackCounterAlignItems":
			counterAlign, err = readEnum(ctx, field, raw)
		case "stackSpacing":
			node.Stack.Gap, err = readScalar[float32](ctx, field, raw)
		case "stackCounterSpacing":
			node.Stack.CrossGap, err = readScalar[float32](ctx, field, raw)
		case "stackPadding":
			base, err = readScalar[float32](ctx, field, raw)
		case "stackVerticalPadding":
			explicit[0] = true
			node.Stack.Padding[0], err = readScalar[float32](ctx, field, raw)
		case "stackPaddingRight":
			explicit[1] = true
			node.Stack.Padding[1], err = readScalar[float32](ctx, field, raw)
		case "stackPaddingBottom":
			explicit[2] = true
			node.Stack.Padding[2], err = readScalar[float32](ctx, field, raw)
		case "stackHorizontalPadding":
			explicit[3] = true
			node.Stack.Padding[3], err = readScalar[float32](ctx, field, raw)
		case "stackChildPrimaryGrow":
			node.layoutGrowSpecified = true
			node.LayoutGrow, err = readScalar[float32](ctx, field, raw)
		case "stackChildAlignSelf":
			node.LayoutAlign, err = readEnum(ctx, field, raw)
		case "stackReverseZIndex":
			node.Stack.ReverseZIndex, err = readScalar[bool](ctx, field, raw)
		case "stackWrap":
			var wrap string
			wrap, err = readEnum(ctx, field, raw)
			node.Stack.Wrap = wrap == "WRAP"
		case "stackCounterAlignContent":
			node.Stack.AlignContent, err = readEnum(ctx, field, raw)
		// bordersTakeSpace 是归档信息，场景布局只使用独立的 strokesIncludedInLayout。
		case "strokesIncludedInLayout":
			var enabled bool
			enabled, err = readScalar[bool](ctx, field, raw)
			if enabled {
				node.Stack.unsupportedReflow = field.Name
			}
		case "pluginData":
			err = VisitPluginData(ctx, field, raw, func(entry PluginDataEntry) error {
				if entry.PluginID == "open-pencil" && entry.Key == "layoutDirection" {
					node.Stack.Flow = entry.Value
				}
				return nil
			})
		case "stackPositioning":
			var position string
			position, err = readEnum(ctx, field, raw)
			node.LayoutAbsolute = position == "ABSOLUTE"
		}
		if err != nil {
			return fmt.Errorf("读取 FIG 布局字段 %q: %w", field.Name, err)
		}
	}
	if primaryAlign != "" {
		node.Stack.Justify = primaryAlign
	}
	if counterAlign != "" {
		node.Stack.Align = counterAlign
	}
	node.Stack.paddingSet = explicit
	for side := range explicit {
		if !explicit[side] {
			node.Stack.Padding[side] = base
		}
	}
	return nil
}
