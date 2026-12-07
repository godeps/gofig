package codec

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/godeps/gofig/codec/kiwi"
)

// InstanceOccurrence 是一次实例展开中的有效图层。Path 由根放置、经过的嵌套放置和源图层组成。
// 源 ID 可用于读取原始属性及 Blob。覆盖、路径切片和组件属性文字数据由解析器持有，回调只读。
type InstanceOccurrence struct {
	Layer                                                         Node
	Path                                                          string
	Definition                                                    ID
	FillSource, StrokeSource                                      ID
	Edits                                                         []InstanceEdit
	FillOutline, StrokeOutline                                    OccurrenceOutline
	Scale                                                         float32
	TextChanged                                                   bool
	PropertyTextData                                              map[string]any
	literalPropertyText                                           bool
	slotLayout                                                    bool
	SlotComponent                                                 bool // 此放置位于声明了内容插槽的组件内。
	PlacementScale                                                float32
	literalSize, literalTransform, literalVisible, literalOpacity bool
	rootFields                                                    map[string]bool
	literalFields                                                 map[string]bool
	effectSource                                                  ID
	effectFactor                                                  float32
	effectRows                                                    []any
	effectRef                                                     map[string]any
	presentationChecks                                            []occurrencePresentationCheck
}

type occurrencePresentationCheck struct {
	edit       InstanceEdit
	node       Node
	outerScale float32
}

func (o *InstanceOccurrence) noteDerivedPresentation(edit InstanceEdit, outerScale float32) {
	if len(edit.CachedPresentation) != 0 || len(edit.Presentation) != 0 {
		o.presentationChecks = append(o.presentationChecks, occurrencePresentationCheck{
			edit: edit, node: o.Layer, outerScale: outerScale,
		})
	}
}

// CheckDerivedPresentation 验证放置层读到的展示缓存及其不同层级的单位。
func (o InstanceOccurrence) CheckDerivedPresentation(ctx context.Context, document *Document, strokeVisible bool) error {
	var stroke *StrokeShape
	for _, check := range o.presentationChecks {
		selectedStroke := o.Layer.Kind == "VECTOR" && validPlacedVectorStroke(check.edit.StrokeGeometry) &&
			len(o.StrokeOutline.Paths) > 0 && &o.StrokeOutline.Paths[0] == &check.edit.StrokeGeometry[0]
		if strokeVisible && stroke == nil &&
			(check.edit.CachedPresentation["dashPattern"] != nil || check.edit.CachedPresentation["miterLimit"] != nil ||
				check.node.IndependentStrokeWeights || selectedStroke && check.edit.CachedPresentation["strokeWeight"] != nil) {
			shape, err := document.OccurrenceStrokeShape(ctx, o)
			if err != nil {
				return err
			}
			stroke = &shape
		}
		if err := check.edit.checkDerivedPresentation(check.node, o.Edits, check.outerScale, strokeVisible, stroke, selectedStroke); err != nil {
			return err
		}
	}
	return nil
}

// HasDerivedPresentation 报告该放置是否含需要核验的原始展示缓存。
func (o InstanceOccurrence) HasDerivedPresentation() bool {
	return len(o.presentationChecks) != 0
}

// OverridesProperty 表示组件路径上的显式值或已保存派生位置优先于源绑定。
func (o InstanceOccurrence) OverridesProperty(field string) bool {
	if o.literalFields[field] {
		return true
	}
	switch field {
	case "WIDTH", "HEIGHT":
		return o.literalSize
	case "X_POSITION", "Y_POSITION":
		return o.literalTransform
	case "TEXT_DATA":
		return o.literalPropertyText
	case "VISIBLE":
		return o.literalVisible
	case "OPACITY":
		return o.literalOpacity
	default:
		return false
	}
}

// UsesPlacementProperty 报告实例根上由放置记录提供的属性。
func (o InstanceOccurrence) UsesPlacementProperty(field string) bool {
	if axis := slices.Index(sizeLimitProperties[:], field); axis >= 0 {
		return o.rootFields[sizeLimitRecords[axis/2]] || o.Layer.boundSizeLimits&(1<<axis) != 0
	}
	switch field {
	case "WIDTH", "HEIGHT":
		return o.rootFields["size"]
	case "X_POSITION", "Y_POSITION":
		return true
	case "VISIBLE":
		return o.rootFields["visible"]
	case "OPACITY":
		return o.rootFields["opacity"]
	case "CORNER_RADIUS":
		return o.rootFields["cornerRadius"]
	case "STROKE_WEIGHT":
		return o.rootFields["strokeWeight"]
	case "RECTANGLE_TOP_LEFT_CORNER_RADIUS", "RECTANGLE_TOP_RIGHT_CORNER_RADIUS",
		"RECTANGLE_BOTTOM_RIGHT_CORNER_RADIUS", "RECTANGLE_BOTTOM_LEFT_CORNER_RADIUS":
		return o.rootFields[cornerRadiusFields[slices.Index(cornerVariableFields[:], field)]]
	case "BORDER_TOP_WEIGHT", "BORDER_RIGHT_WEIGHT", "BORDER_BOTTOM_WEIGHT", "BORDER_LEFT_WEIGHT":
		return o.rootFields[strokeSideFields[slices.Index(strokeSideVariableFields[:], field)]]
	case "STACK_SPACING", "STACK_COUNTER_SPACING", "STACK_PADDING_TOP", "STACK_PADDING_RIGHT", "STACK_PADDING_BOTTOM", "STACK_PADDING_LEFT":
		return o.rootFields["stackMode"]
	default:
		return false
	}
}

