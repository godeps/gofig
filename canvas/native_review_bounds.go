package canvas

import (
	"math"

	figcodec "github.com/godeps/gofig/codec"
	figpreview "github.com/godeps/gofig/preview"
)

// 整页预览按场景图的世界原点与图层本身的转角计算画幅。绘制仍使用完整的父子矩阵。
func (s *nativeSession) pageReviewBounds(roots []figcodec.ID) (figcodec.Bounds, bool, error) {
	styles := figcodec.NewStyleResolver(s.doc)
	total := noVisualBounds()
	var clip *visualBounds
	err := s.currentLayout().WalkVisibleGeometry(s.ctx, roots, func(layer figpreview.VisibleGeometry, children func() error) error {
		// 完全被裁切的实例仍要沿组件路径消费覆盖，本轮不把它的几何计入画幅。
		if clip != nil && !clip.valid() {
			return children()
		}
		node := layer.Node
		x, y := layer.Transform[2], layer.Transform[5]
		matrix := reviewLocalMatrix(node, x, y)
		// 场景图按画布的四个方向扩展阴影。
		effects := layer.Effects
		layer.Effects = nil
		base, err := s.layerExportBounds(layer, styles, matrix)
		if err != nil {
			return err
		}
		extent := base
		for _, effect := range effects {
			switch effect.Kind {
			case "DROP_SHADOW", "LAYER_BLUR", "FOREGROUND_BLUR":
				pad := float64(effect.Radius + effect.Spread)
				extent = extent.union(visualBounds{base[0] - pad - float64(max(0, -effect.X)), base[1] - pad - float64(max(0, -effect.Y)),
					base[2] + pad + float64(max(0, effect.X)), base[3] + pad + float64(max(0, effect.Y))})
			}
		}
		if clip != nil {
			extent = extent.intersection(*clip)
		}
		if extent.valid() {
			total = total.union(extent)
		}
		if node.ClipsContent && (node.Kind == "FRAME" || node.Kind == "SYMBOL" || node.Kind == "INSTANCE") {
			next := visualBounds{float64(x), float64(y), float64(x) + float64(node.Width), float64(y) + float64(node.Height)}
			previous := clip
			if previous != nil {
				next = next.intersection(*previous)
			}
			clip = &next
			defer func() { clip = previous }()
		}
		return children()
	})
	if err != nil || !total.valid() {
		return figcodec.Bounds{}, false, err
	}
	return total.viewportBounds(), true, nil
}

// 页面取景对局部宽高围绕中心旋转。实际世界原点由上层完成布局与坐标合成。
func reviewLocalMatrix(node figcodec.Node, x, y float32) [6]float64 {
	t := node.Transform
	reflected := t[0]*t[4]-t[1]*t[3] < 0
	cos := t[0]
	if reflected {
		cos = t[4]
	}
	theta := math.Atan2(float64(t[3]), float64(cos))
	sine, cosine := math.Sincos(theta)
	a, b, c, d := cosine, -sine, sine, cosine
	if reflected {
		a, c = -a, -c
	}
	cx, cy := float64(node.Width)/2, float64(node.Height)/2
	return [6]float64{a, b, float64(x) + cx - a*cx - b*cy, c, d, float64(y) + cy - c*cx - d*cy}
}
