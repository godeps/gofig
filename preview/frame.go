// Package preview 将 FIG 记录转换为原生预览绘制操作。
package preview

import (
	"context"
	"fmt"
	"math"
	"slices"

	"golang.org/x/text/unicode/bidi"

	figcodec "github.com/godeps/gofig/codec"
	figrender "github.com/godeps/gofig/render"
)

// Viewport 描述绘制坐标系中的区域和输出像素尺寸。
type Viewport struct {
	Bounds        figcodec.Bounds
	Width, Height int
}

// Frame 收集所选页面或图层的绘制操作。
func Frame(ctx context.Context, document *figcodec.Document, id figcodec.ID, viewport Viewport) (figrender.Frame, error) {
	return SelectionFrame(ctx, document, []figcodec.ID{id}, viewport)
}

// SelectionFrame 将指定图层按页面坐标合成到同一视口。
func SelectionFrame(ctx context.Context, document *figcodec.Document, ids []figcodec.ID, viewport Viewport) (figrender.Frame, error) {
	return NewLayoutView(document, nil).SelectionFrame(ctx, ids, viewport)
}

// SelectionFrame 绘制有效布局视图中的指定图层。
func (v *LayoutView) SelectionFrame(ctx context.Context, ids []figcodec.ID, viewport Viewport) (figrender.Frame, error) {
	return v.ScopedSelectionFrame(ctx, ids, nil, false, viewport)
}

// ScopedSelectionFrame 绘制指定图层，并将指定的实例限制到选中的放置路径。
// 单独导出一个实例后代时，视口使用该后代父层的坐标轴。
func (v *LayoutView) ScopedSelectionFrame(ctx context.Context, ids []figcodec.ID, paths OccurrencePaths, isolated bool, viewport Viewport) (figrender.Frame, error) {
	if !validViewport(viewport) {
		return figrender.Frame{}, fmt.Errorf("无效的 FIG 预览范围")
	}
	document, err := v.document.ResolvedBooleanEdits(ctx)
	if err != nil {
		return figrender.Frame{}, err
	}
	if document != v.document {
		v = NewLayoutView(document, v.renderer)
	}
	xScale := float32(viewport.Width) / viewport.Bounds.Width
	yScale := float32(viewport.Height) / viewport.Bounds.Height
	root := [6]float32{xScale, 0, -viewport.Bounds.X * xScale, 0, yScale, -viewport.Bounds.Y * yScale}
	build := frameBuilder{
		doc: document, images: make(map[string][]byte), styles: v.styles, layout: v,
		occurrencePaths: paths, isolateOccurrence: isolated,
		frame: figrender.Frame{Width: viewport.Width, Height: viewport.Height, BackgroundARGB: 0xffffffff},
	}
	if err := build.walkSelected(ctx, ids, root); err != nil {
		return figrender.Frame{}, err
	}
	return build.frame, nil
}

func (b *frameBuilder) walkSelected(ctx context.Context, ids []figcodec.ID, root [6]float32) error {
	var masks paintMasks
	var maskParent figcodec.ID
	var maskHasParent bool
	for _, id := range ids {
		node, found := b.doc.Node(id)
		if !found {
			return fmt.Errorf("预览图层不存在: %s", id)
		}
		// 选区可能跨容器，同级蒙版不能作用到另一个父节点。
		if maskParent != node.Parent || maskHasParent != node.HasParent {
			masks.finish(b)
			maskParent, maskHasParent = node.Parent, node.HasParent
		}
		if b.doc.IsBooleanOperand(node.ID) {
			continue
		}
		parent := identityTransform
		if node.HasParent {
			transform, visible, err := b.layout.WorldTransform(ctx, node.Parent)
			if err != nil {
				return err
			}
			if !visible {
				continue
			}
			parent = transform
		}
		if paths := b.occurrencePaths[id]; len(paths) != 0 {
			if err := b.visitScopedInstance(ctx, node, root, parent, paths); err != nil {
				return err
			}
			continue
		}
		if err := b.visit(ctx, node, multiply(root, parent), &masks); err != nil {
			return err
		}
	}
	masks.finish(b)
	return b.checkDrawLimit(0)
}

