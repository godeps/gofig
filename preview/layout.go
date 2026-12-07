package preview

import (
	"context"
	"fmt"
	"math"

	figcodec "github.com/godeps/gofig/codec"
	figrender "github.com/godeps/gofig/render"
)

// LayoutView 复用一次画布读取中的有效属性和派生位置。它不写回源图层。
type LayoutView struct {
	document       *figcodec.Document
	styles         *figcodec.StyleResolver
	renderer       *figrender.Renderer
	liveSourceText map[figcodec.ID]bool
	resolved       map[figcodec.ID]resolvedNode
	inputs         map[figcodec.ID]figcodec.Node
	measured       map[figcodec.ID]bool
	placed         map[figcodec.ID]placedNode
}

type placedNode struct {
	node figcodec.Node
	held [2]bool
	yoga bool
}

type resolvedNode struct {
	node        figcodec.Node
	textChanged bool
}

// NewLayoutView 创建预览、工具读取和导出共用的布局视图。文档编辑后重新创建。
func NewLayoutView(doc *figcodec.Document, renderer *figrender.Renderer) *LayoutView {
	return &LayoutView{document: doc, styles: figcodec.NewStyleResolver(doc), renderer: renderer,
		resolved: make(map[figcodec.ID]resolvedNode), inputs: make(map[figcodec.ID]figcodec.Node), measured: make(map[figcodec.ID]bool),
		placed: make(map[figcodec.ID]placedNode), liveSourceText: make(map[figcodec.ID]bool)}
}

// Node 返回图层的有效值及自动布局位置。
func (v *LayoutView) Node(ctx context.Context, id figcodec.ID) (figcodec.Node, error) {
	source, found := v.document.Node(id)
	if !found {
		return source, fmt.Errorf("FIG 图层不存在: %s", id)
	}
	if source.HasParent {
		if _, err := v.geometryAt(ctx, source.Parent); err != nil {
			return source, err
		}
	}
	return v.measure(ctx, source)
}

func (v *LayoutView) geometryAt(ctx context.Context, id figcodec.ID) (figcodec.Node, error) {
	source, found := v.document.Node(id)
	if !found {
		return source, fmt.Errorf("FIG 图层不存在: %s", id)
	}
	if source.HasParent {
		if _, err := v.geometryAt(ctx, source.Parent); err != nil {
			return source, err
		}
	}
	return v.measureLayout(ctx, source)
}

// ReflowInput 求参与源布局写回的尺寸、可见性和排版输入。
func (v *LayoutView) ReflowInput(ctx context.Context, node figcodec.Node) (figcodec.Node, error) {
	entry, err := v.resolve(ctx, node, node, nil, nil, 1)
	return entry.node, err
}

// WorldTransform 返回图层的有效变换和祖先的可见性。
func (v *LayoutView) WorldTransform(ctx context.Context, id figcodec.ID) ([6]float32, bool, error) {
	matrix := [6]float32{1, 0, 0, 0, 1, 0}
	visible := true
	for {
		node, err := v.geometryAt(ctx, id)
		if err != nil {
			return matrix, false, err
		}
		// 内部页面只阻止整页绘制，明确选择其源图层时仍可预览。
		if node.Kind != "CANVAS" || !node.Internal {
			visible = visible && node.Visible && !node.Internal && node.Opacity > 0
		}
		transform, _ := node.SceneAffineTransform()
		matrix = multiply(transform, matrix)
		if !node.HasParent {
			return matrix, visible, nil
		}
		id = node.Parent
	}
}

func (v *LayoutView) resolve(ctx context.Context, node, source figcodec.Node, scope *figcodec.VariableScope, skip func(string) bool, scale float32) (resolvedNode, error) {
	return v.resolvePlacement(ctx, node, source, scope, skip, scale, nil)
}

