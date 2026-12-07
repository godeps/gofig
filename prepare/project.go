package prepare

import (
	"context"
	_ "embed"
	"encoding/base64"
	"encoding/json/v2"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"

	"github.com/godeps/gofig/bundle"
	figcodec "github.com/godeps/gofig/codec"
	"github.com/godeps/gofig/codec/kiwi"
	figrender "github.com/godeps/gofig/render"
)

//go:embed node-defaults.json
var defaultNodes []byte

// ErrUnsupported 表示当前 Go 投影无法保真生成指定 FIG 的准备包。
var ErrUnsupported = errors.New("Go 准备包暂不支持此 FIG 特性")

// ErrLargeScene 表示原稿需要独立的大稿队列处理。
var ErrLargeScene = errors.New("准备场景超出普通队列预算")

type preparedEntry [2]any

type projectionLayers struct {
	nodes  map[figcodec.ID]map[string]any
	stage  *projectionStage
	staged map[figcodec.ID]stagedLayer
}

type sceneProjection struct {
	document   *figcodec.Document
	rootView   string
	large      bool
	compact    bool
	nativeOnly bool
	values     *preparedVariables
	defaults   map[string]map[string]any
	projectionLayers
	componentCache    componentLayerCache
	componentDefs     *figcodec.ComponentDefinitionResolver
	effectBindings    map[string][]any
	checkDrawing      func(context.Context, figcodec.ID) error
	checkedDrawings   map[figcodec.ID]bool
	styles            *figcodec.StyleResolver
	styleDeps         map[figcodec.ID][]figcodec.ID
	sourceCornerRadii map[figcodec.ID][4]bool
	vectorSources     map[figcodec.ID]figcodec.VectorNetworkSource
	sourceLayouts     map[string]map[string]any
	nativeBlock       string
	diagnostics       int64
	pendingGenerated  map[figcodec.ID]bool
	generatedIDs      *importedNodeIDs
}

func project(ctx context.Context, document *figcodec.Document) (*sceneProjection, error) {
	return projectScene(ctx, document, nil, false, false)
}

func projectScene(ctx context.Context, document *figcodec.Document, stage *projectionStage, nativeOnly, large bool, roots ...figcodec.ID) (*sceneProjection, error) {
	return projectScopedScene(ctx, document, stage, nativeOnly, large, nil, roots...)
}

func projectScopedScene(ctx context.Context, document *figcodec.Document, stage *projectionStage, nativeOnly, large bool,
	check func(context.Context, figcodec.ID) error, roots ...figcodec.ID) (*sceneProjection, error) {
	scene, err := newSceneProjection(ctx, document)
	if err != nil {
		return nil, err
	}
	if check != nil {
		scene.checkDrawing, scene.checkedDrawings = check, make(map[figcodec.ID]bool)
	}
	ids := document.Nodes()
	scene.large, scene.nativeOnly = large, nativeOnly
	if !nativeOnly || len(roots) == 0 {
		if err := scene.checkSourceBudget(ids, nil); err != nil {
			return nil, err
		}
	}
	scene.stage = stage
	if stage != nil {
		scene.staged = make(map[figcodec.ID]stagedLayer)
		stage.defaults = scene.defaults
	}
	inside, err := scene.componentDefinitionLayers(ctx, ids)
	if err != nil {
		return nil, err
	}
	var scope map[figcodec.ID]bool
	if nativeOnly {
		if len(roots) == 0 {
			for _, page := range document.Pages() {
				node, _ := document.Node(page)
				if !node.Internal {
					roots = append(roots, page)
				}
			}
		}
		for _, root := range roots {
			if _, found := document.Node(root); !found || document.IsUnprojectedInstanceDescendant(root) {
				return nil, fmt.Errorf("%w: 原生范围缺少图层 %s", ErrUnsupported, root)
			}
		}
		planner := importedPageExpansion{ctx: ctx, expansion: &componentExpansion{scene: scene, nativeOnly: true}, references: make(map[figcodec.ID][]figcodec.ID)}
		if check != nil {
			if err := scene.findPlacedDrawingRoots(ctx, roots); err != nil {
				return nil, err
			}
		}
		scope, err = planner.pageScope(roots...)
		if err != nil {
			return nil, err
		}
		if err := scene.checkSourceBudget(ids, scope); err != nil {
			return nil, err
		}
	}
	var slotSources []figcodec.ID
	for _, id := range ids {
		if scope != nil {
			if _, needed := scope[id]; !needed {
				continue
			}
		}
		if _, resource := scene.values.index.Resource(id); resource {
			continue
		}
		if scope == nil && document.IsUnprojectedInstanceDescendant(id) {
			continue
		}
		node, _ := document.Node(id)
		if node.IsSlotContent {
			if parent, ok := document.Node(node.Parent); ok && parent.Kind == "CANVAS" {
				slotSources = append(slotSources, id)
			}
		}
		if large && node.Kind == "INSTANCE" {
			// 先保留源 ID 和节点预算。实例根在首次展开时再创建，避免积存所有待处理的根属性。
			scene.nodes[id] = nil
			continue
		}
		projected, err := scene.projectNode(ctx, node, false)
		if err != nil {
			return nil, fmt.Errorf("图层 %s: %w", id, err)
		}
		if nativeOnly && scene.nativeBlock != "" {
			return nil, fmt.Errorf("%w: 图层 %s 需要%s", ErrUnsupported, id, scene.nativeBlock)
		}
		if nativeOnly && node.Stack.Direction == "GRID" {
			if err := document.CheckGridLayout(ctx, id); err != nil {
				return nil, fmt.Errorf("%w: %w", ErrUnsupported, err)
			}
		}
		if inside[id] && node.Kind != "INSTANCE" {
			projected["componentId"] = nil
		}
		scene.nodes[id] = projected
		switch node.Kind {
		case "STICKY", "SHAPE_WITH_TEXT", "CONNECTOR":
			if scene.pendingGenerated == nil {
				scene.pendingGenerated = make(map[figcodec.ID]bool)
			}
			scene.pendingGenerated[id] = true
			continue
		}
		if stage != nil && node.Kind != "INSTANCE" && node.Kind != "DOCUMENT" && node.Kind != "CANVAS" {
			if err := scene.stageLayer(id); err != nil {
				return nil, fmt.Errorf("暂存图层 %s: %w", id, err)
			}
		}
	}
	if err := scene.expandInstances(ctx, ids, inside, scope); err != nil {
		return nil, err
	}
	scene.removeSlotContentSources(slotSources)
	if nativeOnly && scene.nativeBlock != "" {
		return nil, fmt.Errorf("%w: Go 画布还需实现%s", ErrUnsupported, scene.nativeBlock)
	}
	if large && stage != nil {
		if err := scene.stageExpandedComponents(ctx); err != nil {
			return nil, err
		}
	}
	if scene.checkDrawing != nil {
		for _, id := range ids {
			if checked, requested := scene.checkedDrawings[id]; requested && !checked {
				if err := scene.checkPlacedDrawing(ctx, id, "当前放置的组件覆盖"); err != nil {
					return nil, err
				}
			}
		}
	}
	return scene, nil
}

