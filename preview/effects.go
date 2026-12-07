package preview

import (
	"fmt"
	"math"
	"slices"

	figcodec "github.com/godeps/gofig/codec"
	figrender "github.com/godeps/gofig/render"
)

var endGroup = figrender.Draw{Op: figrender.EndGroup}

func layerBlur(effects []figcodec.Effect) (figcodec.Effect, bool) {
	for _, effect := range effects {
		if effect.Kind == "FOREGROUND_BLUR" || effect.Kind == "LAYER_BLUR" {
			return effect, effect.Radius > 0
		}
	}
	return figcodec.Effect{}, false
}

func hasShadows(effects []figcodec.Effect) bool {
	return slices.ContainsFunc(effects, func(e figcodec.Effect) bool {
		return e.Color.A > 0 && (e.Kind == "DROP_SHADOW" || e.Kind == "INNER_SHADOW")
	})
}

func setShadowPaint(draw *figrender.Draw, paint figcodec.Paint) {
	// Figma 用不透明的轮廓投影，只有零不透明度和完全透明的渐变不投影。
	draw.CastsShadow = paint.Opacity > 0 && (paint.Gradient == nil || slices.ContainsFunc(paint.Gradient.Stops,
		func(stop figcodec.ColorStop) bool { return stop.Color.A > 0 }))
	draw.OpaquePaint = paint.Kind == "SOLID" && paint.Opacity == 1 && paint.Color.A == 1 && (paint.BlendMode == "" || paint.BlendMode == "NORMAL" || paint.BlendMode == "PASS_THROUGH")
}

func effectGroup(transform [6]float32, effect figcodec.Effect, mode figrender.EffectMode) figrender.Draw {
	return figrender.Draw{Op: figrender.BeginEffectGroup, Transform: transform, Effect: &figrender.Effect{
		Mode: mode, Color: [4]float32{effect.Color.R, effect.Color.G, effect.Color.B, effect.Color.A},
		Sigma: effect.Radius * .43, X: effect.X, Y: effect.Y, Spread: effect.Spread,
	}}
}

type shadowNode struct {
	node      figcodec.Node
	transform [6]float32
	own       []figrender.Draw
	children  []shadowNode
	backdrop  *figrender.Draw
}

func (s shadowNode) container() bool {
	return s.node.Kind == "FRAME" || s.node.Kind == "SECTION" || s.node.Kind == "SYMBOL" || s.node.Kind == "GROUP"
}

func (s shadowNode) ownShape() bool {
	switch s.node.Kind {
	case "FRAME", "SECTION", "SYMBOL", "RECTANGLE", "ROUNDED_RECTANGLE":
		return true
	case "ELLIPSE":
		arc := s.node.Arc
		return arc == nil || arc.Inner == 0 && math.Abs(float64(arc.End-arc.Start)) >= 2*math.Pi-1e-6
	default:
		return false
	}
}

func (s shadowNode) shape(op figrender.Operation) figrender.Draw {
	return shapeDraw(s.node, s.transform, op, nil)
}

func (s shadowNode) clip() figrender.Draw { return s.shape(figrender.BeginClip) }

func (s shadowNode) clipsChildren() bool {
	return s.node.ClipsContent && s.node.Kind != "GROUP" && !s.node.UniformContainerFill()
}

func (s shadowNode) castsFill() bool {
	return slices.ContainsFunc(s.own, func(draw figrender.Draw) bool { return draw.CastsShadow && !draw.ShadowStroke })
}

func (s shadowNode) castsAnalyticFill() bool {
	return s.ownShape() && s.castsFill() && !slices.ContainsFunc(s.own, outerStroke)
}

func (s shadowNode) coversKnockout(includeChildren bool) bool {
	if (!s.container() || s.clipsChildren() || s.castsFill() || len(s.own) != 0) &&
		!slices.ContainsFunc(s.own, func(draw figrender.Draw) bool { return !draw.ShadowStroke && draw.OpaquePaint }) {
		return false
	}
	for _, draw := range s.own {
		if draw.CastsShadow && draw.ShadowStroke && draw.StrokeAlign != "INSIDE" && !draw.OpaquePaint {
			return false
		}
	}
	if includeChildren {
		for _, child := range s.children {
			if child.node.IsMask || child.node.Opacity < 1 || !child.coversKnockout(true) {
				return false
			}
		}
	}
	return true
}