func (v *LayoutView) resolvePlacement(ctx context.Context, node, source figcodec.Node, scope *figcodec.VariableScope, skip func(string) bool, scale float32, placement *figcodec.InstanceOccurrence) (resolvedNode, error) {
	var err error
	sourceScope := scope == nil
	if node.Kind == "TEXT" {
		node, err = v.styles.TextNode(ctx, node)
		if err != nil {
			return resolvedNode{}, err
		}
	}
	if !source.HasPropertyVariables() {
		return resolvedNode{node: node}, nil
	}
	resolver, err := v.styles.Variables(ctx, nil)
	if err != nil {
		return resolvedNode{}, err
	}
	entries, err := resolver.Entries(ctx, source)
	if err != nil || len(entries) == 0 {
		return resolvedNode{node: node}, err
	}
	if scope == nil {
		scope, err = resolver.Scope(ctx, node.ID)
		if err != nil {
			return resolvedNode{}, err
		}
	}
	const corner = "CORNER_RADIUS"
	radius := entries[corner]
	savedVectorRadius := sourceScope && node.Kind == "VECTOR" && (radius["dataType"] == "ALIAS" || radius["dataType"] == "EXPRESSION") &&
		(skip == nil || !skip(corner))
	if savedVectorRadius {
		if err := v.styles.CheckSavedVectorCornerBinding(ctx, node, scope, radius); err != nil {
			return resolvedNode{}, fmt.Errorf("图层 %s: %w", node.ID, err)
		}
	}
	input := node
	if entries["FONT_STYLE"] != nil && (skip == nil || !skip("FONT_STYLE")) {
		input, err = v.styles.BoundTextStyleBase(ctx, node, entries["FONT_STYLE"], scope)
		if err != nil {
			return resolvedNode{}, err
		}
	}
	effective, err := scope.ApplyScaledPropertyVariables(input, entries, func(field string) bool {
		return deferredProperty(field) || savedVectorRadius && field == corner || skip != nil && skip(field)
	}, scale)
	if err != nil {
		return resolvedNode{}, fmt.Errorf("图层 %s: %w", node.ID, err)
	}
	if sourceScope && node.Kind == "TEXT" && (skip == nil || !skip("FONT_STYLE")) {
		effective, err = v.styles.KeepSourceTextRunFace(ctx, node, effective, entries["FONT_STYLE"], scope)
		if err != nil {
			return resolvedNode{}, fmt.Errorf("图层 %s: %w", node.ID, err)
		}
	}
	changed := node.Kind == "TEXT" && (node.Text != effective.Text || figcodec.TypographyChanged(node, effective))
	if changed && node.Text == effective.Text && node.Width == effective.Width {
		preserved, err := v.styles.TextRunsKeepTypography(ctx, node, effective, scope)
		if err != nil {
			return resolvedNode{}, err
		}
		changed = !preserved
	}
	if changed || node.Kind == "TEXT" && node.Width != effective.Width {
		if err := v.document.CheckVariableText(ctx, node.ID); err != nil {
			return resolvedNode{}, err
		}
		if result, ok := v.storedPlacedFamily(ctx, node, effective, placement, scope); ok {
			return result, nil
		}
		if effective.TextFormat.AutoResize == "WIDTH_AND_HEIGHT" || effective.TextFormat.AutoResize == "HEIGHT" {
			if v.renderer == nil {
				return resolvedNode{}, fmt.Errorf("FIG 图层 %s 的文字变量需要 Skia 重测自动尺寸", node.ID)
			}
			measured, err := MeasureTextSize(ctx, v.renderer, scaleTextMetrics(effective, scale))
			if err != nil {
				return resolvedNode{}, err
			}
			effective.Width, effective.Height = measured.Width, measured.Height
		}
	}
	return resolvedNode{node: effective, textChanged: changed}, nil
}

func deferredProperty(field string) bool {
	switch field {
	case "WIDTH", "HEIGHT", "MIN_WIDTH", "MIN_HEIGHT", "MAX_WIDTH", "MAX_HEIGHT", "X_POSITION", "Y_POSITION", "OPACITY", "VISIBLE", "CORNER_RADIUS", "STROKE_WEIGHT",
		"STACK_SPACING", "STACK_COUNTER_SPACING", "STACK_PADDING_TOP", "STACK_PADDING_RIGHT", "STACK_PADDING_BOTTOM", "STACK_PADDING_LEFT",
		"TEXT_DATA", "FONT_FAMILY", "FONT_STYLE", "FONT_SIZE", "LINE_HEIGHT", "LETTER_SPACING",
		"RECTANGLE_TOP_LEFT_CORNER_RADIUS", "RECTANGLE_TOP_RIGHT_CORNER_RADIUS", "RECTANGLE_BOTTOM_LEFT_CORNER_RADIUS", "RECTANGLE_BOTTOM_RIGHT_CORNER_RADIUS",
		"BORDER_TOP_WEIGHT", "BORDER_RIGHT_WEIGHT", "BORDER_BOTTOM_WEIGHT", "BORDER_LEFT_WEIGHT":
		return false
	default:
		return true
	}
}