// 按本次实际投影的源图层计费。依赖及保留的父容器都占用原有预算。
func (p *sceneProjection) checkSourceBudget(ids []figcodec.ID, scope map[figcodec.ID]bool) error {
	limit := p.nodeBudget()
	if len(ids) <= int(limit) || scope != nil && len(scope) <= int(limit) {
		return nil
	}
	var layers int64
	for _, id := range ids {
		if scope != nil {
			if _, needed := scope[id]; !needed {
				continue
			}
		}
		if _, resource := p.values.index.Resource(id); !resource &&
			(scope != nil || !p.document.IsUnprojectedInstanceDescendant(id)) {
			layers++
			if layers > limit {
				return p.nodeLimitError()
			}
		}
	}
	return nil
}

func (p *sceneProjection) nodeBudget() int64 {
	if p.large {
		return bundle.MaxLargeNodes
	}
	return bundle.MaxNodes
}

func (p *sceneProjection) nodeLimitError() error {
	if !p.large {
		return fmt.Errorf("%w: %w: 准备场景图层数超过 %d", kiwi.ErrLimit, ErrLargeScene, bundle.MaxNodes)
	}
	return fmt.Errorf("%w: 准备场景图层数超过 %d", kiwi.ErrLimit, bundle.MaxLargeNodes)
}

func newSceneProjection(ctx context.Context, document *figcodec.Document) (*sceneProjection, error) {
	scene := &sceneProjection{
		document: document, projectionLayers: projectionLayers{nodes: make(map[figcodec.ID]map[string]any)},
		styles: figcodec.NewStyleResolver(document),
	}
	values, err := projectVariables(ctx, document)
	if err != nil {
		return nil, err
	}
	scene.values = values
	root := document.Root()
	scene.rootView = root.String()
	if err := document.VisitFields(ctx, root, func(field *kiwi.Field, raw []byte) error {
		if field.Name != "pluginData" {
			return nil
		}
		return figcodec.VisitPluginData(ctx, field, raw, func(entry figcodec.PluginDataEntry) error {
			if entry.PluginID != "open-pencil" || entry.Key != "documentId" {
				return nil
			}
			var id string
			if err := json.Unmarshal([]byte(entry.Value), &id); err != nil || id == "" || len(id) > 256 {
				return nil
			}
			if source, err := figcodec.ParseID(id); err == nil {
				if _, found := document.Node(source); found {
					return nil
				}
			}
			scene.rootView = id
			return nil
		})
	}); err != nil {
		return nil, err
	}
	var defaults struct {
		Common   map[string]any            `json:"common"`
		Variants map[string]map[string]any `json:"variants"`
	}
	if err := json.Unmarshal(defaultNodes, &defaults); err != nil {
		return nil, err
	}
	scene.defaults = make(map[string]map[string]any, len(defaults.Variants))
	for kind, overrides := range defaults.Variants {
		data := maps.Clone(defaults.Common)
		maps.Copy(data, overrides)
		scene.defaults[kind] = data
	}
	scene.defaults["COMPONENT_SET"] = scene.defaults["FRAME"]
	scene.defaults["SECTION"] = scene.defaults["FRAME"]
	scene.defaults["POLYGON"] = scene.defaults["FRAME"]
	scene.defaults["STAR"] = scene.defaults["FRAME"]
	scene.defaults["BOOLEAN_OPERATION"] = scene.defaults["FRAME"]
	scene.defaults["ROUNDED_RECTANGLE"] = scene.defaults["RECTANGLE"]
	scene.defaults["STICKY"] = scene.defaults["FRAME"]
	scene.defaults["SHAPE_WITH_TEXT"] = scene.defaults["FRAME"]
	scene.defaults["CONNECTOR"] = scene.defaults["FRAME"]
	return scene, nil
}