// OccurrenceOutline 指定路径来自源记录还是已保存的实例轮廓，以及绘制前所需的缩放。
type OccurrenceOutline struct {
	origin occurrenceOrigin
	Source ID
	Paths  []GeometryPath
	Scale  [2]float64
}

// MatchesPlacement reports whether the saved outline and edit came from the same
// physical instance and nested component after resolving Figma's override keys.
func (outline OccurrenceOutline) MatchesPlacement(edit InstanceEdit) bool {
	return len(outline.Paths) != 0 && outline.origin.placement != "" && outline.origin == edit.origin
}

type occurrenceOrigin struct {
	placement string
	prefix    string
}

// InstanceRoot 解析放置的有效根图层，供渲染前计算选区边界。
func (d *Document) InstanceRoot(ctx context.Context, id ID) (InstanceOccurrence, error) {
	node, _ := d.Node(id)
	return d.InstancePlacementRoot(ctx, node)
}

// InstancePlacementRoot 解析带有效布局位置的实例根。
func (d *Document) InstancePlacementRoot(ctx context.Context, node Node) (InstanceOccurrence, error) {
	var root InstanceOccurrence
	err := d.walkInstance(ctx, node, func(layer InstanceOccurrence, _ func() error) error {
		root = layer
		return nil
	}, occurrenceWalkOptions{})
	return root, err
}

// WalkInstance 遍历一个放置的有效图层。回调须同步调用 children 一次，或返回错误。
func (d *Document) WalkInstance(ctx context.Context, id ID, visit func(InstanceOccurrence, func() error) error) error {
	node, _ := d.Node(id)
	return d.walkInstance(ctx, node, visit, occurrenceWalkOptions{})
}

// WalkInstanceInPaintOrder 按有效容器的叠放次序遍历实例，保持存储顺序不变。
func (d *Document) WalkInstanceInPaintOrder(ctx context.Context, id ID, visit func(InstanceOccurrence, func() error) error) error {
	node, _ := d.Node(id)
	return d.WalkInstancePlacement(ctx, node, visit)
}

// WalkInstancePlacement 按叠放次序遍历实例，根使用调用方求得的放置几何。
func (d *Document) WalkInstancePlacement(ctx context.Context, node Node, visit func(InstanceOccurrence, func() error) error) error {
	return d.walkInstance(ctx, node, visit, occurrenceWalkOptions{paintOrder: true})
}

// WalkInstanceDrawing 遍历所有路径。已确定不可见的祖先仍检查引用和覆盖，但其
// 流内子层本轮不产生画面，调用方可据实推迟缺失的布局计算。
func (d *Document) WalkInstanceDrawing(ctx context.Context, node Node, drawing func() bool, visit func(InstanceOccurrence, func() error) error) error {
	return d.walkInstance(ctx, node, visit, occurrenceWalkOptions{paintOrder: true, drawing: drawing})
}

type occurrenceWalkOptions struct {
	paintOrder  bool
	drawing     func() bool
	savedLayout bool
}

func (d *Document) walkInstance(ctx context.Context, node Node, visit func(InstanceOccurrence, func() error) error, options occurrenceWalkOptions) error {
	if node.Kind != "INSTANCE" {
		return fmt.Errorf("图层 %s 不是 FIG 实例", node.ID)
	}
	walk := occurrenceWalk{document: d, styles: NewStyleResolver(d), definitions: NewComponentDefinitionResolver(d), visit: visit, occurrenceWalkOptions: options,
		cache: make(map[[2]ID]InstanceGeometry), active: make(map[ID]bool)}
	if d.hasSlotStorage {
		return walk.walkSlotLayout(ctx, node, visit)
	}
	return walk.layer(ctx, node, node.ID.String(), nil, 0, occurrenceFlowMove{})
}

type occurrenceWalk struct {
	occurrenceWalkOptions
	definitions *ComponentDefinitionResolver
	document    *Document
	styles      *StyleResolver
	visit       func(InstanceOccurrence, func() error) error
	cache       map[[2]ID]InstanceGeometry
	cachedEdits int
	active      map[ID]bool
	count       int
	flow        string
}

type occurrenceScope struct {
	placement string
	geometry  InstanceGeometry
	remaining int
}

// 上下文从内到外排列。同一主组件在不同放置下各有自己的路径和剩余覆盖计数。
type occurrenceContext struct {
	scope             *occurrenceScope
	prefix            string
	scale, outerScale float32
	resize            occurrenceResize
	properties        map[ID]occurrenceProperty
	slotFlow          bool
}

type occurrenceResize struct {
	before, after      [2]float32
	automatic, changed bool
	snapshot           InstanceLayoutSnapshot
	deferSwapFlow      bool
	reuseFlow          *sparseSwapFlow
}