func strokeOutset(draw figrender.Draw) float32 {
	switch draw.StrokeAlign {
	case "INSIDE":
		return 0
	case "OUTSIDE":
		return draw.StrokeWidth
	default:
		return draw.StrokeWidth / 2
	}
}

// regularOutline 返回 TS 端直接用 Skia 模糊轮廓的简单矩形和椭圆。
func (s shadowNode) regularOutline() (outset, inset float32, ok bool) {
	if !s.ownShape() {
		return 0, 0, false
	}
	var stroke figrender.Draw
	for _, draw := range s.own {
		if !draw.ShadowStroke || !draw.CastsShadow {
			continue
		}
		if draw.StrokeWidth == 0 || stroke.StrokeWidth != 0 || s.node.Kind != "ELLIPSE" && s.node.Radius == 0 && draw.StrokeJoin != "MITER" {
			return 0, 0, false
		}
		stroke = draw
	}
	outset = strokeOutset(stroke)
	return outset, stroke.StrokeWidth - outset, true
}

func (s shadowNode) silhouette(draws []figrender.Draw, includeChildren, knockout bool) ([]figrender.Draw, error) {
	if len(draws) > 200_000 {
		return nil, fmt.Errorf("渲染操作数超限")
	}
	// 即使填充半透明，移除底下的阴影也使用整个图层轮廓。
	useOutline := s.ownShape() && (s.castsFill() || knockout && (!s.container() || len(s.own) != 0 || s.clipsChildren()))
	if useOutline {
		shape := s.shape(figrender.Rectangle)
		if s.node.Kind == "ELLIPSE" {
			shape.Op = figrender.Ellipse
		}
		shape.ARGB = 0xffffffff
		draws = append(draws, shape)
	}
	for _, draw := range s.own {
		if draw.Op == figrender.BeginClip || draw.Op == figrender.EndGroup {
			draws = append(draws, draw)
			continue
		}
		if useOutline && !draw.ShadowStroke || !draw.CastsShadow && (!knockout || draw.ShadowStroke) {
			continue
		}
		if draw.Op == figrender.Image {
			draw.Op = figrender.Rectangle
			if draw.ImageOval {
				draw.Op = figrender.Ellipse
			}
			draw.Encoded = nil
		}
		draw.ARGB, draw.Gradient, draw.Blend = 0xffffffff, nil, 0
		if len(draw.TextRuns) != 0 {
			draw.TextRuns = slices.Clone(draw.TextRuns)
			for i, run := range draw.TextRuns {
				if run.ARGB>>24 != 0 {
					draw.TextRuns[i].ARGB = 0xffffffff
				}
			}
		}
		draws = append(draws, draw)
	}
	if includeChildren && s.container() && len(s.children) != 0 {
		if s.clipsChildren() {
			draws = append(draws, s.clip())
		}
		var masks paintMasks
		batch := frameBuilder{frame: figrender.Frame{Draws: draws}}
		for _, child := range s.children {
			if err := masks.paint(&batch, child.node, func() error {
				var err error
				batch.frame.Draws, err = child.silhouette(batch.frame.Draws, true, knockout)
				return err
			}); err != nil {
				return nil, err
			}
		}
		masks.finish(&batch)
		draws = batch.frame.Draws
		if s.clipsChildren() {
			draws = append(draws, endGroup)
		}
	}
	return draws, nil
}

type shadowBounds struct{ l, t, r, b float32 }