func (p *sceneProjection) projectNode(ctx context.Context, node figcodec.Node, occurrence bool) (map[string]any, error) {
	props, err := p.readProjectionFields(ctx, node)
	if err != nil {
		return nil, err
	}
	source := p.projectSource(node, props, occurrence)
	if definitions, ok := props.component["componentPropDefs"].([]any); ok {
		completed, err := p.definitionResolver().Complete(ctx, node, definitions)
		if err != nil {
			return nil, prepareDefinitionError(err)
		}
		props.component["componentPropDefs"] = completed
	}
	styleIDs, paintSources, err := p.applyStyleReferences(ctx, &node, props.metadata)
	if err != nil {
		return nil, err
	}
	kind := node.SceneKind()
	if kind == "DOCUMENT" {
		kind = "FRAME"
	} else if props.componentSet && !(node.Kind == "BRUSH" && node.HasVectorData) {
		// The importer also recognizes the open-pencil explicit marker on other wire kinds.
		kind = "COMPONENT_SET"
	}
	template := p.defaults[kind]
	if template == nil {
		return nil, fmt.Errorf("%w: 图层类型 %s", ErrUnsupported, node.Kind)
	}
	// 存储显式属性，写准备包时才合并共享默认值。
	layer := make(map[string]any, 24)
	for key, id := range styleIDs {
		layer[key] = id.String()
	}
	layer["id"], layer["type"], layer["name"] = p.projectedID(node.ID), kind, node.Name
	if node.Kind == "DOCUMENT" {
		layer["name"] = "Document"
	} else if !props.hasName {
		layer["name"] = kind
	}
	if node.HasParent {
		if _, found := p.document.Node(node.Parent); !found {
			return nil, fmt.Errorf("%w: 图层父级缺失", ErrUnsupported)
		}
		layer["parentId"] = p.projectedID(node.Parent)
	}
	sourceChildren := p.document.SceneSourceChildren(node)
	children := make([]string, 0, len(sourceChildren))
	for _, id := range sourceChildren {
		if _, resource := p.values.index.Resource(id); resource {
			continue
		}
		children = append(children, id.String())
	}
	layer["childIds"] = children
	if !props.rawSize && node.Kind != "DOCUMENT" {
		node.Width, node.Height = 100, 100
	}
	layer["width"], layer["height"] = float64(node.Width), float64(node.Height)
	if err := projectPlacement(layer, node); err != nil {
		return nil, err
	}
	if p.nativeBlock == "" && !rigidTransform(node.Transform) && !(p.checkDrawing != nil && drawableSourceAffine(node)) {
		p.nativeBlock = "需要保留的缩放或斜切变换"
	}
	if err := node.SizingError(); err != nil && p.nativeBlock == "" {
		p.nativeBlock = err.Error()
	}
	layer["visible"], layer["locked"], layer["opacity"] = node.Visible, node.Locked, float64(node.Opacity)
	layer["internalOnly"], layer["cornerRadius"], layer["clipsContent"] = node.Internal, float64(node.Radius), node.ClipsContent
	radii := node.ResolvedCornerRadii()
	for i, corner := range sceneCorners {
		if node.CornerRadiiSet[i] {
			layer[corner] = radii[i]
		} else if node.Radius != 0 {
			layer[corner] = float64(node.Radius)
		}
	}
	p.recordCornerRadii(node.ID, node.CornerRadiiSet)
	if node.IndependentCorners {
		layer["independentCorners"] = true
	}
	if node.CornerSmoothing != 0 {
		layer["cornerSmoothing"] = node.CornerSmoothing
	}
	if node.Kind != "DOCUMENT" {
		layer["componentId"] = ""
		layer["derivedTextGlyphs"] = []any{}
	}
	switch props.metadata["styleType"] {
	case "FILL", "TEXT", "EFFECT", "GRID":
		layer["sharedStyleType"] = props.metadata["styleType"]
		layer["internalOnly"] = true
	}
	if node.Arc != nil {
		layer["arcData"] = node.Arc
	}
	if kind == "TEXT" || node.TextFormat.Horizontal != "" {
		layer["text"] = node.Text
		if _, present := props.metadata["fontSize"]; present {
			layer["fontSize"] = float64(node.FontSize)
		} else if kind == "TEXT" {
			layer["fontSize"] = float64(14)
		}
		if node.FontFamily != "" {
			layer["fontFamily"] = node.FontFamily
		}
		derived, _ := props.metadata["derivedTextData"].(map[string]any)
		layer["fontWeight"], layer["italic"] = recordedFontFace(node.FontFamily, node.FontStyle, derived)
		format := node.TextFormat
		if node.FontStyle != "" {
			layer["fontStyle"] = node.FontStyle
		}
		if node.LineHeight.Unit != "" {
			layer["lineHeight"] = node.LineHeight
			raw, _ := props.metadata["lineHeight"].(map[string]any)
			if ratio, ok := raw["value"].(float32); ok && raw["units"] == "RAW" {
				layer["lineHeight"] = rawLineHeight(ratio)
			}
		}
		if node.LetterSpacing.Unit != "" {
			layer["letterSpacing"] = node.LetterSpacing
		}
		if textCase, ok := props.metadata["textCase"].(string); ok {
			layer["textCase"] = textCase
			if kind == "TEXT" && !figcodec.SupportsTextCase(textCase) && p.nativeBlock == "" {
				p.nativeBlock = "文字大小写转换"
			}
		}
		layer["textAlignHorizontal"], layer["textAlignVertical"] = format.Horizontal, format.Vertical
		layer["textAutoResize"], layer["textDirection"], layer["textDecoration"] = format.AutoResize, format.Direction, format.Decoration
		if format.Truncate {
			layer["textTruncation"] = "ENDING"
		}
		if format.MaxLines != 0 {
			layer["maxLines"] = format.MaxLines
		}
		if err := p.projectTextDecoration(ctx, layer, props.metadata); err != nil {
			return nil, err
		}
		if err := p.projectTextMetadata(ctx, layer, node, props.metadata); err != nil {
			return nil, err
		}
		if props.textSkipInk != nil {
			layer["textDecorationSkipInk"] = *props.textSkipInk
		}
	}
	if props.autoRename != nil {
		layer["autoRename"] = *props.autoRename
	}
	if len(props.plugins) != 0 {
		layer["pluginData"] = props.plugins
	}
	if props.direction != "" {
		layer["layoutDirection"] = props.direction
	}
	if props.relaunch != nil {
		layer["pluginRelaunchData"] = props.relaunch
	}
	projectDocumentMetadata(layer, props.metadata)
	if props.metadata["mask"] == true {
		layer["isMask"] = true
		if node.Visible && p.nativeBlock == "" && !node.NativeMaskSupported() {
			p.nativeBlock = "图层的蒙版类型"
		}
	}
	switch props.metadata["maskType"] {
	case "OUTLINE":
		layer["maskType"] = "VECTOR"
	case "LUMINANCE":
		layer["maskType"] = "LUMINANCE"
	}
	if props.metadata["maskIsOutline"] == true {
		layer["maskIsOutline"] = true
	}
	if kind == "BOOLEAN_OPERATION" {
		operation := node.BooleanOperation
		if operation == "XOR" {
			operation = "EXCLUDE"
		}
		layer["booleanOperation"] = operation
	}
	if mode, ok := props.metadata["blendMode"].(string); ok {
		layer["blendMode"] = mode
		if _, supported := figrender.ParseBlendMode(mode); !supported && p.nativeBlock == "" {
			p.nativeBlock = "图层混合模式"
		}
	}
	for _, pair := range [][2]string{
		{"borderTopWeight", "borderTopWeight"}, {"borderRightWeight", "borderRightWeight"},
		{"borderBottomWeight", "borderBottomWeight"}, {"borderLeftWeight", "borderLeftWeight"},
		{"borderStrokeWeightsIndependent", "independentStrokeWeights"}, {"miterLimit", "strokeMiterLimit"},
	} {
		if value, exists := props.metadata[pair[0]]; exists {
			layer[pair[1]] = value
		}
	}
	if count, ok := props.metadata["count"].(uint32); ok {
		layer["pointCount"] = min(max(count, 3), 60)
	}
	if radius, ok := props.metadata["starInnerScale"].(float32); ok && !math.IsNaN(float64(radius)) && !math.IsInf(float64(radius), 0) {
		layer["starInnerRadius"] = min(max(radius, 0), 1)
	}
	projectSizeLimits(layer, node.SizeLimits)
	if ratio := node.TargetAspectRatio; ratio != nil {
		layer["targetAspectRatio"] = map[string]float32{"x": ratio.X, "y": ratio.Y}
	}
	if props.layout["stackReverseZIndex"] == true {
		layer["itemReverseZIndex"] = true
	}
	if props.layoutAlignContent == "SPACE_BETWEEN" {
		layer["counterAxisAlignContent"] = "SPACE_BETWEEN"
	}
	if effects := projectedEffects(props.metadata["effects"]); len(effects) != 0 {
		layer["effects"] = effects
		rows, _ := props.metadata["effects"].([]any)
		p.rememberEffectBindings(layer, rows)
		p.resolveEffectColors(ctx, node, layer, rows, false)
	}
	projectComponentMetadata(layer, props.component)
	if err := p.resolveVariantValues(ctx, node, layer); err != nil {
		return nil, err
	}
	if node.HorizontalConstraint != "" {
		layer["horizontalConstraint"] = node.HorizontalConstraint
	}
	if node.VerticalConstraint != "" {
		layer["verticalConstraint"] = node.VerticalConstraint
	}
	if p.nativeBlock == "" {
		switch {
		// 连接线由专用线条、端帽和标签子层绘制，外围框本身没有圆角轮廓。
		case node.Kind != "CONNECTOR" && node.HasCustomCorners() && !node.SupportsRectCorners() && (!node.IsPolygon() || node.IndependentCorners):
			if node.Kind == "VECTOR" {
				// 主组件同样可以作为设计页上的原始图层展示；实例的实效外观在放置时另行核对。
				if err := p.styles.CheckSavedVectorSmoothing(ctx, node); err != nil {
					p.nativeBlock = err.Error()
				}
			} else {
				p.nativeBlock = "独立和光滑圆角"
			}

		case !figcodec.SupportsResizeConstraint(node.HorizontalConstraint), !figcodec.SupportsResizeConstraint(node.VerticalConstraint):
			p.nativeBlock = "图层的未知缩放约束"
		}
	}
	if p.nativeBlock == "" {
		for _, ref := range props.propertyRefs {
			if err := ref.CheckNative(node.Kind); err != nil {
				p.nativeBlock = err.Error()
				break
			}
		}
		rows, _ := props.component["componentPropAssignments"].([]any)
		if err := figcodec.CheckComponentPropertyAssignments(rows); p.nativeBlock == "" && err != nil {
			p.nativeBlock = err.Error()
		}
		if p.nativeBlock == "" && node.Kind == "INSTANCE" && len(sourceChildren) != 0 {
			p.nativeBlock = "渲染实例插槽内容"
		}
	}
	if kind == "BOOLEAN_OPERATION" {
		fills, strokes, err := p.document.BooleanGeometry(ctx, node.ID)
		if err != nil {
			return nil, fmt.Errorf("%w: %w", ErrUnsupported, err)
		}
		layer["fillGeometry"], layer["strokeGeometry"] = projectGeometry(fills), projectGeometry(strokes)
	} else if props.vector {
		if err := p.projectVector(ctx, node.ID, layer); err != nil {
			return nil, err
		}
	}
	if node.Kind == "TEXT_PATH" {
		if err := p.projectTextPath(ctx, node, layer, props.metadata); err != nil {
			return nil, err
		}
	}
	fillPaints, err := p.document.Fills(ctx, paintSources.fill)
	if err != nil {
		return nil, err
	}
	readStrokes := p.document.Strokes
	if paintSources.stroke != node.ID {
		readStrokes = p.document.Fills
	}
	strokePaints, err := readStrokes(ctx, paintSources.stroke)
	if err != nil {
		return nil, err
	}
	p.recordPaintDependencies(node.ID, fillPaints, strokePaints)
	if err := projectLayout(layer, node, fillPaints, strokePaints); err != nil {
		return nil, err
	}
	bindings, err := p.resolvePaints(ctx, node.ID, fillPaints, strokePaints)
	if err != nil {
		return nil, err
	}
	if node.Kind == "TEXT" && p.nativeBlock == "" {
		if err := p.checkNativeTextDrawing(ctx, node, props.metadata, fillPaints, strokePaints); err != nil {
			p.nativeBlock = err.Error()
		}
	}
	nodeBindings, bindingScales, err := p.projectVariableBindings(props.metadata)
	if err != nil {
		return nil, err
	}
	if node.HasPropertyVariables() && p.nativeBlock == "" {
		resolver, err := p.styles.Variables(ctx, p.values.index)
		if err != nil {
			return nil, err
		}
		scope, err := resolver.Scope(ctx, node.ID)
		if err != nil {
			return nil, err
		}
		entries := figcodec.PropertyVariableEntries(props.metadata)
		const corner = "CORNER_RADIUS"
		radius := entries[corner]
		savedVectorRadius := node.Kind == "VECTOR" && (radius["dataType"] == "ALIAS" || radius["dataType"] == "EXPRESSION")
		if savedVectorRadius {
			err = p.styles.CheckSavedVectorCornerBinding(ctx, node, scope, radius)
		}
		effective := node
		if err == nil && entries["FONT_STYLE"] != nil {
			effective, err = p.styles.BoundTextStyleBase(ctx, node, entries["FONT_STYLE"], scope)
		}
		if err == nil {
			effective, err = scope.ApplyPropertyVariables(effective, entries, func(field string) bool {
				return savedVectorRadius && field == corner
			})
		}
		if err == nil && node.Kind == "TEXT" {
			effective, err = p.styles.KeepSourceTextRunFace(ctx, node, effective, entries["FONT_STYLE"], scope)
		}
		if err != nil {
			p.nativeBlock = err.Error()
		} else if node.Kind == "TEXT" && (node.Text != effective.Text || figcodec.TypographyChanged(node, effective) ||
			node.Width != effective.Width) {
			preserved, err := p.styles.TextRunsKeepTypography(ctx, node, effective, scope)
			if err == nil && !preserved {
				err = p.document.CheckVariableText(ctx, node.ID)
			}
			if err != nil {
				p.nativeBlock = err.Error()
			}
		} else if node.Kind == "INSTANCE" && !node.Stack.Equal(effective.Stack) {
			if matches, err := p.document.MatchesStoredInstanceStack(ctx, node, effective.Stack); err != nil {
				return nil, err
			} else if !matches {
				// A nested component definition may have a different gap or inset.
				// The actual drawable root verifies all resolved child placements.
				if err := p.checkPlacedDrawing(ctx, node.ID, "变量需要重算实例自动布局"); err != nil {
					return nil, err
				}
			}
		} else if kind == "BOOLEAN_OPERATION" && (node.Radius != effective.Radius || node.Width != effective.Width ||
			node.Height != effective.Height) {
			p.nativeBlock = "变量需要重算布尔结果轮廓"
		} else if effective.HasStrokeWidth() && hasVisiblePaint(strokePaints) {
			if err := p.checkNativeStroke(ctx, effective, strokePaints); err != nil {
				p.nativeBlock = err.Error()
			}
		}
	}
	if len(nodeBindings) != 0 {
		maps.Copy(nodeBindings, bindings)
		bindings = nodeBindings
		layer["variableBindingScales"] = bindingScales
	}
	if props.pluginBindings {
		bindings, err = p.mergePluginBindings(ctx, node, bindings)
		if err != nil {
			return nil, err
		}
	}
	if len(bindings) != 0 {
		layer["boundVariables"] = bindings
	}
	if p.nativeBlock == "" && (slices.ContainsFunc(fillPaints, requiresPaintBlend) || slices.ContainsFunc(strokePaints, requiresPaintBlend)) {
		p.nativeBlock = "绘制填充和描边的混合模式"
	}
	if p.nativeBlock == "" && node.HasStrokeWidth() && hasVisiblePaint(strokePaints) {
		if err := p.checkNativeStroke(ctx, node, strokePaints); err != nil {
			p.nativeBlock = err.Error()
		}
	}
	layer["fills"], err = p.projectPaints(fillPaints)
	if err != nil {
		return nil, err
	}
	strokes, err := p.projectStrokes(strokePaints, node, float64(node.StrokeWeight), props)
	if err != nil {
		return nil, err
	}
	if props.variableModes {
		modes, err := p.document.VariableModes(ctx, node.ID, p.values.index)
		if err != nil {
			return nil, err
		}
		layer["variableModes"] = formatVariableModes(modes)
	}
	layer["strokes"], layer["strokeAlign"], layer["strokeWeight"] = strokes, node.StrokeAlign, float64(node.StrokeWeight)
	if node.Kind == "DOCUMENT" {
		layer["strokeAlign"] = "INSIDE"
		delete(layer, "strokeWeight")
	} else if node.StrokeJoin != "" {
		layer["strokeJoin"] = node.StrokeJoin
	}
	if props.strokeCap != "" {
		layer["strokeCap"] = props.strokeCap
	}
	if props.dashPattern != nil {
		layer["dashPattern"] = props.dashPattern
	}
	layer["source"] = source
	if node.Kind != "INSTANCE" {
		if _, err := p.resolveLayoutBindings(ctx, node.ID, layer, false, node.HasSize); err != nil {
			return nil, err
		}
	}
	return layer, nil
}