func (w *occurrenceWalk) geometry(ctx context.Context, id, replacement ID) (InstanceGeometry, error) {
	key := [2]ID{id, replacement}
	if cached, ok := w.cache[key]; ok {
		return cached, nil
	}
	geometry, err := w.definitions.effectiveInstanceGeometry(ctx, id, replacement, false)
	if err != nil {
		return InstanceGeometry{}, err
	}
	edits := len(geometry.Overrides) + len(geometry.Derived) + len(geometry.PropertyReplacements)
	if len(w.cache) < 256 && w.cachedEdits+edits <= 8192 {
		w.cache[key] = geometry
		w.cachedEdits += edits
	}
	return geometry, nil
}

func (w *occurrenceWalk) layer(ctx context.Context, source Node, path string, scopes []occurrenceContext, depth int, move occurrenceFlowMove) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	w.count++
	if depth >= 256 || w.count > 200_000 {
		return kiwi.ErrLimit
	}
	if w.active[source.ID] {
		return fmt.Errorf("实例路径 %s 的组件引用形成环", path)
	}
	w.active[source.ID] = true
	defer delete(w.active, source.ID)

	properties, err := w.layerProperties(ctx, source, scopes)
	if err != nil {
		return fmt.Errorf("实例源图层 %s: %w", source.ID, err)
	}
	layer := InstanceOccurrence{Layer: source, Path: path, FillSource: source.ID, StrokeSource: source.ID, Scale: 1}
	layer.FillOutline.Source, layer.StrokeOutline.Source = source.ID, source.ID
	children := append(make([]occurrenceContext, 0, len(scopes)+1), scopes...)
	var own occurrenceScope
	var ownOverride, ownDerived InstanceEdit
	var swappedDefinition, layoutMaster Node
	layoutScope := -1
	var swapLayoutChanged bool
	if len(scopes) != 0 {
		layer.Scale = scopes[0].scale
	}
	layer.PlacementScale = layer.Scale
	layer.effectSource, layer.effectFactor = source.ID, layer.Scale
	if source.Kind == "INSTANCE" {
		var replacement ID
		for _, scope := range scopes {
			if next := scope.replacement(source.ID); next != (ID{}) {
				replacement = next
			}
		}
		geometry, err := w.geometry(ctx, source.ID, replacement)
		if err != nil {
			return fmt.Errorf("实例 %s: %w", path, err)
		}
		own = occurrenceScope{placement: path, geometry: geometry, remaining: len(geometry.Overrides) + len(geometry.Derived) + len(geometry.PropertyReplacements)}
		ownOverride, ownDerived = own.edits(geometry.Definition.String())
		outerScale := layer.Scale
		layer.Scale *= geometry.Scale
		if !finite(layer.Scale) || layer.Scale <= 0 {
			return fmt.Errorf("实例 %s 的累计缩放无效", path)
		}
		if geometry.MissingDefinition {
			layer.Layer = ScaleInstancePlacement(source, outerScale)
			layer.Layer.Children = nil
			layer.Layer.MainSymbol = geometry.Definition
			if err := layer.readRootFields(ctx, w.document, source); err != nil {
				return err
			}
			layer.applyPropertyVisibility(properties.visible)
			if properties.visible.level >= 0 {
				ownOverride.Visible = nil
			}
			if source.HasSize {
				ownOverride.Size = nil
			}
			if geometry.Scale != 1 {
				ownOverride.Transform = nil
				ownOverride = layer.keepPlacedPresentation(ownOverride)
			}
			layer.Layer.Kind = "FRAME"
			if err := layer.applyEdit(ownOverride, InstanceEdit{}, layer.Scale); err != nil {
				return err
			}
			layer.Layer.Kind = "INSTANCE"
		} else {
			if len(w.document.SceneSourceChildren(source)) != 0 {
				return fmt.Errorf("实例 %s 需要渲染插槽内容", path)
			}
			definitionID := geometry.Definition
			definition, found := w.document.Node(definitionID)
			if !found || definition.Kind != "SYMBOL" {
				return fmt.Errorf("实例 %s 的主组件 %s 无效", path, definitionID)
			}
			if w.active[definitionID] {
				return fmt.Errorf("实例路径 %s 的主组件 %s 形成环", path, definitionID)
			}
			w.active[definitionID] = true
			defer delete(w.active, definitionID)
			if err := layer.inheritRoot(ctx, w.document, source, definition, outerScale); err != nil {
				return err
			}
			if geometry.ReplacedDefinition {
				layer.Layer.Name = definition.Name
				if parent, ok := w.document.Node(definition.Parent); ok && parent.ComponentSet {
					layer.Layer.Name = parent.Name
				}
			}
			layer.applyPropertyVisibility(properties.visible)
			if properties.visible.level >= 0 {
				ownOverride.Visible = nil
			}
			// 根尺寸和变换来自放置记录，避免用主组件空间的尺寸使有效轮廓失效。
			if !geometry.ReplacedDefinition || geometry.Scale != 1 {
				ownOverride.Transform = nil
			}
			if source.HasSize {
				ownOverride.Size = nil
			}
			if geometry.Scale != 1 {
				if err := ownOverride.CheckOccurrenceAppearance(layer.Layer, ownOverride.ApplyAppearance(layer.Layer, layer.Scale)); err != nil {
					return fmt.Errorf("实例图层 %s: %w", layer.Path, err)
				}
				ownOverride = layer.keepPlacedPresentation(ownOverride)
			}
			if err := layer.applyEdit(ownOverride, ownDerived, layer.Scale); err != nil {
				return err
			}
			// 根缓存的坐标来自放置记录。仍将缓存交给调用方检查未支持的字段。
			if _, ok := geometry.Derived[geometry.Definition.String()]; ok {
				ownDerived.placementUnits = outerScale
				layer.Edits = append(layer.Edits, ownDerived)
				layer.applyEffectEdit(ownDerived, outerScale)
				layer.noteDerivedPresentation(ownDerived, outerScale)
			}
			before := [2]float32{definition.Width * layer.Scale, definition.Height * layer.Scale}
			after := [2]float32{layer.Layer.Width, layer.Layer.Height}
			if !definition.HasSize || !layer.Layer.HasSize {
				before = after
			}
			inherited := definitionID
			if replacement != (ID{}) {
				inherited = geometry.priorDefinition
			}
			for i, scope := range scopes {
				if next := scope.replacement(source.ID); next != (ID{}) {
					if next != inherited {
						layoutScope = i
					}
					inherited = next
				}
				children[i].prefix += source.ID.String() + "/"
				if inherited != definitionID && scope.scope != nil {
					scope.scope.discard(children[i].prefix)
					children[i].scope = nil
				}
			}
			if layoutScope >= 0 {
				// 外层也可在中间作用域换件后恢复原主组件，其缓存负责最后一次换件的布局。
				swappedDefinition = definition
				layoutMaster = ScaleInstancePlacement(definition, layer.Scale)
			}
			children = append(children, occurrenceContext{})
			copy(children[1:], children[:len(scopes)])
			bindings, err := w.instanceProperties(ctx, source.ID, definitionID, ownOverride, scopes)
			if err != nil {
				return fmt.Errorf("实例 %s: %w", path, err)
			}
			slotFlow := false
			for _, bound := range bindings {
				layer.SlotComponent = layer.SlotComponent || bound.value.Slot
				if bound.value.SlotContent != nil {
					slotFlow = true
				}
			}
			childLayout, changed := w.document.InstanceChildLayout(geometry, "", layer.Layer.Children)
			layoutChanged := InstanceLayoutChanged(ScaleInstancePlacement(definition, layer.Scale).Stack, layer.Layer.Stack)
			if layoutScope >= 0 {
				swapLayoutChanged = layer.Layer.autoLayout() && (before != after || layoutChanged)
				childLayout, changed = InstanceLayoutSnapshot{}, false
			}
			children[0] = occurrenceContext{scope: &own, scale: layer.Scale, outerScale: outerScale, properties: bindings, slotFlow: slotFlow,
				resize: occurrenceResize{before: before, after: after, automatic: layer.Layer.autoLayout(), snapshot: childLayout,
					deferSwapFlow: swapLayoutChanged, changed: changed || layoutChanged}}
		}
	} else {
		if source.Kind == "SYMBOL" {
			return fmt.Errorf("实例 %s 内有主组件定义", path)
		}
		layer.Layer = ScaleInstancePlacement(source, layer.Scale)
		layer.applyPropertyVisibility(properties.visible)
	}
	layer.FillOutline.Scale = [2]float64{float64(layer.Scale), float64(layer.Scale)}
	layer.StrokeOutline.Scale = layer.FillOutline.Scale
	if source.Kind == "INSTANCE" {
		outer := layer.PlacementScale
		if layer.FillOutline.Source == source.ID {
			layer.FillOutline.Scale = [2]float64{float64(outer), float64(outer)}
		}
		if layer.StrokeOutline.Source == source.ID {
			layer.StrokeOutline.Scale = [2]float64{float64(outer), float64(outer)}
		}
		if layer.Definition != (ID{}) {
			// 根轮廓已在放置空间，根缓存的尺寸和变换不参与放置。
			layer.applySavedOutlines(ownDerived, outer)
		}
	}
	first := len(children) - len(scopes)
	propertyCache := -1
	for i, scope := range scopes {
		var override, derived InstanceEdit
		if scope.scope != nil {
			override, derived = scope.scope.edits(scope.prefix + source.ID.String())
		}
		if source.Kind != "INSTANCE" && len(override.ComponentAssignments) != 0 {
			return fmt.Errorf("组件属性赋值的目标 %s 不是实例", path)
		}
		if properties.text.value.Text != nil {
			if derived.TextData != nil {
				return fmt.Errorf("实例图层 %s 含尚未支持的派生文字内容", path)
			}
			if err := properties.text.applyTextOverride(&override, i); err != nil {
				return fmt.Errorf("实例图层 %s: %w", path, err)
			}
		}
		if properties.visible.level > i {
			override.Visible = nil
		}
		previous := layer.Layer
		if source.Kind == "INSTANCE" && own.geometry.MissingDefinition {
			layer.Layer.Kind = "FRAME"
		}
		if err := layer.applyEdit(override, derived, scope.scale); err != nil {
			return err
		}
		if source.Kind == "INSTANCE" && own.geometry.MissingDefinition {
			layer.Layer.Kind = "INSTANCE"
		}
		if i == layoutScope && swappedDefinition.ID != (ID{}) {
			derived = derived.WithSwapLayoutEvidence(override, scope.scope.geometry.LayoutSnapshot,
				swappedDefinition, layer.Layer.Stack, layer.Scale, scope.outerScale)
		}
		layer.noteDerivedPresentation(derived, scope.outerScale)
		before := [2]float32{layer.Layer.Width, layer.Layer.Height}
		// 换版后的流内几何在选择新主组件的作用域校验，此时该层的作者覆盖也已生效。
		if scope.slotFlow && scope.resize.automatic && !layer.Layer.LayoutAbsolute && (scope.resize.changed || scope.resize.before != scope.resize.after) {
			layer.slotLayout = true
		}
		if !(scope.resize.deferSwapFlow || scope.slotFlow) || !scope.resize.automatic || layer.Layer.LayoutAbsolute {
			if err := layer.resize(scope.resize, derived); err != nil {
				if !scope.resize.automatic || layer.Layer.LayoutAbsolute || w.drawing == nil || w.drawing() {
					if flow := scope.resize.reuseFlow; flow == nil || !flow.check(ctx, w, layer.Layer) {
						if ctx.Err() != nil {
							return ctx.Err()
						}
						return err
					}
				}
			}
		}
		after := [2]float32{layer.Layer.Width, layer.Layer.Height}
		child := &children[first+i]
		child.resize = occurrenceResize{before: before, after: after, automatic: layer.Layer.autoLayout(),
			changed: InstanceLayoutChanged(previous.Stack, layer.Layer.Stack) ||
				before != ([2]float32{previous.Width, previous.Height}),
			deferSwapFlow: layoutScope > i && child.scope == nil}
		if child.scope != nil && child.resize.automatic {
			snapshot, changed := w.document.InstanceChildLayout(child.scope.geometry, child.prefix, layer.Layer.Children)
			if i == layoutScope {
				snapshot = snapshot.WithSwapBounds()
				changed = changed || swapLayoutChanged
			}
			child.resize.snapshot, child.resize.changed = snapshot, changed || child.resize.changed
		}
		layer.applySaved(derived, scope.outerScale)
		if properties.text.value.Text != nil && i == max(0, properties.text.level) {
			propertyCache = -1
			if derived.TextMetrics != nil && derived.Path != nil {
				propertyCache = len(layer.Edits) - 1
			}
		}
		// 尺寸缓存描述已放置的子容器，流内后代继续使用同一作用域的差量。
		if child.resize.automatic && after != ([2]float32{layer.Layer.Width, layer.Layer.Height}) {
			child.resize.changed = true
		}
		if i == layoutScope && child.resize.automatic && child.resize.snapshot.Version == 1 &&
			(child.resize.changed || child.resize.before != child.resize.after) {
			original, _ := w.document.Node(source.MainSymbol)
			original = ScaleInstancePlacement(original, layer.Scale)
			child.resize.reuseFlow = &sparseSwapFlow{master: layoutMaster, placed: layer.Layer,
				scopes: children, parentEdits: layer.Edits, owner: first + i, oldStack: original.Stack,
				savedSize: derived.Size != nil && !InstanceLayoutChanged(previous.Stack, layer.Layer.Stack)}
		}
	}
	if err := layer.applyPropertyText(ctx, w.styles, source, properties.text, propertyCache, w.drawing == nil || w.drawing()); err != nil {
		return fmt.Errorf("实例图层 %s: %w", path, err)
	}
	if !finite(layer.Layer.Width) || !finite(layer.Layer.Height) || !finite(layer.Layer.Opacity) {
		return fmt.Errorf("实例图层 %s 的尺寸或透明度无效", path)
	}
	for _, v := range layer.Layer.Transform {
		if !finite(v) {
			return fmt.Errorf("实例图层 %s 的放置变换无效", path)
		}
	}
	childPrefix := path + "/"
	if source.Kind != "INSTANCE" {
		childPrefix = path[:strings.LastIndexByte(path, '/')+1]
	}
	if properties.slot != nil && !own.geometry.MissingDefinition {
		// 内容框本身属于内部页面。实例只显示框内自有图层，并使用插槽在主组件中的位置。
		backing, ok := w.document.Node(*properties.slot)
		if !ok || !backing.IsSlotContent {
			return fmt.Errorf("实例 %s 缺少插槽内容框 %s", path, *properties.slot)
		}
		for _, scope := range children {
			if scope.scope != nil {
				if err := w.discardSlotDefaults(ctx, scope, layer.Layer.Children, depth); err != nil {
					return err
				}
			}
		}
		layer.Layer.Children = backing.Children
		layer.Layer.Width, layer.Layer.Height = backing.Width, backing.Height
		layer.slotLayout = true
		// 本地替换子树没有继承的主组件图层覆盖。嵌套实例会建立自己的作用域。
		children = nil
		childPrefix = path + "/"
	}
	if move.from != move.to && layer.Layer.Transform == move.from {
		layer.Layer.Transform = move.to
	}
	return w.visit(layer, func() error {
		priorFlow := w.flow
		defer func() { w.flow = priorFlow }()
		if flow := layer.Layer.Stack.Flow; flow == "RTL" || flow == "LTR" {
			w.flow = flow
		}
		moves := w.projectOccurrenceTextFlow(ctx, source, layer, children)
		order := slices.All(layer.Layer.Children)
		if w.paintOrder {
			order = w.document.ChildrenInPaintOrder(layer.Layer)
		}
		for _, id := range order {
			child, found := w.document.Node(id)
			if !found {
				return fmt.Errorf("实例 %s 缺少子图层 %s", path, id)
			}
			if err := w.layer(ctx, child, childPrefix+id.String(), children, depth+1, moves[id]); err != nil {
				return err
			}
		}
		if own.remaining != 0 {
			return fmt.Errorf("实例 %s 含未应用的图层覆盖", path)
		}
		return nil
	})
}