// CheckInstanceDrawing 验证放置的实例或需要原生字体的源文字实际使用的绘制指令。
// 组件库实例可能位于隐藏页面，其外层页面的可见性不能代替对放置本身的检查。
func (v *LayoutView) CheckInstanceDrawing(ctx context.Context, id figcodec.ID) error {
	document, err := v.document.ResolvedBooleanEdits(ctx)
	if err != nil {
		return err
	}
	if document != v.document {
		v = NewLayoutView(document, v.renderer)
	}
	node, err := v.Node(ctx, id)
	if err != nil {
		return err
	}
	b := frameBuilder{doc: document, layout: v, styles: v.styles, images: make(map[string][]byte)}
	var masks paintMasks
	identity := [6]float32{1, 0, 0, 0, 1, 0}
	switch node.Kind {
	case "INSTANCE":
		if err := b.visitInstance(ctx, node, identity, &masks); err != nil {
			return err
		}
	case "TEXT", "STICKY", "SHAPE_WITH_TEXT", "CONNECTOR":
		if err := b.visit(ctx, node, identity, &masks); err != nil {
			return err
		}
	default:
		return fmt.Errorf("图层 %s 不是实例或文字", id)
	}
	masks.finish(&b)
	return b.checkDrawLimit(0)
}

func validViewport(v Viewport) bool {
	for _, value := range [...]float32{v.Bounds.X, v.Bounds.Y, v.Bounds.Width, v.Bounds.Height} {
		if math.IsNaN(float64(value)) || math.IsInf(float64(value), 0) {
			return false
		}
	}
	return v.Width > 0 && v.Height > 0 && v.Bounds.Width > 0 && v.Bounds.Height > 0
}

type frameBuilder struct {
	doc                *figcodec.Document
	images             map[string][]byte
	frame              figrender.Frame
	maskDraws          int
	maskSource         bool
	styles             *figcodec.StyleResolver
	layout             *LayoutView
	shadowCapture      *[]shadowNode
	geometry           GeometryVisitor
	occurrencePaths    OccurrencePaths
	isolateOccurrence  bool
	selectionViewport  [6]float32
	geometryPageParent *[6]float32
	patternStack       map[figcodec.ID]bool
	patternDraws       int
}

var identityTransform = [6]float32{1, 0, 0, 0, 1, 0}

func (b *frameBuilder) visit(ctx context.Context, node figcodec.Node, parent [6]float32, siblings *paintMasks) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	var err error
	node, err = b.layout.measure(ctx, node)
	if err != nil {
		return err
	}
	node.Transform, _ = node.SceneAffineTransform()
	if node.Kind == "INSTANCE" && !node.Internal {
		return b.visitInstance(ctx, node, parent, siblings)
	}
	return siblings.paint(b, node, func() error {
		if !node.Visible || node.Internal || node.Opacity <= 0 {
			return nil
		}
		transform := multiply(parent, node.Transform)
		return b.visitLayer(ctx, node, transform, parent, nil, nil, b.layout.resolved[node.ID].textChanged, func(masks *paintMasks) error {
			if node.Kind == "BOOLEAN_OPERATION" {
				return nil
			}
			for _, id := range b.doc.ChildrenInPaintOrder(node) {
				child, found := b.doc.Node(id)
				if !found {
					return fmt.Errorf("预览缺少子图层 %s", id)
				}
				if err := b.visit(ctx, child, transform, masks); err != nil {
					return err
				}
			}
			return nil
		})
	})
}

const maxFrameDraws = 200_000

func (b *frameBuilder) checkDrawLimit(additional int) error {
	if len(b.frame.Draws)+b.maskDraws+b.patternDraws+additional > maxFrameDraws {
		return fmt.Errorf("渲染操作数超限")
	}
	return nil
}