func (p *sceneProjection) projectedID(id figcodec.ID) string {
	if id == p.document.Root() {
		return p.rootView
	}
	return id.String()
}

func projectPlacement(layer map[string]any, node figcodec.Node) error {
	m := node.Transform
	for _, coordinate := range m {
		if math.IsNaN(float64(coordinate)) || math.IsInf(float64(coordinate), 0) {
			return fmt.Errorf("%w: 仿射变换含无效数值", ErrUnsupported)
		}
	}
	projectSceneTransform(layer, node, [2]float64{float64(m[2]), float64(m[5])}, [2]float64{float64(node.Width), float64(node.Height)})
	return nil
}

// Instance scaling and freeform constraints operate on the affine origin, before
// the scene's rotation pivot is applied. Keep both the origin and the box at scene precision.
func projectSceneTransform(layer map[string]any, node figcodec.Node, origin, size [2]float64) {
	m := node.Transform
	x, y := origin[0], origin[1]
	if node.Kind == "DOCUMENT" || translation(m) {
		layer["x"], layer["y"] = x, y
		delete(layer, "rotation")
		delete(layer, "flipX")
		return
	}
	x, y, rotation, flip := figcodec.ScenePlacement(node.Kind, m, origin, size)
	layer["x"], layer["y"] = x, y
	layer["rotation"], layer["flipX"] = rotation, flip
}