// 默认内容被替换后，仍保存在原组件路径上的几何缓存已失去目标。
func (w *occurrenceWalk) discardSlotDefaults(ctx context.Context, parent occurrenceContext, children []ID, depth int) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if depth >= 256 {
		return kiwi.ErrLimit
	}
	for _, id := range children {
		key := parent.prefix + id.String()
		parent.scope.edits(key)
		node, ok := w.document.Node(id)
		if !ok {
			return fmt.Errorf("插槽默认图层不存在: %s", id)
		}
		if node.Kind == "INSTANCE" {
			parent.scope.discard(key + "/")
		} else if err := w.discardSlotDefaults(ctx, parent, node.Children, depth+1); err != nil {
			return err
		}
	}
	return nil
}

func (s occurrenceContext) replacement(id ID) ID {
	if s.scope == nil {
		return ID{}
	}
	return s.scope.geometry.ReplacementAt(s.prefix + id.String())
}

func (s *occurrenceScope) edits(key string) (override, derived InstanceEdit) {
	if edit, ok := s.geometry.Overrides[key]; ok {
		override = edit
		s.remaining--
	}
	if edit, ok := s.geometry.Derived[key]; ok {
		derived = edit
		derived.pairedLiteralMetrics = override.TextData != nil && derived.TextMetrics != nil && len(override.Path) != 0 && slices.Equal(override.Path, derived.Path)
		derived.origin = occurrenceOrigin{placement: s.placement, prefix: key[:strings.LastIndexByte(key, '/')+1]}
		s.remaining--
	}
	if _, ok := s.geometry.PropertyReplacements[key]; ok {
		s.remaining--
	}
	return
}

