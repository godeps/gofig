package codec

import (
	"context"
	"errors"
	"math"
)

// IsFittedGroup 区分独立的分组与自动布局容器、组件集。
func (n Node) IsFittedGroup() bool {
	return n.Kind == "GROUP" || n.Kind == "FRAME" && n.ResizeToFit && !n.ComponentSet && !n.autoLayout()
}

// FitMutationGroup 在活动编辑事务中重算普通分组边界，同时保留子图层在画布上的位置。
func (d *Document) FitMutationGroup(ctx context.Context, id ID) error {
	group := d.mutableNode(id)
	if group == nil || !group.IsFittedGroup() {
		return errors.New("FIG 组不存在")
	}
	if len(group.Children) == 0 {
		return d.Delete(ctx, id)
	}
	if group.Transform[0] != 1 || group.Transform[1] != 0 || group.Transform[3] != 0 || group.Transform[4] != 1 {
		return nil
	}
	x0, y0 := float32(math.Inf(1)), float32(math.Inf(1))
	x1, y1 := -x0, -y0
	masked := false
	for _, id := range group.Children {
		child := d.nodeRef(id)
		if !child.Visible || masked && !child.IsMask {
			continue
		}
		masked = masked || child.IsMask
		m := child.Transform
		for _, point := range [...][2]float32{{}, {child.Width, 0}, {0, child.Height}, {child.Width, child.Height}} {
			x, y := m[0]*point[0]+m[1]*point[1]+m[2], m[3]*point[0]+m[4]*point[1]+m[5]
			x0, y0, x1, y1 = min(x0, x), min(y0, y), max(x1, x), max(y1, y)
		}
	}
	if math.IsInf(float64(x0), 1) {
		x0, y0, x1, y1 = 0, 0, 0, 0
	}
	if x0 == 0 && y0 == 0 && x1 == group.Width && y1 == group.Height {
		return nil
	}
	if err := d.setGeometry(ctx, group, GeometryChange{
		X: new(group.Transform[2] + x0), Y: new(group.Transform[5] + y0),
		Width: new(x1 - x0), Height: new(y1 - y0),
	}, GeometryChange{}); err != nil {
		return err
	}
	if x0 == 0 && y0 == 0 {
		return nil
	}
	for _, id := range group.Children {
		child := d.mutableNode(id)
		if child.Kind == "CONNECTOR" {
			return errors.New("调整含连接线的 FIG 组位置需要移动连接点")
		}
		if err := d.setGeometry(ctx, child, GeometryChange{
			X: new(child.Transform[2] - x0), Y: new(child.Transform[5] - y0),
		}, GeometryChange{}); err != nil {
			return err
		}
	}
	return nil
}

// ValidateMutationComponents 拒绝操作后出现的本地组件引用循环。
func (d *Document) ValidateMutationComponents(ctx context.Context) error {
	_, cycle, err := mergeComponentCycle(ctx, &mergeInput{doc: d})
	if err != nil {
		return err
	}
	if cycle {
		return errors.New("移动图层会创建组件引用循环")
	}
	return nil
}