// Raw native frames retain their full matrix. Supported scene layers render
// the projected orientation and keep their archive matrix for writeback.
// The prepared scene still admits only the translation, rotation and flip it represents.
func drawableSourceAffine(node figcodec.Node) bool {
	if _, projected := node.SceneAffineTransform(); projected {
		return true
	}
	if node.Kind != "FRAME" || node.IsMask || node.Stack.Direction != "" && node.Stack.Direction != "NONE" {
		return false
	}
	m := node.Transform
	det := float64(m[0])*float64(m[4]) - float64(m[1])*float64(m[3])
	return math.Abs(det) > 1e-6
}

func rigidTransform(m [6]float32) bool {
	a, b, c, d := float64(m[0]), float64(m[1]), float64(m[3]), float64(m[4])
	return math.Abs(a*a+c*c-1) <= 1e-5 && math.Abs(b*b+d*d-1) <= 1e-5 && math.Abs(a*b+c*d) <= 1e-5
}

type projectionFields struct {
	propertyRefs       []figcodec.ComponentPropertyReference
	rawSize            bool
	rawTransform       bool
	vector             bool
	autoRename         *bool
	metadata           map[string]any
	symbol             map[string]any
	derivedSymbol      []any
	derivedVersion     *int32
	layout             map[string]any
	plugins            []figcodec.PluginDataEntry
	pluginBindings     bool
	direction          string
	variableModes      bool
	component          map[string]any
	componentSet       bool
	textSkipInk        *bool
	relaunch           []map[string]any
	strokeCap          string
	dashPattern        []any
	hasName            bool
	layoutAlignContent string
}

var sceneCorners = [...]string{"topLeftRadius", "topRightRadius", "bottomRightRadius", "bottomLeftRadius"}

