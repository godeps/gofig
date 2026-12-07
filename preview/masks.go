package preview

import (
	"fmt"

	figcodec "github.com/godeps/gofig/codec"
	figrender "github.com/godeps/gofig/render"
)

// 连续的可见蒙版共同作用于其后的同级图层，到下一个蒙版或父节点结束。
type paintMasks struct {
	ops    []figrender.Draw
	active bool
	open   bool
}

var endMaskLayer = figrender.Draw{Op: figrender.EndGroup}

func boundMaskOpacity(group *figrender.Draw, node figcodec.Node, parent [6]float32, padding float32) {
	// 已发布画布先在未旋转的图层区域保存透明层，再绘制图层的朝向。
	x, y, _, _ := figcodec.ScenePlacement(node.Kind, node.Transform,
		[2]float64{float64(node.Transform[2]), float64(node.Transform[5])},
		[2]float64{float64(node.Width), float64(node.Height)})
	group.Transform = multiply(parent, [6]float32{1, 0, float32(x) - padding, 0, 1, float32(y) - padding})
	group.Width, group.Height = node.Width+2*padding, node.Height+2*padding
}

func maskLayer(mode figrender.MaskLayer) figrender.Draw {
	return figrender.Draw{Op: figrender.BeginOpacityGroup, ARGB: 0xff000000, MaskLayer: mode}
}

func (m *paintMasks) paint(b *frameBuilder, node figcodec.Node, draw func() error) error {
	if b.geometry != nil {
		return draw()
	}
	if !node.IsMask || !node.Visible {
		if m.active && !m.open {
			if err := b.checkDrawLimit(4); err != nil {
				return err
			}
			b.frame.Draws = append(b.frame.Draws, maskLayer(0))
			// 为蒙版合成层和两个恢复指令预留空间。
			b.maskDraws += 3
			m.open = true
		}
		return draw()
	}
	if !node.NativeMaskSupported() {
		return fmt.Errorf("图层 %s 的蒙版类型尚未支持", node.ID)
	}
	if m.open {
		m.finish(b)
	}
	m.active = true
	start := len(b.frame.Draws)
	previous := b.maskSource
	b.maskSource = true
	err := draw()
	b.maskSource = previous
	if err != nil {
		return err
	}
	subtree := b.frame.Draws[start:]
	count := len(subtree)
	if node.MaskType == "LUMINANCE" {
		count = count*2 + 4
	}
	if err := b.checkDrawLimit(count - len(subtree)); err != nil {
		return err
	}
	if node.MaskType == "LUMINANCE" {
		// Figma 以预乘亮度乘上原始透明度，半透明白色保留四分之一的内容。
		m.ops = append(m.ops, maskLayer(figrender.MaskLuma))
		m.ops = append(m.ops, subtree...)
		m.ops = append(m.ops, maskLayer(figrender.MaskDstIn))
		m.ops = append(m.ops, subtree...)
		m.ops = append(m.ops, endMaskLayer, endMaskLayer)
	} else {
		m.ops = append(m.ops, subtree...)
	}
	b.frame.Draws = b.frame.Draws[:start]
	b.maskDraws += count
	return nil
}

func (m *paintMasks) finish(b *frameBuilder) {
	if m.open {
		b.frame.Draws = append(b.frame.Draws, maskLayer(figrender.MaskDstIn))
		b.frame.Draws = append(b.frame.Draws, m.ops...)
		b.frame.Draws = append(b.frame.Draws, endMaskLayer, endMaskLayer)
		b.maskDraws -= 3
	}
	b.maskDraws -= len(m.ops)
	*m = paintMasks{}
}
