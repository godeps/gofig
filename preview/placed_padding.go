package preview

import (
	"context"
	"math"

	figcodec "github.com/godeps/gofig/codec"
)

type stackAllocation struct {
	layout        figcodec.StackLayout
	width, height float32
	hasSize       bool
}

// 直接子项的换版、尺寸和变量都确定后，再核对受影响的流内几何。
type checkedStackPadding struct {
	parent         *figcodec.Node
	enclosingStack stackAllocation
	stretched      [2]bool
	checked        bool
	remaining      map[figcodec.ID]int
	flowItems      int
	gapOnly        bool
	doc            *figcodec.Document
	ctx            context.Context
	current        []figcodec.Node
}

func (p *checkedStackPadding) acceptParent(before, after figcodec.Node) bool {
	// Gap never enters layout when at most one direct child participates.
	// Wait for the real occurrence walk to resolve every child's visibility.
	if after.Kind == "FRAME" && len(after.Children) > 0 && before.Stack.Gap != after.Stack.Gap && !after.Stack.Wrap &&
		(after.Stack.Direction == "HORIZONTAL" || after.Stack.Direction == "VERTICAL") {
		previous := before.Stack
		previous.Gap = after.Stack.Gap
		if previous.Equal(after.Stack) {
			p.parent = &after
			p.gapOnly = true
			p.stretched = p.stretchedAxes(after)
			p.trackChildren(after.Children)
			if p.doc != nil && len(after.Children) > 1 {
				p.current = make([]figcodec.Node, len(after.Children))
			}
			return true
		}
	}
	primary, counter := after.Stack.HugAxes()
	if after.Kind != "FRAME" || len(after.Children) == 0 ||
		after.Stack.Direction != "VERTICAL" && after.Stack.Direction != "HORIZONTAL" || after.Stack.Wrap {
		return false
	}
	previous := before.Stack
	previous.Padding = after.Stack.Padding
	if !previous.Equal(after.Stack) {
		return false
	}
	p.stretched = p.stretchedAxes(after)
	if len(after.Children) != 1 || !primary || !counter || p.stretched[0] || p.stretched[1] {
		if p.doc == nil {
			return false
		}
		p.trackChildren(after.Children)
		p.current = make([]figcodec.Node, len(after.Children))
	}
	p.parent = &after
	return true
}

func (p *checkedStackPadding) trackChildren(ids []figcodec.ID) {
	p.remaining = make(map[figcodec.ID]int, len(ids))
	for i, id := range ids {
		p.remaining[id] = i
	}
}

func (p *checkedStackPadding) checkChild(child figcodec.Node) bool {
	n := p.parent
	if p.remaining != nil {
		index, found := p.remaining[child.ID]
		if !found {
			return false
		}
		delete(p.remaining, child.ID)
		if p.gapOnly && child.Visible && !child.Internal && !child.LayoutAbsolute {
			p.flowItems++
		}
		if p.current == nil {
			p.checked = len(p.remaining) == 0 && p.flowItems <= 1
			return p.flowItems <= 1
		}
		p.current[index] = child
		if len(p.remaining) > 0 {
			return true
		}
		p.checked = p.gapOnly && p.flowItems <= 1 || p.measureFlow()
		return p.checked
	}
	top, right, bottom, left := n.Stack.Padding[0], n.Stack.Padding[1], n.Stack.Padding[2], n.Stack.Padding[3]
	p.checked = child.ID == n.Children[0] && child.Visible && !child.Internal && !child.LayoutAbsolute && !child.IsMask &&
		child.Transform == [6]float32{1, 0, left, 0, 1, top} &&
		left+child.Width+right == n.Width && top+child.Height+bottom == n.Height
	return p.checked
}

// 只有实际父容器的固定交叉轴能复现拉伸尺寸，才保留它分配的尺寸。
func (p *checkedStackPadding) stretchedAxes(node figcodec.Node) [2]bool {
	outer := p.enclosingStack
	_, crossHugs := outer.layout.HugAxes()
	align := node.LayoutAlign
	stretches := align == "STRETCH" ||
		(align == "" || align == "AUTO" || align == "INHERIT") && outer.layout.Align == "STRETCH"
	if !outer.hasSize || !node.HasSize || outer.layout.Wrap || crossHugs || !stretches || node.LayoutAbsolute {
		return [2]bool{}
	}
	pads := outer.layout.Padding
	switch outer.layout.Direction {
	case "VERTICAL":
		return [2]bool{samePaddingDistance(outer.width-pads[1]-pads[3], node.Width), false}
	case "HORIZONTAL":
		return [2]bool{false, samePaddingDistance(outer.height-pads[0]-pads[2], node.Height)}
	}
	return [2]bool{}
}

// 用有效子项求值。由内容决定的尺寸也必须复现，否则内边距可能移动外层兄弟。
func (p *checkedStackPadding) measureFlow() bool {
	n := p.parent
	children := p.current
	for _, child := range children {
		if child.Visible && !child.Internal && !child.LayoutAbsolute &&
			(!child.HasSize || child.Transform[0] != 1 || child.Transform[1] != 0 || child.Transform[3] != 0 || child.Transform[4] != 1) {
			return false
		}
	}
	widthHug, heightHug := n.Stack.HugAxes()
	if n.Stack.Direction == "VERTICAL" {
		widthHug, heightHug = heightHug, widthHug
	}
	held := [2]bool{p.stretched[0] || !widthHug, p.stretched[1] || !heightHug}
	size, placements, err := p.doc.MeasureStack(p.ctx, *n, children, held)
	if err != nil || !samePaddingDistance(size.Width, n.Width) || !samePaddingDistance(size.Height, n.Height) {
		return false
	}
	for _, child := range children {
		if !child.Visible || child.Internal || child.LayoutAbsolute {
			continue
		}
		got, ok := placements[child.ID]
		if !ok || !samePaddingDistance(got.X, child.Transform[2]) || !samePaddingDistance(got.Y, child.Transform[5]) ||
			!samePaddingDistance(got.Width, child.Width) || !samePaddingDistance(got.Height, child.Height) {
			return false
		}
	}
	return true
}

func samePaddingDistance(a, b float32) bool {
	return math.Abs(float64(a-b)) <= 0.0001
}