func (p *sceneProjection) readProjectionFields(ctx context.Context, node figcodec.Node) (projectionFields, error) {
	info := projectionFields{metadata: make(map[string]any), layout: make(map[string]any)}
	err := p.document.VisitFields(ctx, node.ID, func(field *kiwi.Field, raw []byte) error {
		switch field.Name {
		case "name":
			info.hasName = true
		case "guid", "phase", "parentIndex", "type", "visible", "locked", "internalOnly", "opacity", "cornerRadius",
			"rectangleTopLeftCornerRadius", "rectangleTopRightCornerRadius", "rectangleBottomRightCornerRadius", "rectangleBottomLeftCornerRadius",
			"cornerSmoothing", "rectangleCornerRadiiIndependent",
			"strokeAlign", "arcData", "frameMaskDisabled", "resizeToFit", "backgroundEnabled", "backgroundOpacity":
		case "strokeWeight", "strokeJoin":
			value, err := projectScalar(ctx, field, raw)
			if err != nil {
				return err
			}
			info.metadata[field.Name] = value
		case "strokeCap":
			value, err := projectScalar(ctx, field, raw)
			if err != nil {
				return err
			}
			info.strokeCap, _ = value.(string)
		case "dashPattern", "pluginRelaunchData":
			value, err := field.DecodeValue(ctx, raw, 65_536)
			if err != nil {
				return err
			}
			items, _ := value.([]any)
			if field.Name == "dashPattern" {
				info.dashPattern = items
			} else {
				info.relaunch = projectedRelaunchData(items)
			}
		case "horizontalConstraint", "verticalConstraint":
		case "textBidiVersion", "styleDescription", "simplifyInstancePanels",
			"libraryMoveHistory", "stackLayoutVersion", "scrollBehavior", "scrollDirection",
			"fontVariantDiscretionaryLigatures", "fontVariantHistoricalLigatures", "fontVariantOrdinal", "fontVariantSlashedZero",
			"fontVariantNumericFigure", "fontVariantNumericSpacing", "fontVariantNumericFraction", "fontVariantCaps", "fontVariantPosition":
		case "widgetSyncedState", "widgetSyncCursor", "widgetDerivedSubtreeCursor", "widgetCachedAncestor",
			"widgetInputBehavior", "widgetTooltip", "widgetHoverStyle", "isWidgetStickable", "shouldHideCursorsOnWidgetHover",
			"widgetMetadata", "widgetEvents", "widgetPropertyMenuItems", "widgetInputTextNodeType":
			// TS 的静态审阅场景使用已保存的子层和常规绘制字段，交互数据仅保留在原始 FIG。
		case "hangingPunctuation":
			value, err := projectScalar(ctx, field, raw)
			if err != nil {
				return err
			}
			if value != false {
				return fmt.Errorf("%w: 字段 %q", ErrUnsupported, field.Name)
			}
		case "codeBlockLanguage", "codeBlockTheme":
			if node.Kind != "CODE_BLOCK" {
				return fmt.Errorf("%w: 非代码块含字段 %q", ErrUnsupported, field.Name)
			}
		case "nodeGenerationData", "derivedImmutableFrameData":
			if node.Kind != "STICKY" && node.Kind != "SHAPE_WITH_TEXT" && node.Kind != "CONNECTOR" {
				return fmt.Errorf("%w: 非 FigJam 生成框架含字段 %q", ErrUnsupported, field.Name)
			}
		case "hideAuthor":
			if node.Kind != "STICKY" {
				return fmt.Errorf("%w: 非便利贴含字段 %q", ErrUnsupported, field.Name)
			}
		case "connectorStart", "connectorEnd", "connectorLineStyle", "connectorStartCap", "connectorEndCap", "connectorType",
			"connectorControlPoints", "connectorBezierControlPoints", "connectorTextMidpoint", "connectorVersion":
			if node.Kind != "CONNECTOR" {
				return fmt.Errorf("%w: 非连接线含字段 %q", ErrUnsupported, field.Name)
			}
		case "shapeWithTextType", "shapeUserHeight", "shapeTruncates":
			if node.Kind != "SHAPE_WITH_TEXT" {
				return fmt.Errorf("%w: 非文字形状含字段 %q", ErrUnsupported, field.Name)
			}
		case "pluginData":
			return figcodec.VisitPluginData(ctx, field, raw, func(entry figcodec.PluginDataEntry) error {
				if len(info.plugins) >= 1024 {
					return kiwi.ErrLimit
				}
				if entry.PluginID == "open-pencil" {
					switch {
					case entry.Key == "documentId" && node.Kind == "DOCUMENT":
					case entry.Key == "boundVariables":
						info.pluginBindings = true
					case entry.Key == "textDirection" && node.Kind == "TEXT":
					case entry.Key == "nodeType" && entry.Value == "COMPONENT_SET":
						info.componentSet = true
					case entry.Key == "layoutDirection":
						switch entry.Value {
						case "AUTO", "LTR", "RTL":
							info.direction = entry.Value
						default:
							return fmt.Errorf("%w: 图层布局方向", ErrUnsupported)
						}
					default:
						return fmt.Errorf("%w: 图层插件字段 %q", ErrUnsupported, entry.Key)
					}
				}
				info.plugins = append(info.plugins, entry)
				return nil
			})
		case "stackMode", "stackPrimarySizing", "stackCounterSizing", "stackJustify", "stackCounterAlign",
			"stackPrimaryAlignItems", "stackCounterAlignItems", "stackSpacing", "stackPadding", "stackVerticalPadding",
			"stackHorizontalPadding", "stackPaddingRight", "stackPaddingBottom", "stackChildPrimaryGrow", "stackPositioning",
			"stackWrap", "stackChildAlignSelf", "stackCounterSpacing", "bordersTakeSpace", "stackReverseZIndex":
			value, err := projectScalar(ctx, field, raw)
			if err != nil {
				return err
			}
			info.layout[field.Name] = value
		case "stackCounterAlignContent":
			value, err := projectScalar(ctx, field, raw)
			if err != nil {
				return err
			}
			info.layoutAlignContent, _ = value.(string)
		case "size":
			info.rawSize = true
		case "transform":
			info.rawTransform = true
		case "vectorData", "fillGeometry", "strokeGeometry":
			info.vector = true
			value, err := field.DecodeValue(ctx, raw, 1<<20)
			if err != nil {
				return err
			}
			info.metadata[field.Name] = value
		case "variableModeBySetMap":
			info.variableModes = true
			value, err := field.DecodeValue(ctx, raw, 65_536)
			if err != nil {
				return err
			}
			info.metadata[field.Name] = value
		case "componentKey", "sourceLibraryKey", "publishID", "overrideKey", "sharedSymbolVersion", "publishedVersion",
			"isPublishable", "isSymbolPublishable", "propsAreBubbled", "symbolDescription", "symbolLinks",
			"variantPropSpecs", "componentPropDefs", "componentPropRefs", "componentPropAssignments":
			value, err := field.DecodeValue(ctx, raw, 65_536)
			if err != nil {
				return err
			}
			if info.component == nil {
				info.component = make(map[string]any)
			}
			info.component[field.Name] = value
			switch field.Name {
			case "variantPropSpecs", "componentPropDefs", "componentPropRefs", "componentPropAssignments", "sourceLibraryKey":
				info.metadata[field.Name] = value
			}
		case "guides", "exportSettings", "handoffStatusMap", "annotationCategories", "slideThemeMap", "layoutGrids",
			"lineHeight", "letterSpacing", "userFacingVersion", "version", "sortPosition", "styleType", "isSoftDeleted",
			"key", "description", "fontName", "fontSize", "textAlignHorizontal", "textAlignVertical", "textAutoResize", "maxLines",
			"fillPaints", "strokePaints", "fontVersion", "textTracking", "emojiImageSet", "textUserLayoutVersion",
			"textExplicitLayoutVersion", "hasHadRTLText", "textPathStart", "fontVariantCommonLigatures", "fontVariantContextualLigatures", "fontVariations",
			"detachOpticalSizeFromFontSize", "semanticWeight", "semanticItalic", "leadingTrim",
			"toggledOnOTFeatures", "toggledOffOTFeatures",
			"derivedTextData", "textData", "isStateGroup", "stateGroupPropertyValueOrders",
			"variableConsumptionMap", "parameterConsumptionMap", "paragraphSpacing", "paragraphIndent", "listSpacing", "hangingList", "effects",
			"styleIdForFill", "styleIdForStrokeFill", "styleIdForText", "styleIdForEffect", "styleIdForGrid", "textCase",
			"sectionStatusInfo", "targetAspectRatio", "prototypeInteractions", "prototypeStartNodeID", "prototypeStartingPoint", "transitionInfo", "transitionType", "lockMode",
			"exportBackgroundDisabled",
			"borderTopWeight", "borderRightWeight", "borderBottomWeight", "borderLeftWeight", "borderStrokeWeightsIndependent",
			"gridRows", "gridColumns", "gridRowAnchor", "gridColumnAnchor", "gridColumnsSizing", "gridRowsSizing",
			"gridChildVerticalAlign", "gridChildHorizontalAlign", "gridRowGap", "gridColumnGap", "gridRowSpan", "gridColumnSpan",
			"gridAutoTracks", "gridReflowEnabled",
			"brushType", "scatterStrokeSettings", "stretchStrokeSettings", "scatterBrushTransforms", "vectorOperationVersion",
			"detachedSymbolId", "count", "starInnerScale", "minSize", "maxSize", "miterLimit", "blendMode", "booleanOperation",
			"textTruncation", "textDecoration", "textDecorationFillPaints", "textUnderlineOffset", "textDecorationThickness", "textDecorationStyle", "codeSyntax",
			"mask", "maskType", "maskIsOutline", "hyperlink":
			value, err := field.DecodeValue(ctx, raw, 65_536)
			if err != nil {
				return err
			}
			if field.Name == "textData" {
				_, fallback := node.NativeFallbackKind()
				if err := validateTextProjection(value, node.Kind == "TEXT" || fallback); err != nil {
					return err
				}
			}
			info.metadata[field.Name] = value
		case "proportionsConstrained", "ancestorPathBeforeDeletion":
			// OpenPencil 的渐进场景不使用这一编辑标志，原生往返保留源记录。
		case "isSlotContent":
			// 插槽内容框只作为实例展开来源，不进入其内部画布的公开子层。
		case "symbolData", "derivedSymbolData", "derivedSymbolDataLayoutVersion":
			if node.Kind != "INSTANCE" {
				return fmt.Errorf("%w: 非实例图层含组件覆盖", ErrUnsupported)
			}
			value, err := field.DecodeValue(ctx, raw, 1<<20)
			if err != nil {
				return err
			}
			switch field.Name {
			case "symbolData":
				info.symbol, _ = value.(map[string]any)
			case "derivedSymbolData":
				info.derivedSymbol, _ = value.([]any)
			case "derivedSymbolDataLayoutVersion":
				if version, ok := value.(int32); ok {
					info.derivedVersion = &version
				}
			}
		case "autoRename":
			value, err := field.Scalar(ctx, raw)
			if err != nil {
				return err
			}
			if flag, ok := value.(bool); ok {
				info.autoRename = &flag
			}
		case "backgroundColor":
			if node.Background != nil {
				c := node.Background
				info.metadata[field.Name] = map[string]float32{"r": c.R, "g": c.G, "b": c.B, "a": c.A}
			}
		case "documentColorProfile", "isPageDivider", "pageType":
			value, err := projectScalar(ctx, field, raw)
			if err != nil {
				return err
			}
			info.metadata[field.Name] = value
		case "editInfo":
			def := field.RecordDefinition()
			if def == nil {
				return fmt.Errorf("%w: 编辑记录结构", ErrUnsupported)
			}
			metadata := make(map[string]any)
			if err := def.Visit(ctx, raw, func(field *kiwi.Field, raw []byte) error {
				value, err := projectScalar(ctx, field, raw)
				if err == nil {
					metadata[field.Name] = value
				}
				return err
			}); err != nil {
				return err
			}
			info.metadata[field.Name] = metadata
		case "textDecorationSkipInk":
			value, err := projectScalar(ctx, field, raw)
			if err != nil {
				return err
			}
			if flag, ok := value.(bool); ok {
				info.textSkipInk = &flag
			}
		default:
			return fmt.Errorf("%w: 字段 %q", ErrUnsupported, field.Name)
		}
		return nil
	})
	if err != nil {
		return info, err
	}
	// 生效的绑定来自参数表，旧声明仍单独留在源记录。
	parameters, _ := info.metadata["parameterConsumptionMap"].(map[string]any)
	info.propertyRefs = figcodec.ComponentPropertyReferences(parameters)
	delete(info.component, "componentPropRefs")
	if len(info.propertyRefs) != 0 {
		refs := make([]any, 0, len(info.propertyRefs))
		for _, ref := range info.propertyRefs {
			if ref.Field == "" {
				continue
			}
			refs = append(refs, map[string]any{
				"defID":                  map[string]any{"sessionID": ref.ID.Session, "localID": ref.ID.Local},
				"componentPropNodeField": ref.Field,
			})
		}
		if info.component == nil {
			info.component = make(map[string]any)
		}
		info.component["componentPropRefs"] = refs
	}
	return info, nil
}