func (s shadowNode) localBounds() shadowBounds {
	var outset float32
	for _, draw := range s.own {
		if draw.CastsShadow && draw.ShadowStroke {
			if draw.StrokeWidth == 0 {
				draw.StrokeWidth = s.node.StrokeWeight
			}
			outset = max(outset, strokeOutset(draw))
		}
	}
	bounds := shadowBounds{-outset, -outset, s.node.Width + outset, s.node.Height + outset}
	if !s.clipsChildren() {
		for _, child := range s.children {
			cb := child.parentBounds()
			bounds = shadowBounds{min(bounds.l, cb.l), min(bounds.t, cb.t), max(bounds.r, cb.r), max(bounds.b, cb.b)}
		}
	}
	return bounds
}

func (s shadowNode) parentBounds() shadowBounds {
	b, m := s.localBounds(), s.node.Transform
	minX, maxX := min(b.l*m[0], b.r*m[0]), max(b.l*m[0], b.r*m[0])
	minY, maxY := min(b.t*m[4], b.b*m[4]), max(b.t*m[4], b.b*m[4])
	return shadowBounds{
		minX + min(b.t*m[1], b.b*m[1]) + m[2], minY + min(b.l*m[3], b.r*m[3]) + m[5],
		maxX + max(b.t*m[1], b.b*m[1]) + m[2], maxY + max(b.l*m[3], b.r*m[3]) + m[5],
	}
}

func (s shadowNode) includesChildren() bool {
	if !s.container() || !slices.ContainsFunc(s.children, func(child shadowNode) bool { return !child.node.IsMask }) {
		return false
	}
	if !s.castsFill() {
		return true
	}
	if s.clipsChildren() {
		return false
	}
	const epsilon = .01
	w, h := s.node.Width, s.node.Height
	radii := s.node.ResolvedCornerRadii()
	for i, radius := range radii {
		radii[i] = min(radius*(1+s.node.CornerSmoothing), w/2, h/2)
	}
	// 子轮廓的联合包围盒完全落在圆角轮廓中时，父填充已覆盖它。
	box := s.children[0].parentBounds()
	for _, child := range s.children[1:] {
		b := child.parentBounds()
		box = shadowBounds{min(box.l, b.l), min(box.t, b.t), max(box.r, b.r), max(box.b, b.b)}
	}
	if box.l < -epsilon || box.t < -epsilon || box.r > w+epsilon || box.b > h+epsilon {
		return true
	}
	for _, x := range [...]float32{box.l, box.r} {
		for _, y := range [...]float32{box.t, box.b} {
			for i, radius := range radii {
				dx, dy := radius-x, radius-y
				if i == 1 || i == 2 {
					dx = radius - (w - x)
				}
				if i == 2 || i == 3 {
					dy = radius - (h - y)
				}
				if dx > 0 && dy > 0 && math.Hypot(float64(dx), float64(dy)) > float64(radius+epsilon) {
					return true
				}
			}
		}
	}
	return false
}

// separateChildren 沿用 TS 的独立轮廓路径，只在各子层的阴影不会相互影响时使用。
func (s shadowNode) separateChildren(effect figcodec.Effect) []shadowNode {
	if s.clipsChildren() || len(s.own) != 0 || len(s.children) > 32 {
		return nil
	}
	gap := 2*(3*.43*float64(effect.Radius)+1) + math.Hypot(float64(effect.X), float64(effect.Y))
	var boxes []shadowBounds
	for _, child := range s.children {
		if child.node.IsMask || child.includesChildren() || !child.ownShape() {
			return nil
		}
		if effect.Kind == "INNER_SHADOW" {
			if !child.castsAnalyticFill() {
				return nil
			}
		} else if _, _, ok := child.regularOutline(); !ok && !child.castsAnalyticFill() {
			return nil
		}
		if _, ok := localShadowOffset(child.node.Transform, effect); !ok {
			return nil
		}
		b := child.parentBounds()
		for _, a := range boxes {
			if float64(max(b.l-a.r, a.l-b.r, b.t-a.b, a.t-b.b)) <= gap {
				return nil
			}
		}
		boxes = append(boxes, b)
	}
	return s.children
}