func (b *frameBuilder) visitLayer(ctx context.Context, node figcodec.Node, transform, parent [6]float32,
	occurrence *figcodec.InstanceOccurrence, scope *figcodec.VariableScope, textChanged bool, children func(*paintMasks) error) error {
	if err := b.layout.checkRenderBindings(ctx, node, scope); err != nil {
		return fmt.Errorf("绘制 FIG 图层 %s: %w", node.ID, err)
	}
	if node.Kind != "CONNECTOR" && node.HasCustomCorners() && !node.SupportsRectCorners() && (!node.IsPolygon() || node.IndependentCorners) {
		if occurrence != nil || node.SceneKind() != "VECTOR" {
			return fmt.Errorf("图层 %s 的独立或平滑圆角需要额外渲染能力", node.ID)
		}
		if err := b.styles.CheckSavedVectorSmoothing(ctx, node); err != nil {
			return fmt.Errorf("图层 %s: %w", node.ID, err)
		}
	}
	if err := node.SizingError(); err != nil {
		return err
	}
	var effects []figcodec.Effect
	var err error
	if occurrence == nil {
		effects, err = b.styles.Effects(ctx, node.ID)
	} else {
		effects, err = b.styles.OccurrenceEffects(ctx, *occurrence, scope)
	}
	if err != nil {
		return fmt.Errorf("图层 %s: %w", node.ID, err)
	}
	if b.geometry != nil {
		pageTransform := transform
		if b.geometryPageParent != nil {
			pageTransform = multiply(*b.geometryPageParent, transform)
		}
		return b.geometry(VisibleGeometry{
			Node: node, Transform: transform, PageTransform: pageTransform, Occurrence: occurrence, Effects: effects,
			scope: scope,
		}, func() error {
			return children(&paintMasks{})
		})
	}
	if len(effects) != 0 && (node.Kind == "DOCUMENT" || node.Kind == "CANVAS") {
		return fmt.Errorf("图层 %s 的 %s 类型不支持效果", node.ID, node.Kind)
	}
	drawingNode := node
	if kind, fallback := node.NativeFallbackKind(); fallback {
		drawingNode.Kind = kind
	}
	shape := shadowNode{node: drawingNode, transform: transform}
	shadows := (!node.IsMask || !shape.container() && node.Kind != "INSTANCE") && hasShadows(effects)
	backdrop := !node.IsMask && slices.ContainsFunc(effects, func(effect figcodec.Effect) bool {
		return effect.Kind == "BACKGROUND_BLUR" && effect.Radius > 0
	})
	if backdrop {
		clip, err := b.nodeClip(ctx, drawingNode, transform, occurrence)
		if err != nil {
			return fmt.Errorf("图层 %s 背景模糊轮廓: %w", node.ID, err)
		}
		shape.backdrop = &clip
	}

	blend, supported := figrender.ParseBlendMode(node.BlendMode)
	if !supported {
		return fmt.Errorf("图层 %s 的混合模式 %q 无效", node.ID, node.BlendMode)
	}
	if node.IsMask {
		// 蒙版源绘制在独立的透明层，使用默认混合模式。
		blend = 0
	}
	blur, blurred := layerBlur(effects)
	isolate := node.Opacity < 1 || blend != 0 || node.IsMask && blurred
	if isolate {
		group := figrender.Draw{
			Op: figrender.BeginOpacityGroup, Blend: blend, ARGB: argb(figcodec.Color{A: 1}, node.Opacity),
		}
		if node.IsMask {
			boundMaskOpacity(&group, node, parent, blur.Radius*2)
		}
		b.frame.Draws = append(b.frame.Draws, group)
	}
	if blurred {
		b.frame.Draws = append(b.frame.Draws, effectGroup(transform, blur, figrender.EffectBlur))
	}
	start := len(b.frame.Draws)
	if node.Kind != "CANVAS" && node.Kind != "DOCUMENT" && node.Kind != "GROUP" {
		if err := b.draw(ctx, drawingNode, transform, occurrence, scope, textChanged, true); err != nil {
			if occurrence != nil {
				return fmt.Errorf("绘制 FIG 实例图层 %s: %w", occurrence.Path, err)
			}
			return fmt.Errorf("绘制 FIG 图层 %s: %w", node.ID, err)
		}
	}
	parentCapture := b.shadowCapture
	if shadows || parentCapture != nil {
		shape.own = slices.Clone(b.frame.Draws[start:])
		b.shadowCapture = &shape.children
		defer func() { b.shadowCapture = parentCapture }()
	}
	// renderNodeContent draws raw FIG noise after the node's own strokes and
	// inner shadows, before its descendants. Outer/inner shadow silhouettes
	// are captured above and do not include these decorative samples.
	for _, effect := range effects {
		if effect.Noise == nil || node.Kind == "SECTION" || node.ComponentSet || node.Width == 0 || node.Height == 0 {
			continue
		}
		clip, err := b.nodeClip(ctx, drawingNode, transform, occurrence)
		if err != nil {
			return err
		}
		b.frame.Draws = append(b.frame.Draws, clip, figrender.Draw{
			Op: figrender.Noise, Transform: transform, Width: node.Width, Height: node.Height, Noise: effect.Noise,
		}, endGroup)
	}
	clips := node.ClipsContent && !node.UniformContainerFill() && len(node.Children) != 0
	if clips {
		b.frame.Draws = append(b.frame.Draws, shape.clip())
	}
	var masks paintMasks
	if err := children(&masks); err != nil {
		return err
	}
	masks.finish(b)
	if clips {
		b.frame.Draws = append(b.frame.Draws, figrender.Draw{Op: figrender.EndGroup})
	}
	if shadows || backdrop {
		if err := b.paintEffects(shape, effects, start); err != nil {
			return fmt.Errorf("图层 %s: %w", node.ID, err)
		}
	}
	if parentCapture != nil {
		*parentCapture = append(*parentCapture, shape)
	}
	if blurred {
		b.frame.Draws = append(b.frame.Draws, endGroup)
	}
	if isolate {
		b.frame.Draws = append(b.frame.Draws, endGroup)
	}
	return b.checkDrawLimit(0)
}