func projectScalar(ctx context.Context, field *kiwi.Field, raw []byte) (any, error) {
	result, err := field.Scalar(ctx, raw)
	if fixed, ok := result.(kiwi.EnumValue); ok {
		if err == nil && fixed.Name == "" {
			return nil, fmt.Errorf("%w: 字段 %q 的枚举值 %d", ErrUnsupported, field.Name, fixed.ID)
		}
		result = fixed.Name
	}
	return result, err
}

func projectLayout(layer map[string]any, node figcodec.Node, fills, strokes []figcodec.Paint) error {
	stack := node.Stack
	primaryHug, counterHug := stack.HugAxes()
	// 浏览器仍按已保存的位置展示 FIG 网格，准备包保留其源布局字段。
	if stack.Direction != "" && stack.Direction != "NONE" && stack.Direction != "GRID" {
		if stack.Direction != "HORIZONTAL" && stack.Direction != "VERTICAL" {
			return fmt.Errorf("%w: 自动布局方向", ErrUnsupported)
		}
		layer["layoutMode"] = stack.Direction
		if (primaryHug || counterHug) && (hasVisiblePaint(fills) || hasVisiblePaint(strokes)) {
			layer["derivedLayout"] = map[string]any{
				"x": layer["x"], "y": layer["y"], "width": layer["width"], "height": layer["height"],
			}
		}
	}
	// FIG 也会在关闭自动布局的图层保存这些字段，供编辑器重新启用布局时使用。
	layer["itemSpacing"], layer["counterAxisSpacing"] = storedValue(stack.Gap, nil), storedValue(stack.CrossGap, nil)
	layer["paddingTop"], layer["paddingRight"] = storedValue(stack.Padding[0], nil), storedValue(stack.Padding[1], nil)
	layer["paddingBottom"], layer["paddingLeft"] = storedValue(stack.Padding[2], nil), storedValue(stack.Padding[3], nil)
	if primaryHug && (stack.PrimarySize != "" || isAutomaticLayout(layer)) {
		layer["primaryAxisSizing"] = "HUG"
	}
	if counterHug {
		layer["counterAxisSizing"] = "HUG"
	}
	if stack.Justify != "" {
		layer["primaryAxisAlign"] = primaryLayoutAlignment(stack.Justify)
	}
	if stack.Align != "" && stack.Align != "AUTO" {
		layer["counterAxisAlign"] = counterLayoutAlignment(stack.Align)
	}
	if stack.Wrap {
		layer["layoutWrap"] = "WRAP"
	}
	layer["layoutGrow"] = float64(node.LayoutGrow)
	switch node.LayoutAlign {
	case "MIN", "CENTER", "MAX", "STRETCH", "BASELINE":
		layer["layoutAlignSelf"] = node.LayoutAlign
	}
	if node.LayoutAbsolute {
		layer["layoutPositioning"] = "ABSOLUTE"
	}
	return nil
}

func primaryLayoutAlignment(value string) string {
	switch value {
	case "", "CENTER", "MAX":
		return value
	case "SPACE_BETWEEN", "SPACE_EVENLY":
		return "SPACE_BETWEEN"
	default:
		return "MIN"
	}
}

func counterLayoutAlignment(value string) string {
	switch value {
	case "", "CENTER", "MAX", "STRETCH", "BASELINE":
		return value
	default:
		return "MIN"
	}
}

func hasVisiblePaint(paints []figcodec.Paint) bool {
	return slices.ContainsFunc(paints, func(paint figcodec.Paint) bool { return paint.Visible })
}

func (p *sceneProjection) recordPaintDependencies(owner figcodec.ID, lists ...[]figcodec.Paint) {
	for _, paints := range lists {
		for _, paint := range paints {
			if paint.Kind != "PATTERN" || paint.PatternSource == nil {
				continue
			}
			if p.styleDeps == nil {
				p.styleDeps = make(map[figcodec.ID][]figcodec.ID)
			}
			if !slices.Contains(p.styleDeps[owner], *paint.PatternSource) {
				p.styleDeps[owner] = append(p.styleDeps[owner], *paint.PatternSource)
			}
		}
	}
}

func requiresPaintBlend(paint figcodec.Paint) bool {
	_, ok := figrender.ParseBlendMode(paint.BlendMode)
	return paint.Visible && paint.Opacity > 0 && !ok
}

func projectGradientStops(gradient *figcodec.Gradient) []map[string]any {
	stops := make([]map[string]any, 0, len(gradient.Stops))
	for _, stop := range gradient.Stops {
		c := stop.Color
		stops = append(stops, map[string]any{"position": stop.Position,
			"color": map[string]float32{"r": c.R, "g": c.G, "b": c.B, "a": c.A}})
	}
	return stops
}