func localShadowOffset(m [6]float32, effect figcodec.Effect) (figcodec.Effect, bool) {
	det := m[0]*m[4] - m[1]*m[3]
	if math.Abs(math.Abs(float64(det))-1) > 1e-4 || math.Abs(float64(m[0]*m[0]+m[3]*m[3]-1)) > 1e-4 ||
		math.Abs(float64(m[1]*m[1]+m[4]*m[4]-1)) > 1e-4 {
		return effect, false
	}
	effect.X, effect.Y = (m[4]*effect.X-m[1]*effect.Y)/det, (m[0]*effect.Y-m[3]*effect.X)/det
	return effect, true
}

func outerStroke(draw figrender.Draw) bool {
	return draw.CastsShadow && draw.ShadowStroke && draw.StrokeAlign != "INSIDE"
}

func (s shadowNode) shapeShadow(effect figcodec.Effect, mode figrender.EffectMode) figrender.Draw {
	draw := s.shape(figrender.ShadowShape)
	draw.Effect = effectGroup(s.transform, effect, mode).Effect
	draw.Effect.Oval = s.node.Kind == "ELLIPSE"
	return draw
}

func (s shadowNode) shadow(draws []figrender.Draw, effect figcodec.Effect, children, knockout, isolated bool) ([]figrender.Draw, error) {
	if mode, _ := figrender.ParseBlendMode(effect.BlendMode); mode != 0 {
		// 阴影轮廓本身先用正常模式合成，再把最终的阴影与背景混合一次。
		draws = append(draws, figrender.Draw{Op: figrender.BeginOpacityGroup, ARGB: 0xff000000, Blend: mode})
		effect.BlendMode = ""
		painted, err := s.shadow(draws, effect, children, knockout, false)
		if err != nil {
			return nil, err
		}
		return append(painted, endGroup), nil
	}
	var err error
	if children {
		if separate := s.separateChildren(effect); len(separate) != 0 {
			for _, child := range separate {
				local, _ := localShadowOffset(child.node.Transform, effect)
				draws, err = child.shadow(draws, local, false, knockout, false)
				if err != nil {
					return nil, err
				}
			}
			return draws, nil
		}
	} else if !slices.ContainsFunc(s.own, func(draw figrender.Draw) bool { return draw.CastsShadow }) {
		return draws, nil
	}
	if effect.Kind == "INNER_SHADOW" {
		if !children && s.castsAnalyticFill() {
			draw := s.shapeShadow(effect, figrender.EffectInner)
			draw.Effect.Isolated = isolated
			return append(draws, draw), nil
		}
		return s.innerSilhouette(draws, effect, children)
	}
	if !children {
		if outset, inset, ok := s.regularOutline(); ok {
			draw := s.shapeShadow(effect, figrender.EffectDrop)
			draw.Effect.Outset, draw.Effect.Inset = outset, inset
			draw.Effect.Ring, draw.Effect.Knockout = !s.castsFill(), knockout
			return append(draws, draw), nil
		}
		if s.castsAnalyticFill() {
			draw := s.shapeShadow(effect, figrender.EffectDrop)
			draw.Effect.Knockout = knockout
			return append(draws, draw), nil
		}
	}
	if knockout {
		draws = append(draws, figrender.Draw{Op: figrender.BeginOpacityGroup, ARGB: 0xff000000})
	}
	draws = append(draws, effectGroup(s.transform, effect, figrender.EffectDrop))
	draws, err = s.silhouette(draws, children, false)
	if err != nil {
		return nil, err
	}
	draws = append(draws, endGroup)
	if knockout {
		draws = append(draws, figrender.Draw{Op: figrender.BeginEffectGroup, Effect: &figrender.Effect{Mode: figrender.EffectErase}})
		draws, err = s.silhouette(draws, children, true)
		if err != nil {
			return nil, err
		}
		draws = append(draws, endGroup, endGroup)
	}
	return draws, nil
}