func (s *occurrenceScope) discard(prefix string) {
	if prefix == "" {
		s.remaining = 0
		return
	}
	for key := range s.geometry.Overrides {
		if strings.HasPrefix(key, prefix) {
			s.remaining--
		}
	}
	for key := range s.geometry.Derived {
		if strings.HasPrefix(key, prefix) {
			s.remaining--
		}
	}
	for key := range s.geometry.PropertyReplacements {
		if strings.HasPrefix(key, prefix) {
			s.remaining--
		}
	}
}

func automaticOccurrence(node Node) bool {
	return node.Stack.Direction != "" && node.Stack.Direction != "NONE"
}

func (o *InstanceOccurrence) inheritRoot(ctx context.Context, document *Document, source, definition Node, outerScale float32) error {
	inherited := ScaleInstancePlacement(definition, o.Scale)
	placed := ScaleInstancePlacement(source, outerScale)
	placed.Kind, placed.Children = "FRAME", definition.Children
	placed.MainSymbol = definition.ID
	o.Definition, o.Layer = definition.ID, placed
	o.FillSource, o.StrokeSource = definition.ID, definition.ID
	o.FillOutline.Source, o.StrokeOutline.Source = definition.ID, definition.ID
	if err := o.readRootFields(ctx, document, source); err != nil {
		return err
	}
	fields := o.rootFields
	o.effectSource, o.effectFactor = definition.ID, o.Scale
	if fields["effects"] || fields["styleIdForEffect"] {
		o.effectSource, o.effectFactor = source.ID, outerScale
	}
	if !placed.HasSize {
		o.Layer.Width, o.Layer.Height, o.Layer.HasSize = inherited.Width, inherited.Height, inherited.HasSize
	}
	if !fields["visible"] {
		o.Layer.Visible = inherited.Visible
	}
	if !fields["blendMode"] {
		o.Layer.BlendMode = inherited.BlendMode
	}
	if !fields["opacity"] {
		o.Layer.Opacity = inherited.Opacity
	}
	if !fields["locked"] {
		o.Layer.Locked = inherited.Locked
	}
	if !fields["cornerRadius"] {
		o.Layer.Radius = inherited.Radius
	}
	if !fields["rectangleCornerRadiiIndependent"] {
		o.Layer.IndependentCorners = inherited.IndependentCorners
	}
	if !fields["cornerSmoothing"] {
		o.Layer.CornerSmoothing = inherited.CornerSmoothing
	}
	for i, set := range placed.CornerRadiiSet {
		if !set {
			o.Layer.CornerRadii[i], o.Layer.CornerRadiiSet[i] = inherited.CornerRadii[i], inherited.CornerRadiiSet[i]
		}
	}
	if !fields["borderStrokeWeightsIndependent"] {
		o.Layer.IndependentStrokeWeights = inherited.IndependentStrokeWeights
	}
	if !fields["strokeWeight"] {
		o.Layer.StrokeWeight = inherited.StrokeWeight
	}
	if !fields["strokeAlign"] {
		o.Layer.StrokeAlign = inherited.StrokeAlign
	}
	if !fields["strokeJoin"] {
		o.Layer.StrokeJoin = inherited.StrokeJoin
	}
	o.Layer.Stack = InheritInstanceStack(placed.Stack, inherited.Stack, fields)
	o.Layer.SizeLimits = InheritInstanceSizeLimits(placed.SizeLimits, inherited.SizeLimits, fields)
	placedAxes := placed.SizeLimits.axes()
	for axis, value := range o.Layer.SizeLimits.axes() {
		if placed.boundSizeLimits&(1<<axis) != 0 {
			*value = *placedAxes[axis]
		}
	}
	if !fields["resizeToFit"] {
		o.Layer.ResizeToFit = inherited.ResizeToFit
	}
	if !fields["frameMaskDisabled"] {
		o.Layer.ClipsContent = inherited.ClipsContent
	}
	o.Layer.ClipsContent = o.Layer.ClipsContent && !o.Layer.ResizeToFit
	if definition.ID == source.MainSymbol && (fields["fillPaints"] || fields["styleIdForFill"]) {
		o.FillSource = source.ID
	}
	if fields["strokePaints"] || fields["styleIdForStrokeFill"] {
		o.StrokeSource = source.ID
	}
	if definition.ID == source.MainSymbol && fields["fillGeometry"] {
		o.FillOutline.Source = source.ID
	}
	if definition.ID == source.MainSymbol && fields["strokeGeometry"] {
		o.StrokeOutline.Source = source.ID
	}
	return nil
}