func (p *sceneProjection) projectPaints(paints []figcodec.Paint) ([]map[string]any, error) {
	result := make([]map[string]any, 0, len(paints))
	for _, paint := range paints {
		if paint.Bound {
			return nil, fmt.Errorf("%w: 未解析的变量填充", ErrUnsupported)
		}
		color := projectPaintColor(paint.Color)
		fill := map[string]any{
			"type": paint.Kind, "color": color, "visible": paint.Visible, "opacity": float64(paint.Opacity), "blendMode": paint.BlendMode,
		}
		switch paint.Kind {
		case "SOLID":
		case "GRADIENT_LINEAR", "GRADIENT_RADIAL", "GRADIENT_ANGULAR", "GRADIENT_DIAMOND":
			if paint.Gradient == nil || len(paint.Gradient.Stops) < 2 {
				return nil, fmt.Errorf("%w: 渐变缺少颜色锚点", ErrUnsupported)
			}
			fill["gradientStops"] = projectGradientStops(paint.Gradient)
			fill["gradientTransform"] = projectTransform(paint.Gradient.Transform)
		case "IMAGE":
			if p.nativeOnly {
				if err := figcodec.CheckImagePaint(paint); err != nil {
					return nil, fmt.Errorf("%w: %w", ErrUnsupported, err)
				}
			} else {
				if paint.ImageHash == "" {
					return nil, fmt.Errorf("%w: 图片填充缺少资源标识", ErrUnsupported)
				}
				switch paint.ImageMode {
				case "FILL", "CROP", "FIT", "TILE":
				default:
					return nil, fmt.Errorf("%w: 图片填充模式 %q", ErrUnsupported, paint.ImageMode)
				}
			}
			if paint.ImageFilter {
				fill["imageAdjustments"] = paint.ImageAdjustments
			}
			color["a"] = 1
			fill["imageHash"], fill["imageScaleMode"] = paint.ImageHash, paint.ImageMode
			if paint.ImageTransform != nil {
				fill["imageTransform"] = projectTransform(*paint.ImageTransform)
			}
			if paint.ImageRotation != 0 {
				fill["imageRotation"] = paint.ImageRotation
			}
			if paint.ImageScale != 0 {
				fill["scale"] = paint.ImageScale
			}
		case "PATTERN":
			if paint.PatternSource != nil {
				fill["sourceNodeId"] = paint.PatternSource.String()
			}
			if paint.PatternScale != nil {
				fill["scale"] = *paint.PatternScale
			}
			if paint.PatternSpacing != nil {
				fill["spacing"] = *paint.PatternSpacing
			}
			if paint.PatternSpacingVector != nil {
				fill["patternSpacing"] = map[string]float32{
					"x": paint.PatternSpacingVector.X, "y": paint.PatternSpacingVector.Y,
				}
			}
			if paint.PatternTileType != "" {
				fill["patternTileType"] = paint.PatternTileType
			}
			if paint.PatternVerticalAlignment != "" {
				fill["verticalAlignment"] = paint.PatternVerticalAlignment
			}
			if paint.PatternHorizontalAlignment != "" {
				fill["horizontalAlignment"] = paint.PatternHorizontalAlignment
			}
		case "NOISE":
			if paint.NoiseType != "" {
				fill["noiseType"] = paint.NoiseType
			}
			if paint.NoiseDensity != nil {
				fill["density"] = *paint.NoiseDensity
			}
			if paint.NoiseSize != nil {
				fill["noiseSize"] = map[string]float32{"x": paint.NoiseSize.X, "y": paint.NoiseSize.Y}
			}
		case "CUSTOM":
			if paint.CustomEffectID != nil {
				fill["customEffectId"] = paint.CustomEffectID.String()
			}
		default:
			return nil, fmt.Errorf("%w: 填充 %q", ErrUnsupported, paint.Kind)
		}
		result = append(result, fill)
	}
	return result, nil
}

func projectPaintColor(color figcodec.Color) map[string]float64 {
	return map[string]float64{
		"r": float64(color.R), "g": float64(color.G), "b": float64(color.B), "a": float64(color.A),
	}
}

func projectTransform(m [6]float32) map[string]float32 {
	return map[string]float32{"m00": m[0], "m01": m[1], "m02": m[2], "m10": m[3], "m11": m[4], "m12": m[5]}
}

func (p *sceneProjection) checkNativeStroke(ctx context.Context, node figcodec.Node, paints []figcodec.Paint) error {
	for _, paint := range paints {
		if paint.Visible && paint.Opacity > 0 {
			var err error
			if node.Kind == "BOOLEAN_OPERATION" {
				err = figcodec.CheckBooleanPaint(paint)
			} else {
				err = figcodec.CheckStrokePaint(paint)
			}
			if err != nil {
				return err
			}
		}
	}
	_, err := p.document.StrokeShape(ctx, node)
	return err
}

func (p *sceneProjection) projectStrokes(strokes []figcodec.Paint, node figcodec.Node, weight float64, fields projectionFields) ([]map[string]any, error) {
	result, err := p.projectPaints(strokes)
	if err != nil {
		return nil, err
	}
	cap, pattern := fields.strokeCap, fields.dashPattern
	if cap == "" {
		cap = "NONE"
	}
	if pattern == nil {
		pattern = []any{}
	}
	for _, stroke := range result {
		stroke["weight"], stroke["align"] = weight, node.StrokeAlign
		stroke["cap"], stroke["join"], stroke["dashPattern"] = cap, node.StrokeJoin, pattern
	}
	return result, nil
}

func translation(m [6]float32) bool {
	return m[0] == 1 && m[1] == 0 && m[3] == 0 && m[4] == 1 &&
		!math.IsInf(float64(m[2]), 0) && !math.IsNaN(float64(m[2])) &&
		!math.IsInf(float64(m[5]), 0) && !math.IsNaN(float64(m[5]))
}

func (p *sceneProjection) bootstrap() map[string]any {
	kind, version, schema := p.document.CanvasFormat()
	documentKind := "design"
	if kind == figcodec.Board {
		documentKind = "board"
	}
	rootID := p.document.Root()
	id := p.rootView
	root := make(map[string]any)
	completeNode(root, p.nodes[rootID], p.defaults)
	shells := []preparedEntry{{id, root}}
	for _, page := range p.document.Pages() {
		shell := make(map[string]any)
		completeNode(shell, p.nodes[page], p.defaults)
		shell["childIds"] = []string{}
		shells = append(shells, preparedEntry{page.String(), shell})
	}
	return map[string]any{
		"rootId": id, "nodes": shells, "images": []any{}, "variables": p.values.variables,
		"variableCollections": p.values.collections, "activeMode": p.values.active, "instanceIndex": []any{},
		"figKiwiVersion": version, "figSchemaDeflated": map[string]string{"$bytes": base64.StdEncoding.EncodeToString(schema)},
		"documentColorSpace": "srgb", "documentKind": documentKind, "enabledLibraries": []any{},
	}
}