func (b *frameBuilder) draw(ctx context.Context, node figcodec.Node, transform [6]float32, occurrence *figcodec.InstanceOccurrence,
	scope *figcodec.VariableScope, textChanged, includeStrokes bool) error {
	var op figrender.Operation
	switch node.Kind {
	case "STICKY", "SHAPE_WITH_TEXT", "CONNECTOR":
		if !includeStrokes {
			return fmt.Errorf("图案源类型 %s 需要额外渲染能力", node.Kind)
		}
		return b.drawGeneratedFrame(ctx, node, transform, occurrence, scope)
	case "FRAME", "SECTION", "RECTANGLE", "ROUNDED_RECTANGLE", "SYMBOL":
		op = figrender.Rectangle
	case "ELLIPSE":
		op = figrender.Ellipse
	case "TEXT_PATH":
		if textChanged || occurrence != nil && (occurrence.TextChanged || occurrence.PropertyTextData != nil || slices.ContainsFunc(occurrence.Edits, hasSavedTextEdit)) {
			return fmt.Errorf("路径文字的字符或排版覆盖需要置换字形")
		}
		source, ok := b.doc.Node(node.ID)
		if !ok {
			return fmt.Errorf("路径文字源记录缺失")
		}
		glyphs, _, err := b.styles.CurvedTextDrawing(ctx, source)
		if err != nil {
			return err
		}
		fills, err := b.resolvedLayerPaints(ctx, node, occurrence, scope, false)
		if err != nil {
			return err
		}
		strokes, err := b.resolvedLayerPaints(ctx, node, occurrence, scope, true)
		if err != nil {
			return err
		}
		sx, sy := float32(1), float32(1)
		if source.Width > 0 && source.Height > 0 {
			sx, sy = node.Width/source.Width, node.Height/source.Height
		}
		transform = multiply(transform, [6]float32{sx, 0, 0, 0, sy, 0})
		if includeStrokes && node.HasStrokeWidth() && slices.ContainsFunc(strokes, visiblePaint) {
			paths, err := b.doc.Geometry(ctx, node.ID, true)
			if err != nil {
				return err
			}
			base := figrender.Draw{Op: figrender.Path, Transform: transform, Width: source.Width, Height: source.Height, ShadowStroke: true}
			if err = b.drawVectorPaints(ctx, node.ID, base, strokes, paths, [2]float64{1, 1}); err != nil {
				return err
			}
		}
		node.Kind = "TEXT"
		return b.drawTextOutlines(ctx, node, transform, glyphs, nil, fills)
	case "TEXT":
		op = figrender.Text
	case "REGULAR_POLYGON", "STAR":
		op = figrender.Path
	case "VECTOR", "LINE":
		return b.drawVector(ctx, node, transform, occurrence, scope, includeStrokes)
	case "BOOLEAN_OPERATION":
		return b.drawBoolean(ctx, node, transform, occurrence, scope, includeStrokes)
	default:
		return fmt.Errorf("该类型需要额外渲染能力: %s", node.Kind)
	}
	paints, err := b.resolvedLayerPaints(ctx, node, occurrence, scope, false)
	if err != nil {
		return err
	}
	sourcePaints := paints
	if op == figrender.Text {
		paints = defaultTextFills(paints)
	}
	if op == figrender.Text && !node.HasPropertyVariables() {
		node, err = b.styles.TextNode(ctx, node)
		if err != nil {
			return err
		}
	}
	if op == figrender.Text {
		if node.TextFormat.Appearance.Unsupported {
			return fmt.Errorf("unsupported decoration paint for text %s", node.ID)
		}
		source, derived, err := b.doc.TextData(ctx, node.ID)
		if err != nil {
			return err
		}
		if node.HasHangingList(source) && (textChanged || occurrence != nil && figcodec.LiveList(source, derived)) {
			return fmt.Errorf("悬挂列表的实例或文字变量覆盖需要段落级排版")
		}
		if occurrence != nil {
			handled, err := b.drawOccurrenceText(ctx, node, transform, source, paints, *occurrence, scope, textChanged)
			if handled || err != nil {
				return err
			}
		}
		if occurrence == nil && !textChanged && b.layout.shapesList(node, source, derived) {
			strokes, err := b.layerPaints(ctx, node.ID, nil, true)
			if err != nil {
				return err
			}
			return b.drawLiveList(ctx, node, transform, source, derived, sourcePaints, strokes, scope)
		}
		if figcodec.HasTextRuns(source) {
			return b.drawTextRuns(ctx, node, transform, source, derived, paints, occurrence, scope, textChanged)
		}
		if occurrence != nil {
			node = scaleTextMetrics(node, occurrence.Scale)
		}
		// 旧编辑器将路径文字改成普通文字后仍可能写入原路径。可用的原字体按当前字符排版。
		liveSource := occurrence == nil && (b.layout.liveSourceText[node.ID] ||
			(len(node.FontAxes) > 0 || node.HasVectorData && node.HasStrokeWidth() && node.ArchivedFontLayoutError() == nil) &&
				b.layout.renderer != nil && b.layout.renderer.HasFontFamily(node.FontFamily))
		if !textChanged && (occurrence == nil || !occurrence.TextChanged) && !liveSource {
			outlines, rects, err := b.doc.DecodeSourceTextDrawing(ctx, node, source, derived)
			if err != nil {
				return err
			}
			if len(outlines) != 0 {
				if occurrence != nil && occurrence.Scale != 1 {
					scale := occurrence.Scale
					transform = multiply(transform, [6]float32{scale, 0, 0, 0, scale, 0})
				}
				strokes, err := b.resolvedLayerPaints(ctx, node, occurrence, scope, true)
				if err != nil {
					return err
				}
				decorations := make([]figcodec.Bounds, 0, len(rects))
				for _, rect := range rects {
					if rect.StyleID != 0 {
						return fmt.Errorf("保存的文字装饰找不到字符样式 %d", rect.StyleID)
					}
					decorations = append(decorations, rect.Bounds)
				}
				if !figcodec.CanPaintSavedGlyphDrawing(node, paints, nil, decorations) {
					return fmt.Errorf("该文字的已保存轮廓需要额外绘制能力")
				}
				if err := b.drawTextOutlines(ctx, node, transform, outlines, decorations, paints); err != nil {
					return err
				}
				return b.drawStrokes(ctx, node, shapeDraw(node, transform, op, nil), strokes, occurrence)
			}
		}
		if err := node.ArchivedFontLayoutError(); err != nil && node.Text != "" {
			if node.NamedOpticalFace() == "" && len(node.FontAxes) == 0 {
				return fmt.Errorf("图层 %s 文字轮廓: %w", node.ID, err)
			}
			if err := b.checkNamedTextLayout(ctx, node, TextDraw(node)); err != nil {
				return err
			}
		}
	}
	var arc *figrender.EllipseArc
	if op == figrender.Ellipse && node.Arc != nil {
		arc = &figrender.EllipseArc{Start: node.Arc.Start, End: node.Arc.End, Inner: node.Arc.Inner}
	}
	var outline figcodec.OccurrenceOutline
	if occurrence != nil {
		outline = occurrence.FillOutline
	}
	var polygon figcodec.GeometryPath
	if node.IsPolygon() {
		polygon, err = node.PolygonOutline()
		if err != nil {
			return err
		}
	}
	for _, paint := range paints {
		if !paint.Visible || paint.Opacity <= 0 {
			continue
		}
		if len(outline.Paths) != 0 && paint.Kind != "IMAGE" {
			shape := figrender.Draw{Op: figrender.Path, Transform: transform, Width: node.Width, Height: node.Height}
			if err := b.drawVectorPaints(ctx, node.ID, shape, []figcodec.Paint{paint}, outline.Paths, outline.Scale); err != nil {
				return err
			}
			continue
		}
		blend, ok := figrender.ParseBlendMode(paint.BlendMode)
		if paint.Bound || !ok {
			return fmt.Errorf("该填充需要变量或混合模式渲染")
		}
		draw := shapeDraw(node, transform, op, arc)
		if op == figrender.Text {
			draw = TextDraw(node)
			draw.Transform = transform
			if err := b.setTextPaint(ctx, node.ID, &draw, paint); err != nil {
				return err
			}
			b.frame.Draws = append(b.frame.Draws, draw)
			if err := b.checkDrawLimit(0); err != nil {
				return err
			}
			continue
		}
		if node.UniformContainerFill() {
			draw.IndependentCorners, draw.CornerSmoothing, draw.CornerRadii = false, 0, [4]float32{}
		}
		if node.IsPolygon() {
			draw.Encoded = polygon.Commands
			draw.Radius, draw.CornerSmoothing = 0, 0
		}
		clippedImage := false
		switch paint.Kind {
		case "SOLID", "PATTERN", "NOISE", "CUSTOM":
			if err := b.applyShapePaint(ctx, node.ID, paint, &draw); err != nil {
				return err
			}
		case "IMAGE":
			if op != figrender.Rectangle && op != figrender.Ellipse && !node.IsPolygon() {
				return fmt.Errorf("该图片填充需要额外渲染能力")
			}
			if err := figcodec.CheckImagePaint(paint); err != nil {
				return err
			}
			switch paint.ImageMode {
			case "FIT":
				draw.ImageFit = figrender.ImageContain
			case "TILE":
				draw.ImageFit = figrender.ImageTile
			}
			if len(outline.Paths) != 0 {
				if len(outline.Paths) != 1 || outline.Paths[0].Style != 0 || len(outline.Paths[0].Commands) == 0 {
					return fmt.Errorf("图片填充的 fillGeometry 需要单一无区域样式的裁切路径")
				}
				path := outline.Paths[0]
				commands, err := figcodec.ScalePath(ctx, path.Commands, outline.Scale[0], outline.Scale[1])
				if err != nil {
					return err
				}
				b.frame.Draws = append(b.frame.Draws, figrender.Draw{
					Op: figrender.BeginClip, Transform: transform, Encoded: commands, EvenOdd: path.WindingRule == "EVENODD",
				})
				draw.Radius, draw.CornerSmoothing, draw.IndependentCorners, draw.Arc = 0, 0, false, nil
				clippedImage = true
			} else if node.IsPolygon() {
				clip := draw
				clip.Op = figrender.BeginClip
				b.frame.Draws = append(b.frame.Draws, clip)
				clippedImage = true
			}
			draw.Op = figrender.Image
			draw.ImageOval = op == figrender.Ellipse && !clippedImage
			draw.ImageGrayscale = paint.ImageAdjustments.Grayscale()
			draw.ImageColorManaged = paint.ImageColorManaged
			draw.ImageCrop, draw.ImageTurn, draw.ImageScale = paint.ImageTransform, paint.ImageRotation, paint.ImageScale
			if draw.Encoded, err = b.loadImage(ctx, paint.ImageHash); err != nil {
				return err
			}
			draw.ARGB = argb(figcodec.Color{A: 1}, paint.Opacity)
		case "GRADIENT_LINEAR", "GRADIENT_RADIAL", "GRADIENT_ANGULAR", "GRADIENT_DIAMOND":
			if paint.Gradient == nil {
				return fmt.Errorf("该渐变需要额外渲染能力")
			}
			draw.Gradient = gradientDraw(paint)
			draw.ARGB = 0xff000000
		default:
			return fmt.Errorf("该填充类型需要额外渲染能力: %s", paint.Kind)
		}
		setShadowPaint(&draw, paint)
		draw.Blend = blend
		b.frame.Draws = append(b.frame.Draws, draw)
		if clippedImage {
			b.frame.Draws = append(b.frame.Draws, endGroup)
		}
		if err := b.checkDrawLimit(0); err != nil {
			return err
		}
	}
	if !includeStrokes {
		return nil
	}
	strokes, err := b.resolvedLayerPaints(ctx, node, occurrence, scope, true)
	if err != nil {
		return err
	}
	return b.drawStrokes(ctx, node, shapeDraw(node, transform, op, arc), strokes, occurrence)
}