func (o *InstanceOccurrence) readRootFields(ctx context.Context, document *Document, source Node) error {
	fields := make(map[string]bool, 16)
	fields["size"] = source.HasSize
	o.rootFields = fields
	return document.VisitFields(ctx, source.ID, func(field *kiwi.Field, _ []byte) error {
		switch field.Name {
		case "visible", "opacity", "blendMode", "locked", "cornerRadius", "strokeWeight", "strokeAlign", "strokeJoin",
			"rectangleCornerRadiiIndependent", "cornerSmoothing", "dashPattern", "resizeToFit", "frameMaskDisabled",
			"fillPaints", "styleIdForFill", "borderStrokeWeightsIndependent", "strokePaints", "styleIdForStrokeFill", "fillGeometry", "strokeGeometry",
			"effects", "styleIdForEffect", "stackMode", "stackPrimarySizing", "stackCounterSizing", "stackJustify",
			"stackPrimaryAlignItems", "stackCounterAlign", "stackCounterAlignItems", "stackCounterAlignContent", "stackReverseZIndex",
			"stackSpacing", "stackCounterSpacing", "stackPadding", "stackHorizontalPadding", "stackVerticalPadding",
			"stackPaddingRight", "stackPaddingBottom", "stackWrap", "pluginData", "minSize", "maxSize":
			fields[field.Name] = true
		default:
			if slices.Contains(cornerRadiusFields[:], field.Name) || slices.Contains(strokeSideFields[:], field.Name) {
				fields[field.Name] = true
			}
		}
		return nil
	})
}

