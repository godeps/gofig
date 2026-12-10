package codec

import (
	"context"
	"errors"
	"fmt"

	figrender "github.com/godeps/gofig/render"
)

func (n Node) autoLayout() bool {
	return n.Stack.Direction != "" && n.Stack.Direction != "NONE"
}

// Reflow 按原生自动布局配置保存容器尺寸及子图层位置。
func (d *Document) Reflow(ctx context.Context, id ID) error {
	node := d.mutableNode(id)
	if node == nil {
		return fmt.Errorf("FIG 自动布局容器不存在: %s", id)
	}
	if !node.autoLayout() {
		return nil
	}
	return d.EditWithConnectorRouting(ctx, nil, func(draft *Document) error {
		return draft.ReflowInEdit(ctx, id, nil)
	})
}

// ReflowInEdit 重排已有事务中的图层，可用调用方的字体测量补充有效文字尺寸。
func (d *Document) ReflowInEdit(ctx context.Context, id ID, effective func(Node) (Node, error)) error {
	node := d.mutableNode(id)
	if node == nil {
		return fmt.Errorf("FIG 自动布局容器不存在: %s", id)
	}
	return d.reflowNode(ctx, node, nil, effective)
}

func (d *Document) reflowNode(ctx context.Context, node *Node, explicitBefore *[2]float32, effective func(Node) (Node, error)) error {
	var held [2]bool
	if parent := d.nodeRef(node.Parent); node.HasParent && parent != nil && !node.LayoutAbsolute {
		if parent.Stack.Direction == "GRID" {
			held = node.gridFillAxes()
		} else if node.stretchesIn(parent) {
			held[0], held[1] = parent.Stack.Direction == "VERTICAL", parent.Stack.Direction == "HORIZONTAL"
		}
	}
	if node.Stack.Direction == "GRID" {
		held[1] = d.gridHeightHeld(node)
	}
	if effective == nil {
		styles := NewStyleResolver(d)
		effective = func(source Node) (Node, error) {
			if !source.HasPropertyVariables() {
				return source, nil
			}
			resolver, err := styles.Variables(ctx, nil)
			if err != nil {
				return source, err
			}
			entries, err := resolver.Entries(ctx, source)
			if err != nil {
				return source, err
			}
			scope, err := resolver.Scope(ctx, source.ID)
			if err != nil {
				return source, err
			}
			resolved, err := scope.ApplyPropertyVariables(source, entries, func(field string) bool {
				switch field {
				case "WIDTH", "HEIGHT", "VISIBLE",
					"STACK_SPACING", "STACK_COUNTER_SPACING", "STACK_PADDING_TOP", "STACK_PADDING_RIGHT", "STACK_PADDING_BOTTOM", "STACK_PADDING_LEFT",
					"TEXT_DATA", "FONT_FAMILY", "FONT_STYLE", "FONT_SIZE", "LINE_HEIGHT", "LETTER_SPACING":
					return false
				default:
					return true
				}
			})
			if err == nil && source.Kind == "TEXT" && source.TextFormat.AutoResize != "NONE" &&
				(source.Text != resolved.Text || source.FontFamily != resolved.FontFamily || source.FontStyle != resolved.FontStyle || source.FontSize != resolved.FontSize ||
					source.LineHeight != resolved.LineHeight || source.LetterSpacing != resolved.LetterSpacing || source.Width != resolved.Width) {
				return source, fmt.Errorf("FIG 图层 %s 的自动布局需要重测变量文字", source.ID)
			}
			return resolved, err
		}
	}
	return d.reflow(ctx, node, held, explicitBefore, effective)
}