func (s shadowNode) innerSilhouette(draws []figrender.Draw, effect figcodec.Effect, children bool) ([]figrender.Draw, error) {
	var err error
	// 用偏移后的反相轮廓建立阴影，再以未偏移的原轮廓限制着色范围。
	draws = append(draws, figrender.Draw{Op: figrender.BeginOpacityGroup, ARGB: 0xff000000})
	draws, err = s.silhouette(draws, children, false)
	if err != nil {
		return nil, err
	}
	tint := effectGroup(s.transform, effect, figrender.EffectTint)
	tint.Effect.Sigma, tint.Effect.Spread = 0, 0
	draws = append(draws, tint)
	blur := effectGroup(s.transform, effect, figrender.EffectDecalBlur)
	blur.Effect.Spread = 0
	draws = append(draws, blur, figrender.Draw{Op: figrender.FillLayer, ARGB: 0xff000000},
		figrender.Draw{Op: figrender.BeginEffectGroup, Effect: &figrender.Effect{Mode: figrender.EffectErase}})
	start := len(draws)
	draws, err = s.silhouette(draws, children, false)
	if err != nil {
		return nil, err
	}
	x := s.transform[0]*effect.X + s.transform[1]*effect.Y
	y := s.transform[3]*effect.X + s.transform[4]*effect.Y
	for i := start; i < len(draws); i++ {
		draws[i].Transform[2] += x
		draws[i].Transform[5] += y
	}
	return append(draws, endGroup, endGroup, endGroup, endGroup), nil
}

func (b *frameBuilder) paintEffects(s shadowNode, effects []figcodec.Effect, start int) error {
	var behind, backdrop, inner []figrender.Draw
	children := hasShadows(effects) && s.includesChildren()
	isolate := !s.container() && s.castsAnalyticFill() &&
		!slices.ContainsFunc(s.own, func(draw figrender.Draw) bool { return !draw.ShadowStroke && draw.Blend != 0 }) &&
		!slices.ContainsFunc(effects, func(effect figcodec.Effect) bool {
			mode, _ := figrender.ParseBlendMode(effect.BlendMode)
			return effect.Kind == "INNER_SHADOW" && mode != 0
		})
	for _, effect := range effects {
		if effect.Kind != "BACKGROUND_BLUR" && effect.Color.A == 0 {
			continue
		}
		var err error
		switch effect.Kind {
		case "BACKGROUND_BLUR":
			if effect.Radius > 0 {
				draw := s.shape(figrender.BackdropBlur)
				if s.backdrop != nil {
					draw = *s.backdrop
					draw.Op = figrender.BackdropBlur
				}
				draw.Effect = &figrender.Effect{Mode: figrender.EffectBlur, Sigma: effect.Radius * .43}
				if s.container() {
					backdrop = append(backdrop, draw)
				} else {
					behind = append(behind, draw)
				}
			}
		case "DROP_SHADOW":
			if !s.ownShape() || s.container() && (!s.clipsChildren() || !s.castsFill()) {
				effect.Spread = 0
			}
			knockout := !effect.ShowBehind && !s.coversKnockout(children)
			behind, err = s.shadow(behind, effect, children, knockout, false)
		case "INNER_SHADOW":
			inner, err = s.shadow(inner, effect, children, false, isolate)
		}
		if err != nil {
			return err
		}
		if err := b.checkDrawLimit(len(behind) + len(backdrop) + len(inner)); err != nil {
			return err
		}
	}
	// 容器先投影，再读取当前背景，最后绘制自身填充和子项。
	behind = append(behind, backdrop...)
	if s.container() {
		b.frame.Draws = append(b.frame.Draws, inner...)
	} else if len(inner) > 0 {
		index := slices.IndexFunc(s.own, func(draw figrender.Draw) bool { return draw.ShadowStroke })
		if index < 0 {
			index = len(s.own)
		}
		if isolate {
			inner = append(inner, endGroup)
		}
		b.frame.Draws = slices.Insert(b.frame.Draws, start+index, inner...)
		if isolate {
			behind = append(behind, figrender.Draw{Op: figrender.BeginOpacityGroup, ARGB: 0xff000000})
		}
	}
	b.frame.Draws = slices.Insert(b.frame.Draws, start, behind...)
	return nil
}
