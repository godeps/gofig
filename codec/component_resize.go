package codec

// ScaleInstancePlacement 缩放组件空间中的尺寸、位移以及外观长度。
func ScaleInstancePlacement(node Node, factor float32) Node {
	node.Width *= factor
	node.Height *= factor
	node.Transform[2] *= factor
	node.Transform[5] *= factor
	node.StrokeWeight *= factor
	node.Radius *= factor
	for i := range node.CornerRadii {
		node.CornerRadii[i] *= factor
	}
	node.Stack.Gap *= factor
	node.Stack.CrossGap *= factor
	for i := range node.Stack.Padding {
		node.Stack.Padding[i] *= factor
	}
	node.SizeLimits = node.SizeLimits.scaled(factor)
	return node
}

// Place 将一个路径的尺寸和仿射变换覆盖应用到图层的放置坐标。
func (edit InstanceEdit) Place(node Node, scale float32) Node {
	if edit.Size != nil {
		node.Width, node.Height, node.HasSize = edit.Size[0]*scale, edit.Size[1]*scale, true
	}
	if edit.Transform != nil {
		node.Transform = *edit.Transform
		node.Transform[2] *= scale
		node.Transform[5] *= scale
	}
	return node
}

// SupportsResizeConstraint 检查原生画布能否计算该轴的自由布局放置。
func SupportsResizeConstraint(constraint string) bool {
	switch constraint {
	case "", "MIN", "MAX", "CENTER", "STRETCH", "SCALE":
		return true
	}
	return false
}

// ResizeInstanceChild 按父容器的已放置尺寸计算实例子层的自由布局约束。
// 原始记录保持不变，保存的派生几何由调用方在这一步之后应用。
func ResizeInstanceChild(node Node, before, after [2]float32) Node {
	if before == after {
		return node
	}
	node.Transform[2], node.Width = resizeAxis(node.Transform[2], node.Width, before[0], after[0], node.HorizontalConstraint)
	node.Transform[5], node.Height = resizeAxis(node.Transform[5], node.Height, before[1], after[1], node.VerticalConstraint)
	return node
}

func resizeAxis(position, size, before, after float32, constraint string) (float32, float32) {
	delta := after - before
	switch constraint {
	case "SCALE":
		if before > 0 {
			factor := float64(after) / float64(before)
			return float32(float64(position) * factor), float32(float64(size) * factor)
		}
	case "MAX":
		return position + delta, size
	case "CENTER":
		return position + delta/2, size
	case "STRETCH":
		return position, max(0, size+delta)
	}
	return position, size
}