func (d *Document) reflow(ctx context.Context, node *Node, held [2]bool, explicitBefore *[2]float32, effective func(Node) (Node, error)) error {
	children := d.SceneSourceChildren(*node)
	if !node.autoLayout() || node.Kind == "INSTANCE" && len(children) == 0 {
		// 源实例的子层由组件几何和派生记录放置。
		return nil
	}
	container, err := effective(*node)
	if err != nil {
		return err
	}
	views := make([]Node, 0, len(children))
	for _, id := range children {
		child := *d.nodeRef(id)
		if child.LayoutAbsolute {
			continue
		}
		child, err = effective(child)
		if err != nil {
			return err
		}
		views = append(views, child)
	}
	size, placements, err := d.MeasureStack(ctx, container, views, held)
	if err != nil {
		return err
	}
	change := GeometryChange{Width: &size.Width, Height: &size.Height}
	if explicitBefore != nil {
		if err := d.setGeometry(ctx, node, change, GeometryChange{}); err != nil {
			return err
		}
		if err := d.resizeChildren(ctx, node, *explicitBefore, [2]float32{size.Width, size.Height}, false); err != nil {
			return err
		}
	} else if size.Width != node.Width || size.Height != node.Height {
		if err := d.resizeGeometry(ctx, node, change, true, GeometryChange{}); err != nil {
			return err
		}
	}
	for _, view := range views {
		placement, found := placements[view.ID]
		if !found {
			continue
		}
		child := d.mutableNode(view.ID)
		changed := child.Width != placement.Width || child.Height != placement.Height
		if !changed && child.Transform[2] == placement.X && child.Transform[5] == placement.Y {
			continue
		}
		if view.Width != placement.Width && child.Kind == "TEXT" &&
			(child.TextFormat.AutoResize == "WIDTH_AND_HEIGHT" || child.TextFormat.AutoResize == "HEIGHT") {
			return fmt.Errorf("FIG 图层 %s 的自动布局需要重测文字", child.ID)
		}
		update := GeometryChange{X: &placement.X, Y: &placement.Y}
		if changed {
			update.Width, update.Height = &placement.Width, &placement.Height
		}
		if err := d.resizeGeometry(ctx, child, update, true, GeometryChange{}); err != nil {
			return err
		}
		if changed && child.autoLayout() {
			if err := d.reflow(ctx, child, placement.Held, nil, effective); err != nil {
				return err
			}
			if child.Width != placement.Width || child.Height != placement.Height {
				return fmt.Errorf("FIG 图层 %s 的嵌套布局需要联合计算内容尺寸", child.ID)
			}
		}
	}
	return nil
}

type stackPlan struct {
	size       figrender.Layout
	direction  figrender.FlexDirection
	children   []ID
	items      []figrender.FlexItem
	placements []figrender.Layout
}

// StackPlacement 是 Yoga 分配的几何和由父容器控制的轴。
type StackPlacement struct {
	figrender.Layout
	Held [2]bool
}

func (plan stackPlan) placement(i int) StackPlacement {
	item := plan.items[i]
	row := plan.direction == figrender.Row
	return StackPlacement{Layout: plan.placements[i], Held: [2]bool{
		row && item.Grow > 0 || !row && item.Stretch || item.AutoWidth,
		!row && item.Grow > 0 || row && item.Stretch || item.AutoHeight,
	}}
}

// MeasureStack 使用与源布局写回相同的 Yoga 参数求取有效几何。
func (d *Document) MeasureStack(ctx context.Context, node Node, children []Node, held [2]bool) (figrender.Layout, map[ID]StackPlacement, error) {
	if node.Stack.Direction == "GRID" {
		return d.measureGrid(ctx, node, children, held[1])
	}
	plan, err := d.measureStack(ctx, node, children, held)
	if err != nil {
		return figrender.Layout{}, nil, err
	}
	positions := make(map[ID]StackPlacement, len(plan.children))
	for i, id := range plan.children {
		positions[id] = plan.placement(i)
	}
	return plan.size, positions, nil
}

func (d *Document) measureStack(ctx context.Context, node Node, views []Node, held [2]bool) (stackPlan, error) {
	if err := node.SizingError(); err != nil {
		return stackPlan{}, err
	}
	layout := node.Stack
	direction := figrender.Row
	if layout.Direction == "VERTICAL" {
		direction = figrender.Column
	} else if layout.Direction != "HORIZONTAL" {
		return stackPlan{}, fmt.Errorf("FIG 图层 %s 的自动布局需要水平或垂直方向", node.ID)
	}
	if layout.unsupportedReflow != "" {
		return stackPlan{}, fmt.Errorf("FIG 图层 %s 的自动布局需要支持 %s", node.ID, layout.unsupportedReflow)
	}
	hugWidth, hugHeight := d.hugDimensions(node)
	frame := figrender.FlexFrame{
		Direction: direction, Width: node.Width, Height: node.Height, Gap: layout.Gap, CrossGap: layout.CrossGap,
		Padding: layout.Padding, Justify: layout.primaryAlignment(), Align: layout.Align,
		HugWidth: hugWidth && !held[0], HugHeight: hugHeight && !held[1], Wrap: layout.Wrap, DistributeLines: layout.AlignContent == "SPACE_BETWEEN",
		RTL: d.layoutFlow(&node) == "RTL", Limits: figrender.FlexLimits(node.SizeLimits),
	}
	if frame.Justify == "SPACE_BETWEEN" {
		frame.Gap = 0
	}
	items := make([]figrender.FlexItem, 0, len(views))
	children := make([]ID, 0, len(views))
	allCrossFill := true
	mainHugs := direction == figrender.Row && frame.HugWidth || direction == figrender.Column && frame.HugHeight
	for i := range views {
		child := &views[i]
		if child.LayoutAbsolute || !child.Visible || child.Internal {
			continue
		}
		item, err := d.flexItem(ctx, &node, child, mainHugs)
		if err != nil {
			return stackPlan{}, err
		}
		items, children = append(items, item), append(children, child.ID)
		allCrossFill = allCrossFill && item.Stretch && !child.autoLayout() && child.Kind != "TEXT"
	}
	if len(children) != 0 && allCrossFill {
		if direction == figrender.Row {
			frame.HugHeight = false
		} else {
			frame.HugWidth = false
		}
	}
	size, placements, err := figrender.MeasureFlex(ctx, frame, items)
	if err != nil {
		return stackPlan{}, err
	}
	return stackPlan{size: size, direction: direction, children: children, items: items, placements: placements}, nil
}