func scaleTextMetrics(node figcodec.Node, scale float32) figcodec.Node {
	node.FontSize *= scale
	node.TextFormat.Appearance.Thickness.Value *= scale
	node.TextFormat.Appearance.Offset.Value *= scale
	node.ParagraphSpacing *= scale
	node.ParagraphIndent *= scale
	if node.LineHeight.Unit == "PIXELS" {
		node.LineHeight.Value *= scale
	}
	if node.LetterSpacing.Unit == "PIXELS" {
		node.LetterSpacing.Value *= scale
	}
	return node
}

func shapeDraw(node figcodec.Node, transform [6]float32, op figrender.Operation, arc *figrender.EllipseArc) figrender.Draw {
	draw := figrender.Draw{
		Op: op, Transform: transform, Width: node.Width, Height: node.Height, Radius: node.Radius, Arc: arc,
		IndependentCorners: node.IndependentCorners, CornerSmoothing: node.CornerSmoothing,
	}
	if node.IndependentCorners {
		draw.CornerRadii = node.ResolvedCornerRadii()
	}
	return draw
}

func gradientDraw(paint figcodec.Paint) *figrender.Gradient {
	kind := figrender.GradientLinear
	switch paint.Kind {
	case "GRADIENT_RADIAL":
		kind = figrender.GradientRadial
	case "GRADIENT_ANGULAR":
		kind = figrender.GradientAngular
	case "GRADIENT_DIAMOND":
		kind = figrender.GradientDiamond
	}
	stops := make([]figrender.GradientStop, 0, len(paint.Gradient.Stops))
	for _, stop := range paint.Gradient.Stops {
		stops = append(stops, figrender.GradientStop{Position: stop.Position, ARGB: argb(stop.Color, paint.Opacity)})
	}
	return &figrender.Gradient{Kind: kind, Transform: paint.Gradient.Transform, Stops: stops}
}