func (v *LayoutView) checkRenderBindings(ctx context.Context, node figcodec.Node, scope *figcodec.VariableScope) error {
	if !node.HasPropertyVariables() {
		return nil
	}
	variables, err := v.styles.Variables(ctx, nil)
	if err != nil {
		return err
	}
	entries, err := variables.Entries(ctx, node)
	if err != nil {
		return err
	}
	if scope == nil {
		scope, err = variables.Scope(ctx, node.ID)
		if err != nil {
			return err
		}
	}
	_, err = scope.ApplyPropertyVariables(node, entries, func(field string) bool { return !deferredProperty(field) })
	return err
}

// Opening a document in the editor remeasures ordinary auto-sized text before laying out
// its ancestors. Reuse the recorded paths for unsupported typography, missing faces and
// fixed boxes; never write derived opening geometry into the editable FIG.
func (v *LayoutView) refreshSourceText(ctx context.Context, source figcodec.Node) (figcodec.Node, error) {
	n, err := v.styles.TextNode(ctx, source)
	if err != nil {
		return source, err
	}
	if n.Text == "" || n.TextFormat.Truncate || n.ArchivedFontLayoutError() != nil || !v.renderer.HasFontFamily(n.FontFamily) {
		return source, nil
	}
	data, derived, err := v.document.TextData(ctx, n.ID)
	if err != nil {
		return source, err
	}
	if figcodec.RequiresPlacedTextDrawing(data) {
		return source, nil
	}
	// An archived placed or curved glyph, a special text feature, or an unhandled
	// paragraph keeps its original geometry. Only straightforward authored text is refreshed.
	if err := figcodec.CheckComponentTextData(figcodec.PlacedTextParagraphs(data)); err != nil {
		return source, nil
	}
	glyphs, _ := derived["glyphs"].([]any)
	if len(glyphs) == 0 {
		return source, nil
	}
	for _, item := range glyphs {
		glyph, _ := item.(map[string]any)
		if rotation, _ := glyph["rotation"].(float32); rotation != 0 {
			return source, nil
		}
	}
	fresh, err := MeasureTextSize(ctx, v.renderer, n)
	if err != nil {
		if ctx.Err() != nil {
			return source, ctx.Err()
		}
		return source, nil
	}
	if n.TextFormat.AutoResize == "WIDTH_AND_HEIGHT" {
		fresh.Width = float32(math.Ceil(float64(fresh.Width)))
	}
	fresh.Height = float32(math.Ceil(float64(fresh.Height)))
	baselines, _ := derived["baselines"].([]any)
	if fresh.Width == n.Width && fresh.Height == n.Height && len(baselines) == 0 {
		return source, nil
	}
	v.liveSourceText[n.ID] = true
	source.Width, source.Height = fresh.Width, fresh.Height
	return source, nil
}

// 同级图层只提供布局输入。其圆角、边框等绘制变量由真正预览该图层时解析。
func (v *LayoutView) layoutInput(ctx context.Context, source figcodec.Node) (figcodec.Node, error) {
	if cached, found := v.inputs[source.ID]; found {
		return cached, nil
	}
	if !source.HasPropertyVariables() {
		if source.Kind != "TEXT" || v.renderer == nil || !source.Visible || source.Internal ||
			(source.TextFormat.AutoResize != "WIDTH_AND_HEIGHT" && source.TextFormat.AutoResize != "HEIGHT") {
			return source, nil
		}
		node, err := v.refreshSourceText(ctx, source)
		if err != nil {
			return source, err
		}
		v.inputs[source.ID] = node
		return node, nil
	}
	entry, err := v.resolve(ctx, source, source, nil, func(field string) bool {
		switch field {
		case "WIDTH", "HEIGHT", "MIN_WIDTH", "MIN_HEIGHT", "MAX_WIDTH", "MAX_HEIGHT", "X_POSITION", "Y_POSITION", "VISIBLE", "OPACITY",
			"STACK_SPACING", "STACK_COUNTER_SPACING", "STACK_PADDING_TOP", "STACK_PADDING_RIGHT", "STACK_PADDING_BOTTOM", "STACK_PADDING_LEFT":
			return false
		case "TEXT_DATA", "FONT_FAMILY", "FONT_STYLE", "FONT_SIZE", "LINE_HEIGHT", "LETTER_SPACING":
			return source.Kind != "TEXT" || source.TextFormat.AutoResize != "HEIGHT" && source.TextFormat.AutoResize != "WIDTH_AND_HEIGHT"
		default:
			return true
		}
	}, 1)
	if err == nil {
		v.inputs[source.ID] = entry.node
	}
	return entry.node, err
}