func (o InstanceOccurrence) keepPlacedPresentation(edit InstanceEdit) InstanceEdit {
	// 实例记录上的长度属于自身放置空间，缩放完成后恢复这些字段。
	if o.rootFields["strokeWeight"] {
		edit.StrokeWeight = nil
	}
	if o.rootFields["cornerRadius"] {
		edit.CornerRadius = nil
	}
	for i, field := range cornerRadiusFields {
		if o.rootFields[field] {
			edit.CornerRadii[i] = nil
		}
	}
	if o.rootFields["dashPattern"] {
		edit.DashPattern = nil
	}
	if len(edit.StackDistances) != 0 {
		edit.StackDistances = maps.Clone(edit.StackDistances)
		for field := range edit.StackDistances {
			if field != "stackChildPrimaryGrow" && o.rootFields[field] {
				delete(edit.StackDistances, field)
			}
		}
	}
	return edit
}

func (o *InstanceOccurrence) applyEdit(edit, derived InstanceEdit, scale float32) error {
	if edit.Path == nil {
		return nil
	}
	edit.placementUnits = scale
	o.Edits = append(o.Edits, edit)
	o.applyEffectEdit(edit, scale)
	o.notePlacementEdit(edit)
	before := o.Layer
	o.Layer = edit.Place(o.Layer, scale)
	o.Layer = edit.ApplyLayout(o.Layer, scale)
	o.Layer = edit.ApplyAppearance(o.Layer, scale)
	limits, err := edit.ApplySizeLimits(o.Layer.SizeLimits, scale)
	if err != nil {
		return fmt.Errorf("实例图层 %s: %w", o.Path, err)
	}
	o.Layer.SizeLimits = limits
	if lines, declared, err := edit.OccurrenceMaxLines(o.Layer.Kind); err != nil {
		return fmt.Errorf("实例图层 %s: %w", o.Path, err)
	} else if declared && o.Layer.Kind == "TEXT" {
		o.Layer.TextFormat.MaxLines = lines
	}
	if err := edit.CheckOccurrenceLayout(o.Layer); err != nil {
		return fmt.Errorf("实例图层 %s: %w", o.Path, err)
	}
	if err := edit.CheckOccurrenceAppearanceWithGeometry(before, o.Layer, derived); err != nil {
		return fmt.Errorf("实例图层 %s: %w", o.Path, err)
	}
	resizedShape := (before.Width != o.Layer.Width || before.Height != o.Layer.Height) &&
		(o.Layer.SupportsRectCorners() || o.Layer.Kind == "ELLIPSE")
	cornersChanged := edit.HasCornerOverride() && o.Layer.SupportsRectCorners()
	if cornersChanged || o.Layer.Kind == "VECTOR" && edit.CornerRadius != nil || edit.changesStrokeOutline(o.Layer) || resizedShape {
		o.StrokeOutline.Paths = nil
	}
	if cornersChanged || resizedShape {
		o.FillOutline.Paths = nil
	}
	node := &o.Layer
	if edit.Name != nil {
		node.Name = *edit.Name
	}
	if edit.BlendMode != nil {
		node.BlendMode = *edit.BlendMode
	}
	if edit.Locked != nil {
		node.Locked = *edit.Locked
	}
	if edit.Visible != nil {
		node.Visible = *edit.Visible
	}
	if edit.Opacity != nil {
		node.Opacity = *edit.Opacity
	}
	if edit.ClipsContent != nil {
		node.ClipsContent = *edit.ClipsContent && !node.ResizeToFit
	}
	if edit.Mask != nil {
		node.IsMask = *edit.Mask
	}
	if edit.MaskType != nil {
		node.MaskType = *edit.MaskType
	}
	return nil
}