// setTextPaint 把 FIG 文字颜料映射到 Skia 的真实字形前景，不改变其他图层的填充路径。
func (b *frameBuilder) setTextPaint(ctx context.Context, owner figcodec.ID, draw *figrender.Draw, paint figcodec.Paint) error {
	blend, ok := figrender.ParseBlendMode(paint.BlendMode)
	if paint.Bound || !ok {
		return fmt.Errorf("文字填充需要变量或混合模式渲染")
	}
	draw.Blend, draw.ARGB = blend, 0
	draw.Gradient, draw.PaintImage, draw.Pattern = nil, nil, nil
	draw.ImageFit, draw.ImageCrop = figrender.ImageFill, nil
	draw.ImageTurn, draw.ImageScale = 0, 0
	draw.ImageGrayscale, draw.ImageColorManaged = false, false
	switch paint.Kind {
	case "SOLID":
		draw.ARGB = argb(paint.Color, paint.Opacity)
	case "PATTERN", "NOISE", "CUSTOM":
		if err := b.applyShapePaint(ctx, owner, paint, draw); err != nil {
			return err
		}
		// 无源图案和噪点/自定义颜料即使回退为纯色，也沿用统一的段落前景。
		if draw.Pattern == nil {
			for i := range draw.TextRuns {
				draw.TextRuns[i].ARGB = draw.ARGB
			}
		}
	case "GRADIENT_LINEAR", "GRADIENT_RADIAL", "GRADIENT_ANGULAR", "GRADIENT_DIAMOND":
		if paint.Gradient == nil {
			return fmt.Errorf("文字渐变缺少锚点和变换")
		}
		draw.Gradient = gradientDraw(paint)
		draw.ARGB = 0xff000000
	case "IMAGE":
		if err := figcodec.CheckImagePaint(paint); err != nil {
			return err
		}
		switch paint.ImageMode {
		case "FIT":
			draw.ImageFit = figrender.ImageContain
		case "TILE":
			draw.ImageFit = figrender.ImageTile
		}
		var err error
		if draw.PaintImage, err = b.loadImage(ctx, paint.ImageHash); err != nil {
			return err
		}
		draw.ImageGrayscale = paint.ImageAdjustments.Grayscale()
		draw.ImageColorManaged = paint.ImageColorManaged
		draw.ImageCrop, draw.ImageTurn, draw.ImageScale = paint.ImageTransform, paint.ImageRotation, paint.ImageScale
		draw.ARGB = argb(figcodec.Color{R: 1, G: 1, B: 1, A: 1}, paint.Opacity)
	default:
		return fmt.Errorf("该文字填充类型需要额外渲染能力: %s", paint.Kind)
	}
	setShadowPaint(draw, paint)
	return nil
}