func (v *LayoutView) measure(ctx context.Context, source figcodec.Node) (figcodec.Node, error) {
	geometry, err := v.measureLayout(ctx, source)
	if err != nil || source.Internal || !source.HasPropertyVariables() {
		return geometry, err
	}
	entry, cached := v.resolved[source.ID]
	if !cached {
		entry, err = v.resolve(ctx, source, source, nil, nil, 1)
		if err != nil {
			return source, err
		}
		v.resolved[source.ID] = entry
	}
	node := entry.node
	node.Width, node.Height, node.Transform = geometry.Width, geometry.Height, geometry.Transform
	return node, nil
}

func (v *LayoutView) measureLayout(ctx context.Context, source figcodec.Node) (figcodec.Node, error) {
	if err := ctx.Err(); err != nil {
		return figcodec.Node{}, err
	}
	if source.Internal {
		return source, nil
	}
	placement, ok := v.placed[source.ID]
	node := placement.node
	if !ok {
		var err error
		node, err = v.layoutInput(ctx, source)
		if err != nil {
			return source, err
		}
	}
	sourceChildren := v.document.SceneSourceChildren(node)
	if v.measured[node.ID] || !node.Visible || node.Internal {
		return node, nil
	}
	if node.Kind == "INSTANCE" && len(sourceChildren) == 0 {
		// 有主组件的实例沿用放置后的布局。失去主组件的放置按空容器测量，
		// 这样外层自动布局也能使用它的实际 HUG 尺寸。
		if v.renderer == nil || !isStack(node.Stack) {
			return node, nil
		}
		root, err := v.document.InstancePlacementRoot(ctx, node)
		if err != nil || root.Definition != (figcodec.ID{}) {
			return node, nil
		}
		empty := root.Layer
		empty.Kind = "FRAME"
		empty.Children = nil
		size, _, err := v.document.MeasureStack(ctx, empty, nil, placement.held)
		if err != nil {
			return node, err
		}
		node.Width, node.Height = size.Width, size.Height
		placement.node = node
		v.placed[node.ID], v.measured[node.ID] = placement, true
		return node, nil
	}
	if !isStack(node.Stack) {
		if len(sourceChildren) == 0 {
			return node, nil
		}
		if err := v.placeConstrained(ctx, source, node, placement.yoga); err != nil {
			return node, err
		}
		v.measured[node.ID] = true
		return node, nil
	}
	children := make([]figcodec.Node, 0, len(sourceChildren))
	// 发布版可只保存换行容器的布局参数而保留旧子坐标，打开时按实际行距重新排布。
	changed := v.renderer != nil && node.Stack.Wrap && node.Stack.AlignContent == "SPACE_BETWEEN" ||
		node.Width != source.Width || node.Height != source.Height || !node.Stack.Equal(source.Stack) ||
		!node.SizeLimits.Equal(source.SizeLimits)
	for _, id := range sourceChildren {
		child, _ := v.document.Node(id)
		if child.LayoutAbsolute {
			continue
		}
		effective, err := v.measureLayout(ctx, child)
		if err != nil {
			return node, err
		}
		changed = changed || effective.Visible != child.Visible ||
			effective.Visible && (effective.Width != child.Width || effective.Height != child.Height ||
				effective.Transform != child.Transform || !effective.SizeLimits.Equal(child.SizeLimits))
		children = append(children, effective)
	}
	if changed {
		var err error
		node, err = v.place(ctx, node, children, placement)
		if err != nil {
			return node, err
		}
		if err := v.placeConstrained(ctx, source, node, true); err != nil {
			return node, err
		}
	}
	v.measured[node.ID] = true
	return node, nil
}