func (d *Document) hugDimensions(n Node) (width, height bool) {
	if !n.autoLayout() || n.Stack.Direction == "GRID" || n.Kind == "INSTANCE" && len(d.SceneSourceChildren(n)) == 0 {
		return false, false
	}
	primary, cross := n.Stack.HugAxes()
	if n.Stack.Direction == "VERTICAL" {
		return cross, primary
	}
	return primary, cross
}

func (n Node) stretchesIn(parent *Node) bool {
	return n.LayoutAlign == "STRETCH" ||
		(n.LayoutAlign == "" || n.LayoutAlign == "AUTO" || n.LayoutAlign == "INHERIT") && parent.Stack.Align == "STRETCH"
}

func (d *Document) flexItem(ctx context.Context, parent, child *Node, mainHugs bool) (figrender.FlexItem, error) {
	if err := child.SizingError(); err != nil {
		return figrender.FlexItem{}, err
	}
	limits := child.SizeLimits
	if child.Kind == "INSTANCE" {
		placed, err := d.InstancePlacementRoot(ctx, *child)
		if err == nil {
			limits = placed.Layer.SizeLimits
		} else if _, missing := errors.AsType[*MissingComponentError](err); !missing {
			return figrender.FlexItem{}, err
		}
		// 缺少组件的占位仍使用源记录中可用的限制。
	}
	item := figrender.FlexItem{
		Width: child.Width, Height: child.Height, Grow: child.LayoutGrow,
		AlignSelf: child.LayoutAlign, Stretch: child.stretchesIn(parent), Limits: figrender.FlexLimits(limits),
	}
	row := parent.Stack.Direction == "HORIZONTAL"
	if mainHugs {
		item.Grow = 0
	}
	if (child.Kind == "LINE" || child.Kind == "VECTOR") && child.Transform[1] == 0 && child.Transform[3] == 0 {
		if row && child.Width == 0 || !row && child.Height == 0 {
			item.Grow = 0
		}
		if row && child.Height == 0 || !row && child.Width == 0 {
			item.Stretch = false
			item.AlignSelf = parent.Stack.Align
			if item.AlignSelf == "STRETCH" {
				item.AlignSelf = "MIN"
			}
		}
	}
	hugWidth, hugHeight := d.hugDimensions(*child)
	fillWidth := row && item.Grow > 0 || !row && item.Stretch
	fillHeight := !row && item.Grow > 0 || row && item.Stretch
	// 主轴填充优先，只有另一轴不依赖内容时才让 Yoga 根据比例推导它。
	drivesWidth := fillWidth && (row || !fillHeight)
	drivesHeight := fillHeight && (!row || !fillWidth)
	if ratio := child.EnforcedAspectRatio(); ratio > 0 &&
		(drivesWidth && (!hugHeight || fillHeight) || drivesHeight && (!hugWidth || fillWidth)) {
		item.AspectRatio = float32(ratio)
		if !finite(item.AspectRatio) || item.AspectRatio == 0 {
			return item, fmt.Errorf("FIG 图层 %s 的宽高比超出 Yoga 的可表示范围", child.ID)
		}
		item.AutoWidth, item.AutoHeight = drivesHeight, drivesWidth
	}
	if item.Grow > 0 {
		item.AutoWidth, item.AutoHeight = item.AutoWidth || row, item.AutoHeight || !row
	}
	return item, nil
}

func (d *Document) layoutFlow(node *Node) string {
	for node != nil {
		if node.Stack.Flow == "RTL" || node.Stack.Flow == "LTR" {
			return node.Stack.Flow
		}
		if !node.HasParent {
			break
		}
		node = d.nodeRef(node.Parent)
	}
	return "LTR"
}