// TextDraw 返回原生文字的排版参数，供预览和确认可见尺寸共用。
func TextDraw(node figcodec.Node) figrender.Draw {
	format := node.TextFormat
	weight, italic := figcodec.RecordedFontFace(node.FontFamily, node.FontStyle, nil)
	return figrender.Draw{
		Op: figrender.Text, Transform: node.Transform, Width: node.Width, Height: node.Height,
		Characters: node.DisplayText(), FontFamily: node.FontFamily, NamedPostScript: node.NamedOpticalFace(), FontSize: node.FontSize, FontWeight: uint16(weight),
		FontItalic:   italic,
		FontFeatures: renderFontFeatures(node.FontFeatures),
		FontAxes:     renderFontAxes(node.FontAxes), DetachedOpticalSize: node.DetachedOpticalSize,
		TextAlign: format.Horizontal, TextValign: format.Vertical, TextRTL: rightToLeft(format.Direction, node.Text),
		Decoration: format.Decoration, DecorationPaint: decorationPaint(format), Truncate: format.Truncate, MaxLines: format.MaxLines,
		LineHeight: node.LineHeight.Pixels(node.FontSize), LetterSpacing: node.LetterSpacing.Pixels(node.FontSize),
		ParagraphSpacing: node.ParagraphSpacing, ParagraphIndent: node.ParagraphIndent,
	}
}