// 任一变化的限制接触保存尺寸时，旧放置不足以证明当前布局。
func sizeLimitNeedsReflow(before, after figcodec.Node, active func(string) bool) bool {
	a, b := before.SizeLimits, after.SizeLimits
	changed := func(field string, old, next *float32, size float32, maximum bool) bool {
		if active != nil && !active(field) || old == next || old != nil && next != nil && *old == *next {
			return false
		}
		touches := func(limit *float32) bool {
			return limit != nil && (maximum && size >= *limit || !maximum && size <= *limit)
		}
		return touches(old) || touches(next)
	}
	return changed("MIN_WIDTH", a.MinWidth, b.MinWidth, after.Width, false) ||
		changed("MIN_HEIGHT", a.MinHeight, b.MinHeight, after.Height, false) ||
		changed("MAX_WIDTH", a.MaxWidth, b.MaxWidth, after.Width, true) ||
		changed("MAX_HEIGHT", a.MaxHeight, b.MaxHeight, after.Height, true)
}

func (v *LayoutView) place(ctx context.Context, node figcodec.Node, children []figcodec.Node, assigned placedNode) (figcodec.Node, error) {
	size, placements, err := v.document.MeasureStack(ctx, node, children, assigned.held)
	if err != nil {
		return node, fmt.Errorf("图层 %s 自动布局: %w", node.ID, err)
	}
	if assigned.yoga && (node.Width != size.Width || node.Height != size.Height) {
		return node, fmt.Errorf("FIG 图层 %s 的嵌套布局需要联合计算内容尺寸", node.ID)
	}
	for _, child := range children {
		if p, found := placements[child.ID]; found && child.Width != p.Width && child.Kind == "TEXT" &&
			(child.TextFormat.AutoResize == "WIDTH_AND_HEIGHT" || child.TextFormat.AutoResize == "HEIGHT") {
			return node, fmt.Errorf("FIG 图层 %s 的自动布局需要联合测量文字宽度", child.ID)
		}
	}
	node.Width, node.Height = size.Width, size.Height
	assigned.node = node
	v.placed[node.ID] = assigned
	for _, child := range children {
		p, found := placements[child.ID]
		if !found {
			continue
		}
		sizeChanged := child.Width != p.Width || child.Height != p.Height
		child.Transform[2], child.Transform[5], child.Width, child.Height = p.X, p.Y, p.Width, p.Height
		v.placed[child.ID] = placedNode{node: child, held: p.Held, yoga: true}
		if sizeChanged {
			// 父容器伸展后，子容器使用分配后的尺寸重排自己的子项。
			delete(v.measured, child.ID)
		}
	}
	return node, nil
}

func (v *LayoutView) placeConstrained(ctx context.Context, source, node figcodec.Node, fromLayout bool) error {
	before, after := [2]float32{source.Width, source.Height}, [2]float32{node.Width, node.Height}
	if before == after {
		return nil
	}
	for _, id := range v.document.SceneSourceChildren(node) {
		child, _ := v.document.Node(id)
		if isStack(node.Stack) && !child.LayoutAbsolute {
			continue
		}
		child, err := v.layoutInput(ctx, child)
		if err != nil {
			return err
		}
		placed, err := figcodec.PlaceSourceChild(child, before, after, fromLayout)
		if err != nil {
			return err
		}
		v.placed[id] = placedNode{node: placed}
		delete(v.measured, id)
	}
	return nil
}

func isStack(layout figcodec.StackLayout) bool {
	return layout.Direction != "" && layout.Direction != "NONE"
}

// MeasureTextSize 使用当前字体和变量后的单样式文字重新计算自动尺寸。
func MeasureTextSize(ctx context.Context, renderer *figrender.Renderer, node figcodec.Node) (figcodec.Node, error) {
	return measureTextDraw(ctx, renderer, node, TextDraw(node))
}

// MeasureTextSize 用与画布一致的有效字符样式重算源图层自动尺寸。
func (v *LayoutView) MeasureTextSize(ctx context.Context, node figcodec.Node) (figcodec.Node, error) {
	source, derived, err := v.document.TextData(ctx, node.ID)
	if err != nil {
		return node, err
	}
	liveList := figcodec.LiveList(source, derived)
	if liveList && node.TextFormat.AutoResize != "HEIGHT" && node.TextFormat.AutoResize != "WIDTH_AND_HEIGHT" {
		return node, nil
	}
	if !liveList && !figcodec.HasTextRuns(source) {
		return MeasureTextSize(ctx, v.renderer, node)
	}
	fills, err := v.styles.Paints(ctx, node.ID, false)
	if err != nil {
		return node, err
	}
	strokes, err := v.styles.Paints(ctx, node.ID, true)
	if err != nil {
		return node, err
	}
	return v.measureInlineTextSize(ctx, node, source, derived, fills, strokes)
}