func (o *InstanceOccurrence) notePlacementEdit(edit InstanceEdit) {
	o.literalSize = o.literalSize || edit.Size != nil
	o.literalTransform = o.literalTransform || edit.Transform != nil
	o.literalVisible = o.literalVisible || edit.Visible != nil
	o.literalOpacity = o.literalOpacity || edit.Opacity != nil
	mark := func(field string) {
		if o.literalFields == nil {
			o.literalFields = make(map[string]bool)
		}
		o.literalFields[field] = true
	}
	if edit.CornerRadius != nil {
		mark("CORNER_RADIUS")
	}
	if edit.StrokeWeight != nil {
		mark("STROKE_WEIGHT")
	}
	for axis, field := range sizeLimitProperties {
		if _, declared := edit.Presentation[sizeLimitRecords[axis/2]]; declared {
			mark(field)
		}
	}
	for i, radius := range edit.CornerRadii {
		if radius != nil {
			mark(cornerVariableFields[i])
		}
	}
	for key := range edit.StackDistances {
		switch key {
		case "stackSpacing":
			mark("STACK_SPACING")
		case "stackCounterSpacing":
			mark("STACK_COUNTER_SPACING")
		case "stackVerticalPadding":
			mark("STACK_PADDING_TOP")
		case "stackPaddingRight":
			mark("STACK_PADDING_RIGHT")
		case "stackPaddingBottom":
			mark("STACK_PADDING_BOTTOM")
		case "stackHorizontalPadding":
			mark("STACK_PADDING_LEFT")
		}
	}

}

func (o *InstanceOccurrence) resize(placement occurrenceResize, saved InstanceEdit) error {
	before := o.Layer
	placed, err := InstanceChildPlacement(before, placement.before, placement.after, placement.automatic, placement.changed, saved, placement.snapshot)
	if err != nil {
		return fmt.Errorf("实例图层 %s: %w", o.Path, err)
	}
	o.Layer = placed
	o.scaleVectorOutlines(before)
	if (before.Width != placed.Width || before.Height != placed.Height) && placed.Kind != "VECTOR" && placed.Kind != "LINE" {
		o.FillOutline.Paths, o.StrokeOutline.Paths = nil, nil
	}
	return nil
}

func (o *InstanceOccurrence) scaleVectorOutlines(before Node) {
	if o.Layer.Kind != "VECTOR" && o.Layer.Kind != "LINE" {
		return
	}
	scale := GeometryScale([2]float32{before.Width, before.Height}, [2]float32{o.Layer.Width, o.Layer.Height})
	for i, factor := range scale {
		o.FillOutline.Scale[i] *= factor
		o.StrokeOutline.Scale[i] *= factor
	}
}

func (o *InstanceOccurrence) applySaved(edit InstanceEdit, scale float32) {
	if edit.Path == nil {
		return
	}
	edit.placementUnits = scale
	o.Edits = append(o.Edits, edit)
	o.applyEffectEdit(edit, scale)
	o.literalSize = o.literalSize || edit.Size != nil
	o.literalTransform = o.literalTransform || edit.Transform != nil
	before := o.Layer
	o.Layer = edit.Place(o.Layer, scale)
	if edit.Size != nil {
		// 派生尺寸不隐式改写 Figma 保存的矢量路径。
		if (before.Width != o.Layer.Width || before.Height != o.Layer.Height) && o.Layer.SupportsRectCorners() {
			o.FillOutline.Paths, o.StrokeOutline.Paths = nil, nil
		}
	}
	o.applySavedOutlines(edit, scale)
}

func (o *InstanceOccurrence) applySavedOutlines(edit InstanceEdit, scale float32) {
	if edit.FillGeometry != nil {
		o.FillOutline.origin = edit.origin
		o.FillOutline.Paths = edit.FillGeometry
		o.FillOutline.Scale = [2]float64{float64(scale), float64(scale)}
	}
	if edit.StrokeGeometry != nil {
		o.StrokeOutline.origin = edit.origin
		o.StrokeOutline.Paths = edit.StrokeGeometry
		o.StrokeOutline.Scale = [2]float64{float64(scale), float64(scale)}
	}
}

func (o *InstanceOccurrence) applyEffectEdit(edit InstanceEdit, scale float32) {
	if edit.Effects != nil || edit.EffectStyle != nil {
		o.effectRows, o.effectRef, o.effectFactor = edit.Effects, edit.EffectStyle, scale
	}
}