func renderFontAxes(source []figcodec.FontAxis) []figrender.FontAxis {
	if len(source) == 0 {
		return nil
	}
	out := make([]figrender.FontAxis, len(source))
	for i, axis := range source {
		out[i] = figrender.FontAxis(axis)
	}
	return out
}

func decorationPaint(format figcodec.TextFormat) figrender.DecorationPaint {
	a := format.Appearance
	return figrender.DecorationPaint{Style: a.Style, Color: argb(a.Color, 1), Thickness: a.Thickness.Value, Offset: a.Offset.Value, HasThickness: a.Thickness.Unit == "PIXELS", HasOffset: a.Offset.Unit == "PIXELS", HasColor: a.HasColor, Continuous: a.Continuous}
}

func renderFontFeatures(source []figcodec.FontFeature) []figrender.FontFeature {
	if len(source) == 0 {
		return nil
	}
	features := make([]figrender.FontFeature, len(source))
	for i, feature := range source {
		features[i] = figrender.FontFeature(feature)
	}
	return features
}

func rightToLeft(direction, text string) bool {
	switch direction {
	case "RTL":
		return true
	case "LTR":
		return false
	}
	for _, r := range text {
		properties, _ := bidi.LookupRune(r)
		switch properties.Class() {
		case bidi.R, bidi.AL:
			return true
		case bidi.L:
			return false
		}
	}
	return false
}

func (b *frameBuilder) loadImage(ctx context.Context, id string) ([]byte, error) {
	if data := b.images[id]; data != nil {
		return data, nil
	}
	data, err := b.doc.Image(ctx, id)
	if err != nil {
		return nil, err
	}
	b.images[id] = data
	return data, nil
}

func multiply(a, b [6]float32) [6]float32 {
	return [6]float32{
		a[0]*b[0] + a[1]*b[3], a[0]*b[1] + a[1]*b[4], a[0]*b[2] + a[1]*b[5] + a[2],
		a[3]*b[0] + a[4]*b[3], a[3]*b[1] + a[4]*b[4], a[3]*b[2] + a[4]*b[5] + a[5],
	}
}

func channel(value float32) uint32 {
	return uint32(math.Round(float64(min(max(0, value), 1) * 255)))
}

func argb(color figcodec.Color, opacity float32) uint32 {
	return channel(color.A*opacity)<<24 | channel(color.R)<<16 | channel(color.G)<<8 | channel(color.B)
}