// MeasureOccurrenceInlineText 用放置的新字符样式和段落测量自动尺寸。
func (v *LayoutView) MeasureOccurrenceInlineText(ctx context.Context, node figcodec.Node, data map[string]any) (figcodec.Node, error) {
	// 画笔不参与尺寸计算；保存前仍用实际的实例画笔和作用域验证绘制。
	measured, err := v.measureInlineTextSize(ctx, node, data, nil, nil, nil)
	if err != nil {
		return node, err
	}
	if measured.Width == 0 {
		// 清空文字时保留原有宽度，避免把空的放置折叠为不可选的点。
		measured.Width = node.Width
	} else if node.TextFormat.AutoResize == "WIDTH_AND_HEIGHT" {
		measured.Width = float32(math.Ceil(float64(measured.Width)))
	}
	measured.Height = float32(math.Ceil(float64(measured.Height)))
	return measured, nil
}

func (v *LayoutView) measureInlineTextSize(ctx context.Context, node figcodec.Node, source, derived map[string]any,
	fills, strokes []figcodec.Paint,
) (figcodec.Node, error) {
	if figcodec.LiveList(source, derived) {
		if node.TextFormat.AutoResize != "HEIGHT" && node.TextFormat.AutoResize != "WIDTH_AND_HEIGHT" {
			return node, nil
		}
		_, width, height, err := v.liveList(ctx, node, source, derived, fills, strokes, nil)
		if err != nil {
			return node, err
		}
		if node.TextFormat.AutoResize == "WIDTH_AND_HEIGHT" {
			if node.HangingList {
				width = float32(math.Ceil(float64(width)))
			}
			node.Width = width
		}
		if node.HangingList {
			height = float32(math.Ceil(float64(height)))
		}
		node.Height = height
		return node, nil
	}
	if !figcodec.HasTextRuns(source) {
		return MeasureTextSize(ctx, v.renderer, node)
	}
	if err := v.document.CheckNativeTextRuns(ctx, node, source, derived); err != nil {
		return node, err
	}
	ranges, styles, err := v.styles.NativeTextRuns(ctx, node, source, derived, nil)
	if err != nil {
		return node, err
	}
	if err := validateLiveTextRuns(node.ID, ranges, styles); err != nil {
		return node, err
	}
	paints, err := v.styles.TextRunPaints(ctx, node.ID, styles, defaultTextFills(fills), strokes, nil)
	if err != nil {
		return node, err
	}
	return measureTextDraw(ctx, v.renderer, node, styledTextDraw(node, ranges, styles, paints, 1))
}

func measureTextDraw(ctx context.Context, renderer *figrender.Renderer, node figcodec.Node, draw figrender.Draw) (figcodec.Node, error) {
	if err := node.ArchivedFontLayoutError(); err != nil && node.Text != "" && len(draw.FontAxes) == 0 && (draw.NamedPostScript == "" || draw.NamedPostScript != node.NamedOpticalFace()) {
		return node, fmt.Errorf("图层 %s 自动尺寸: %w", node.ID, err)
	}
	limit := node.Width
	switch node.TextFormat.AutoResize {
	case "HEIGHT":
	case "WIDTH_AND_HEIGHT":
		limit = 1e6
	default:
		return node, nil
	}
	if renderer == nil {
		return node, fmt.Errorf("FIG 图层 %s 需要 Skia 测量文字", node.ID)
	}
	if draw.Characters == "" {
		draw.Characters = " "
	}
	width, height, ok := renderer.MeasureTextBox(ctx, draw, limit)
	if !ok {
		return node, fmt.Errorf("无法排版 FIG 文字图层 %s", node.ID)
	}
	if node.TextFormat.AutoResize == "WIDTH_AND_HEIGHT" {
		if node.Text == "" {
			width = 0
		}
		// CanvasKit 返回 CSS 像素的向上取整尺寸；小数字宽直接交回段落会把末词折到下一行。
		node.Width = float32(math.Ceil(float64(width)))
	}
	node.Height = float32(math.Ceil(float64(height)))
	return node, nil
}
