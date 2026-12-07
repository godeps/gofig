package prepare

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	figcodec "github.com/godeps/gofig/codec"
	"github.com/godeps/gofig/codec/kiwi"
)

func (p *sceneProjection) expandInstances(ctx context.Context, ids []figcodec.ID, inside, scope map[figcodec.ID]bool) error {
	expansion := componentExpansion{
		scene: p, nativeOnly: scope != nil, inside: inside, imported: newImportedNodeIDs(p, ids), expanded: make(map[figcodec.ID]bool), active: make(map[figcodec.ID]bool),
	}
	if !expansion.stagesOccurrences() {
		expansion.materialized = make(map[figcodec.ID]materializedPlacement)
	}
	if len(p.pendingGenerated) > 0 {
		p.generatedIDs = &expansion.imported
		defer func() { p.generatedIDs = nil }()
	}
	return expandImportedPages(ctx, &expansion, scope)
}

type componentExpansion struct {
	nativeOnly          bool
	scene               *sceneProjection
	inside              map[figcodec.ID]bool
	imported            importedNodeIDs
	expanded            map[figcodec.ID]bool
	active              map[figcodec.ID]bool
	materialized        map[figcodec.ID]materializedPlacement
	rootSourceOverrides map[figcodec.ID]map[string]any
	rootPluginClaims    map[figcodec.ID]instancePluginClaims
	replacementEdits    map[[2]figcodec.ID]figcodec.InstanceGeometry
	missingComponents   map[[2]figcodec.ID]bool
	unavailablePaths    map[unavailableInstancePath]bool
}

type unavailableInstancePath struct {
	owner, definition figcodec.ID
	path              string
}

type materializedPlacement struct {
	node                   figcodec.Node
	savedName              bool
	pluginClaims           instancePluginClaims
	savedFill, savedStroke bool
	sourceOverrides        map[string]any
	textHyperlink          map[string]any
	placedTextSize         *[2]float64
	layoutClaims           placedLayoutClaims
	outlineSize            [2]float64
	affineOrigin           *[2]float64
	savedNetwork           *figcodec.VectorNetworkSource
	outlineScale           float64
	outlines               *instanceOutlines
}

func (e *componentExpansion) expand(ctx context.Context, node figcodec.Node, depth int) error {
	return e.expandAt(ctx, node, node.ID, nil, depth)
}

// expandSlotInstance 直接把内部内容框中的实例展开到最终父层，避免先生成一棵不可见的中间实例树。
func (e *componentExpansion) expandSlotInstance(
	ctx context.Context,
	node figcodec.Node,
	destination, parent figcodec.ID,
	depth int,
) error {
	return e.expandAt(ctx, node, destination, &parent, depth)
}

func (e *componentExpansion) expandAt(
	ctx context.Context,
	node figcodec.Node,
	destination figcodec.ID,
	parent *figcodec.ID,
	depth int,
) error {
	id := node.ID
	if depth >= 256 {
		return kiwi.ErrLimit
	}
	if destination == id && e.expanded[id] {
		return nil
	}
	if e.active[id] {
		return fmt.Errorf("%w: 实例 %s 的组件引用形成环", ErrUnsupported, id)
	}
	e.active[id] = true
	defer delete(e.active, id)
	p := e.scene
	if p.large && p.nodes[id] == nil {
		layer, err := p.projectNode(ctx, node, false)
		if err != nil {
			return err
		}
		p.nodes[id] = layer
	}
	root := p.nodes[id]
	if destination != id {
		root = maps.Clone(root)
		root["id"], root["parentId"] = destination.String(), parent.String()
		root["source"] = occurrenceSource(node, root, p.occurrenceMetadataKeys()...)
		p.nodes[destination] = root
	}
	geometry, err := p.document.EffectiveInstanceGeometry(ctx, id, figcodec.ID{}, !e.nativeOnly)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrUnsupported, err)
	}
	if geometry.MissingDefinition {
		edit := geometry.Overrides[geometry.Definition.String()]
		root["componentScale"] = geometry.Scale
		e.saveRootSourceOverrides(id, edit)
		self, err := p.projectDanglingRootEdit(ctx, root, node, edit, geometry.Scale)
		if err != nil {
			return err
		}
		refreshInstanceLayoutHint(root, nil)
		if _, err := p.resolveLayoutBindings(ctx, id, root, true, node.HasSize || edit.Size != nil); err != nil {
			return err
		}
		if err := p.resolveOccurrencePaintBindings(ctx, id, root); err != nil {
			return err
		}
		root["componentId"], root["childIds"] = geometry.Definition.String(), []string{}
		// 独立缺件作为普通源记录创建；组件模板及其物化副本才有自己的覆盖表。
		rootClaims := preparedMap([]preparedEntry{})
		if e.inside[id] || parent != nil {
			rootClaims = preparedInstanceRootClaims(self, edit)
		}
		root["instanceOverrides"] = map[string]any{"self": rootClaims, "descendants": preparedMap([]preparedEntry{})}
		e.recordMissingComponent(id, geometry.Definition)
		return e.finish(ctx, id, destination)
	}
	if len(p.document.SceneSourceChildren(node)) != 0 {
		return fmt.Errorf("%w: 实例 %s 的插槽内容", ErrUnsupported, id)
	}
	definition, found := p.document.Node(geometry.Definition)
	if !found || definition.Kind != "SYMBOL" {
		return fmt.Errorf("%w: 实例 %s 的主组件不存在", ErrUnsupported, id)
	}
	e.recordUnresolvedInstanceEdits(geometry)
	if err := p.inheritComponentEdits(ctx, root, &node, definition, node.MainSymbol != definition.ID, geometry.Scale); err != nil {
		return err
	}
	if geometry.ReplacedDefinition {
		name, err := p.componentDefaultName(ctx, definition)
		if err != nil {
			return err
		}
		root["name"] = name
	}
	key := definition.ID.String()
	rootEdit := geometry.Overrides[key]
	e.saveRootSourceOverrides(id, rootEdit)
	root["componentScale"] = geometry.Scale
	placedRootEdit := rootEdit
	placedRootEdit.Replacement = nil
	var self []preparedEntry
	if geometry.ReplacedDefinition && geometry.Scale == 1 {
		self, err = p.projectRootEdit(ctx, root, node, placedRootEdit, geometry.Derived[key])
	} else {
		self, err = p.projectInstanceRootEdit(ctx, root, node, placedRootEdit, geometry.Derived[key])
	}
	if err != nil {
		return err
	}
	refreshInstanceLayoutHint(root, nil)
	if _, err := p.resolveLayoutBindings(ctx, id, root, true, node.HasSize || rootEdit.Size != nil); err != nil {
		return err
	}
	if err := p.resolveOccurrencePaintBindings(ctx, id, root); err != nil {
		return err
	}
	delete(geometry.Overrides, key)
	delete(geometry.Derived, key)
	root["componentId"], root["componentScale"] = key, geometry.Scale
	b := projectedOccurrence{expansion: e, geometry: geometry, root: id, descendants: make([]preparedEntry, 0),
		reusable: e.inside[id]}
	placement := instanceResize(definition, node, geometry.Scale, float64(geometry.Scale), nil, isAutomaticLayout(root))
	placement.snapshot, placement.changed = p.document.InstanceChildLayout(geometry, "", definition.Children)
	placement.changed = placement.changed || figcodec.InstanceLayoutChanged(
		figcodec.ScaleInstancePlacement(definition, geometry.Scale).Stack, rootEdit.ApplyLayout(node, 1).Stack)
	bindings, err := p.instanceProperties(ctx, id, definition.ID, rootEdit.ComponentAssignments)
	if err != nil {
		return err
	}
	p.removeMissingSlotAssignments(root, bindings)
	children, err := b.children(
		ctx,
		definition.Children,
		destination,
		placement,
		"",
		nil,
		bindings,
		nil,
		nil,
		nil,
		geometry.Scale,
		depth+1,
	)
	if err != nil {
		return err
	}
	if len(geometry.Overrides) != 0 || len(geometry.Derived) != 0 || len(geometry.PropertyReplacements) != 0 {
		return fmt.Errorf("%w: 实例 %s 的覆盖路径未找到对应图层", ErrUnsupported, id)
	}
	root["childIds"] = children
	syncOccurrenceLayoutBounds(root)
	root["instanceOverrides"] = map[string]any{"self": preparedInstanceRootClaims(self, rootEdit), "descendants": preparedMap(b.descendants)}
	return e.finish(ctx, id, destination)
}

func (e *componentExpansion) stagesOccurrences() bool {
	return e.scene.stage != nil
}

func (e *componentExpansion) finish(ctx context.Context, source, destination figcodec.ID) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	p := e.scene
	if e.stagesOccurrences() {
		var template occurrenceTemplate
		if source == destination && e.inside[source] {
			template = occurrenceTemplate{
				Layer:               p.nodes[destination],
				RootSourceOverrides: e.rootSourceOverrides[source],
				RootPluginClaims:    e.rootPluginClaims[source],
			}
		}
		if err := p.stageProjectionLayer(destination, source, template); err != nil {
			return fmt.Errorf("暂存实例 %s: %w", source, err)
		}
		delete(e.rootSourceOverrides, source)
		delete(e.rootPluginClaims, source)
	}
	if source == destination {
		e.expanded[source] = true
	}
	return nil
}

func (e *componentExpansion) recordUnresolvedInstanceEdits(geometry figcodec.InstanceGeometry) {
	p := e.scene
	for _, path := range geometry.UnavailablePaths {
		key := unavailableInstancePath{owner: geometry.Owner, definition: geometry.Definition, path: path}
		if !e.unavailablePaths[key] {
			if e.unavailablePaths == nil {
				e.unavailablePaths = make(map[unavailableInstancePath]bool)
			}
			e.unavailablePaths[key] = true
			p.diagnostics++
		}
	}
	p.diagnostics += int64(len(geometry.UnmatchedAssignments) + len(geometry.UnmatchedOverrides))
	for _, diagnostic := range geometry.HistoricalPaths {
		// 审阅保留换件历史，原有失配计数只覆盖未被后续结构改动淘汰的路径。
		if diagnostic.Record != "assignment" && (e.nativeOnly || diagnostic.Reason != "replaced-component") {
			p.diagnostics++
		}
	}
	for _, path := range geometry.UnmatchedDerived {
		// 同一失效地址可同时有覆盖声明和派生缓存，只报告一次。
		if !slices.Contains(geometry.UnmatchedOverrides, path) {
			p.diagnostics++
		}
	}
	if (len(geometry.UnmatchedOverrides) != 0 || len(geometry.UnmatchedDerived) != 0) && p.nativeBlock == "" {
		p.nativeBlock = "无法定位目标图层的实例覆盖"
	}
}

func (e *componentExpansion) recordMissingComponent(owner, component figcodec.ID) {
	key := [2]figcodec.ID{owner, component}
	if e.missingComponents[key] {
		return
	}
	if e.missingComponents == nil {
		e.missingComponents = make(map[[2]figcodec.ID]bool)
	}
	e.missingComponents[key] = true
	e.scene.diagnostics++
}

func (e *componentExpansion) saveRootSourceOverrides(id figcodec.ID, edit figcodec.InstanceEdit) {
	if claims := (instancePluginClaims{}).with(edit); claims != (instancePluginClaims{}) {
		if e.rootPluginClaims == nil {
			e.rootPluginClaims = make(map[figcodec.ID]instancePluginClaims)
		}
		e.rootPluginClaims[id] = claims
	}
	if raw := e.scene.instanceSourceOverrides(edit); len(raw) != 0 {
		if e.rootSourceOverrides == nil {
			e.rootSourceOverrides = make(map[figcodec.ID]map[string]any)
		}
		e.rootSourceOverrides[id] = raw
	}
}

// 只有源组件定义里的图层还会被后续实例读取。其他已投影图层可立即暂存。
func (p *sceneProjection) componentDefinitionLayers(ctx context.Context, ids []figcodec.ID) (map[figcodec.ID]bool, error) {
	inside := make(map[figcodec.ID]bool)
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		node, _ := p.document.Node(id)
		if node.Kind != "SYMBOL" || p.document.IsUnprojectedInstanceDescendant(id) {
			continue
		}
		pending := []figcodec.ID{id}
		for len(pending) != 0 {
			current := pending[len(pending)-1]
			pending = pending[:len(pending)-1]
			if inside[current] {
				continue
			}
			inside[current] = true
			if _, resource := p.values.index.Resource(current); resource {
				continue
			}
			child, _ := p.document.Node(current)
			pending = append(pending, p.document.SceneSourceChildren(child)...)
		}
	}
	return inside, nil
}

func (p *sceneProjection) inheritComponentEdits(ctx context.Context, layer map[string]any, node *figcodec.Node, definition figcodec.Node, swapped bool, factor float32) error {
	present := make(map[string]bool)
	if err := p.document.VisitFields(ctx, node.ID, func(field *kiwi.Field, _ []byte) error {
		present[field.Name] = true
		return nil
	}); err != nil {
		return err
	}
	original, err := p.componentLayer(ctx, definition.ID)
	if err != nil {
		return err
	}
	if factor != 1 {
		original = maps.Clone(original)
		scaleComponentLayer(original, factor, float64(factor))
		scalePlacedMetrics(original, float64(factor))
	}
	for _, field := range []struct {
		sources []string
		keys    []string
	}{
		{[]string{"fillPaints", "styleIdForFill"}, []string{"fills", "fillStyleId"}},
		{[]string{"strokePaints", "styleIdForStrokeFill"}, []string{"strokes", "strokeStyleId"}},
		{[]string{"strokeWeight"}, []string{"strokeWeight"}},
		{[]string{"borderTopWeight"}, []string{"borderTopWeight"}},
		{[]string{"borderRightWeight"}, []string{"borderRightWeight"}},
		{[]string{"borderBottomWeight"}, []string{"borderBottomWeight"}},
		{[]string{"borderLeftWeight"}, []string{"borderLeftWeight"}},
		{[]string{"borderStrokeWeightsIndependent"}, []string{"independentStrokeWeights"}},
		{[]string{"cornerRadius"}, []string{"cornerRadius"}},
		{[]string{"rectangleCornerRadiiIndependent"}, []string{"independentCorners"}},
		{[]string{"cornerSmoothing"}, []string{"cornerSmoothing"}},
		{[]string{"exportSettings"}, []string{"exportSettings"}},
		{[]string{"layoutGrids", "styleIdForGrid"}, []string{"layoutGrids"}},
		{[]string{"pluginData"}, []string{"pluginData"}},
		{[]string{"pluginRelaunchData"}, []string{"pluginRelaunchData"}},
		{[]string{"stackChildPrimaryGrow"}, []string{"layoutGrow"}},
		{[]string{"variableModeBySetMap"}, []string{"variableModes"}},
		{[]string{"stackMode"}, []string{"layoutMode"}},
		{[]string{"stackSpacing"}, []string{"itemSpacing"}},
		{[]string{"stackPadding", "stackVerticalPadding"}, []string{"paddingTop"}},
		{[]string{"stackPadding", "stackPaddingRight"}, []string{"paddingRight"}},
		{[]string{"stackPadding", "stackPaddingBottom"}, []string{"paddingBottom"}},
		{[]string{"stackPadding", "stackHorizontalPadding"}, []string{"paddingLeft"}},
		{[]string{"stackPrimarySizing", "stackMode"}, []string{"primaryAxisSizing"}},
		{[]string{"stackCounterSizing"}, []string{"counterAxisSizing"}},
		{[]string{"stackPrimaryAlignItems", "stackJustify"}, []string{"primaryAxisAlign"}},
		{[]string{"stackCounterAlignItems", "stackCounterAlign"}, []string{"counterAxisAlign"}},
		{[]string{"stackWrap"}, []string{"layoutWrap"}},
		{[]string{"stackCounterAlignContent"}, []string{"counterAxisAlignContent"}},
		{[]string{"stackCounterSpacing"}, []string{"counterAxisSpacing"}},
		{[]string{"stackChildAlignSelf"}, []string{"layoutAlignSelf"}},
		{[]string{"stackPositioning"}, []string{"layoutPositioning"}},
		{[]string{"horizontalConstraint"}, []string{"horizontalConstraint"}},
		{[]string{"verticalConstraint"}, []string{"verticalConstraint"}},
		{[]string{"minSize"}, []string{"minWidth", "minHeight"}},
		{[]string{"maxSize"}, []string{"maxWidth", "maxHeight"}},
		{[]string{"targetAspectRatio"}, []string{"targetAspectRatio"}},
		{[]string{"symbolDescription"}, []string{"symbolDescription"}},
		{[]string{"symbolLinks"}, []string{"symbolLinks"}},
		{[]string{"visible"}, []string{"visible"}},
		{[]string{"opacity"}, []string{"opacity"}},
		{[]string{"locked"}, []string{"locked"}},
		{[]string{"frameMaskDisabled"}, []string{"clipsContent"}},
		{[]string{"strokeAlign"}, []string{"strokeAlign"}},
		{[]string{"strokeJoin"}, []string{"strokeJoin"}},
		{[]string{"strokeCap"}, []string{"strokeCap"}},
		{[]string{"dashPattern"}, []string{"dashPattern"}},
		{[]string{"miterLimit"}, []string{"strokeMiterLimit"}},
	} {
		declared := slices.ContainsFunc(field.sources, func(key string) bool { return present[key] })
		if declared && (!swapped || field.sources[0] != "fillPaints") {
			continue
		}
		for _, key := range field.keys {
			if value, exists := original[key]; exists {
				layer[key] = value
			}
		}
		if field.keys[0] == "fills" || field.keys[0] == "strokes" {
			inheritInstancePaintBindings(layer, original, field.keys[0])
		}
		if field.keys[0] == "strokes" && present["strokeWeight"] && layer["strokeWeight"] != original["strokeWeight"] {
			// The instance can own the width while inheriting the new component's paints.
			strokes, _ := layer["strokes"].([]map[string]any)
			if len(strokes) != 0 {
				placed := slices.Clone(strokes)
				for i, stroke := range strokes {
					placed[i] = maps.Clone(stroke)
					placed[i]["weight"] = layer["strokeWeight"]
				}
				layer["strokes"] = placed
			}
		}
	}
	if err := p.inheritComponentVariableBindings(layer, original, factor); err != nil {
		return err
	}
	if inherited, _ := original["variableModes"].(map[string]string); len(inherited) != 0 {
		modes := maps.Clone(inherited)
		local, _ := layer["variableModes"].(map[string]string)
		maps.Copy(modes, local)
		layer["variableModes"] = modes
	}
	corners := p.sourceCornerRadii[node.ID]
	for i, key := range sceneCorners {
		if !corners[i] && p.sourceCornerRadii[definition.ID][i] {
			layer[key], corners[i] = original[key], true
		}
		if !corners[i] {
			layer[key] = layer["cornerRadius"]
		}
	}
	p.recordCornerRadii(node.ID, corners)
	if !present["resizeToFit"] {
		node.ResizeToFit = definition.ResizeToFit
	}
	if node.ResizeToFit {
		layer["clipsContent"] = false
	}
	scaled := figcodec.ScaleInstancePlacement(definition, factor)
	node.Stack = figcodec.InheritInstanceStack(node.Stack, scaled.Stack, present)
	if p.nativeOnly {
		node.SizeLimits = figcodec.InheritInstanceSizeLimits(node.SizeLimits, scaled.SizeLimits, present)
		projectSizeLimits(layer, node.SizeLimits)
	}
	projectOccurrenceStack(layer, node.Stack)
	if !present["effects"] && !present["styleIdForEffect"] {
		for _, key := range []string{"effects", "effectStyleId"} {
			if value, exists := original[key]; exists {
				layer[key] = value
			}
		}
		p.inheritEffectBindings(layer, original)
	}
	// 实例根沿用组件缓存的原轮廓。放置尺度由外层几何与实例属性表达。
	for _, key := range []string{"fillGeometry", "strokeGeometry"} {
		if value, exists := original[key]; !present[key] && exists {
			layer[key] = value
		}
	}
	if swapped {
		delete(layer, "fillStyleId")
		if link, ok := original["fillStyleId"]; ok {
			layer["fillStyleId"] = link
		}
	}
	return nil
}

type projectedOccurrence struct {
	expansion      *componentExpansion
	geometry       figcodec.InstanceGeometry
	root           figcodec.ID
	descendants    []preparedEntry
	swappedTargets map[string]figcodec.ID
	reusable       bool
}

type occurrenceResize struct {
	before, after [2]float32
	// 路径尺寸单独保留双精度，供后代继续计算约束比例。
	outlineBefore, outlineAfter [2]float64
	outlineScale                float64
	resizeSteps                 []outlineResizeStep
	automatic, changed          bool
	snapshot                    figcodec.InstanceLayoutSnapshot
}

func instanceResize(definition, node figcodec.Node, factor float32, outlineScale float64, saved *[2]float32, automatic bool) occurrenceResize {
	after := [2]float32{node.Width, node.Height}
	if saved != nil {
		after = *saved
	}
	placement := occurrenceResize{
		before: [2]float32{definition.Width * factor, definition.Height * factor}, after: after,
		outlineBefore: scaledOutlineSize([2]float64{float64(definition.Width), float64(definition.Height)}, outlineScale),
		outlineAfter:  [2]float64{float64(after[0]), float64(after[1])}, outlineScale: outlineScale,
		automatic: automatic,
	}
	if !definition.HasSize || !node.HasSize {
		placement.before = placement.after
		placement.outlineBefore = placement.outlineAfter
	}
	return placement
}

type occurrenceEditScope struct {
	enclosingScale float64
	prefix         string
	geometry       figcodec.InstanceGeometry
	claims         *[]preparedEntry
}

// 只有外层放置中的赋值会随下一次放置重新计算。实例自己的声明保持字面值。
type assignedVisibility bool

func (e *componentExpansion) editsForReplacement(ctx context.Context, owner, component figcodec.ID) (figcodec.InstanceGeometry, error) {
	key := [2]figcodec.ID{owner, component}
	if edits, found := e.replacementEdits[key]; found {
		return edits, nil
	}
	edits, err := e.scene.document.EffectiveInstanceGeometry(ctx, owner, component, !e.nativeOnly)
	if err != nil {
		return figcodec.InstanceGeometry{}, fmt.Errorf("实例 %s 选择主组件 %s: %w", owner, component, err)
	}
	if e.replacementEdits == nil {
		e.replacementEdits = make(map[[2]figcodec.ID]figcodec.InstanceGeometry)
	}
	e.replacementEdits[key] = edits
	e.recordUnresolvedInstanceEdits(edits)
	return edits, nil
}

func isAutomaticLayout(layer map[string]any) bool {
	mode, _ := layer["layoutMode"].(string)
	return mode != "" && mode != "NONE"
}

func (b *projectedOccurrence) children(ctx context.Context, source []figcodec.ID, parent figcodec.ID,
	placement occurrenceResize, prefix string, links []map[string]string, bindings map[figcodec.ID]figcodec.ComponentPropertyValue,
	replacedScope *[]preparedEntry, visibleClaims map[string]any, localScopes []occurrenceEditScope, factor float32, depth int) ([]string, error) {
	if depth >= 256 {
		return nil, kiwi.ErrLimit
	}
	e, p := b.expansion, b.expansion.scene
	ids := make([]string, 0, len(source))
	for _, id := range source {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		priorPlacement, materialized := e.materialized[id]
		node := priorPlacement.node
		var template occurrenceTemplate
		if !materialized {
			var found bool
			node, found = p.document.Node(id)
			if found && node.Kind == "INSTANCE" {
				if err := e.expand(ctx, node, depth+1); err != nil {
					return nil, fmt.Errorf("嵌套实例 %s: %w", id, err)
				}
			}
			// 源实例可能刚展开；派生层始终由组件模板恢复。
			if stored := p.staged[id]; stored.template {
				var err error
				template, err = p.readComponentTemplate(ctx, id, stored)
				if err != nil {
					return nil, err
				}
				if template.Placement != nil {
					priorPlacement, err = template.Placement.restore(p.document)
					if err != nil {
						return nil, err
					}
					node, materialized = priorPlacement.node, true
				}
			}
			if !found && !materialized {
				return nil, fmt.Errorf("%w: 缺少组件图层 %s", ErrUnsupported, id)
			}
		}
		if node.Kind == "SYMBOL" {
			return nil, fmt.Errorf("%w: 实例内部的主组件定义 %s", ErrUnsupported, id)
		}
		if len(p.nodes)+len(p.staged) >= int(p.nodeBudget()) {
			return nil, p.nodeLimitError()
		}
		key := prefix + node.ID.String()
		synthetic := e.imported.mint()
		override, derived := b.geometry.Overrides[key], b.geometry.Derived[key]
		sourceLengths := instanceLengths(override, float64(b.geometry.Scale))
		replacementID := b.geometry.ReplacementAt(key)
		if replacementID == (figcodec.ID{}) {
			for _, scope := range localScopes {
				path := strings.TrimPrefix(key, scope.prefix)
				replacementID = scope.geometry.ReplacementAt(path)
				if replacementID != (figcodec.ID{}) {
					break
				}
			}
		}
		original := template.Layer
		var err error
		if original == nil {
			original, err = p.componentLayer(ctx, id)
			if err != nil {
				return nil, err
			}
		}
		if original == nil {
			return nil, fmt.Errorf("缺少实例的源图层 %s", id)
		}
		var replacement figcodec.Node
		copy := maps.Clone(original)
		if materialized && copy["type"] == "TEXT" {
			bound, _ := copy["boundVariables"].(map[string]string)
			if bound["text"] != "" && copy["text"] != node.Text {
				copy["text"] = node.Text
			}
		}
		inheritedScale := float32(1)
		switch value := original["componentScale"].(type) {
		case float32:
			inheritedScale = value
		case float64:
			inheritedScale = float32(value)
		}
		inheritedOutlineScale := float64(inheritedScale)
		if materialized {
			inheritedOutlineScale = priorPlacement.outlineScale
		}
		// 同一个组件可能同时由内外层属性选择，保留已生效的子层和继承覆盖。
		replaceComponent := replacementID != (figcodec.ID{}) && copy["componentId"] != replacementID.String()
		if replacementID != (figcodec.ID{}) {
			delete(b.geometry.PropertyReplacements, key)
		}
		layoutClaims := priorPlacement.layoutClaims
		pluginClaims := priorPlacement.pluginClaims
		if !materialized && node.Kind == "INSTANCE" {
			pluginClaims = e.rootPluginClaims[id]
			if template.Layer != nil {
				pluginClaims = template.RootPluginClaims
			}
		}
		var replacementGeometry figcodec.InstanceGeometry
		if replaceComponent {
			replacementGeometry, err = e.editsForReplacement(ctx, node.ID, replacementID)
			if err != nil {
				return nil, err
			}
			p.markReplacedChildren(original, links)
			if len(links) != 0 {
				if b.swappedTargets == nil {
					b.swappedTargets = make(map[string]figcodec.ID)
				}
				b.swappedTargets[synthetic.String()] = replacementID
			}
			priorComponent, _ := copy["componentId"].(string)
			priorID, _ := figcodec.ParseID(priorComponent)
			_, priorFound := p.document.Node(priorID)
			if replacementGeometry.MissingDefinition || !priorFound {
				physical, _ := p.document.Node(node.ID)
				copy, err = p.projectNode(ctx, physical, false)
				if err != nil {
					return nil, err
				}
				copy["componentScale"] = replacementGeometry.Scale
				if replacementGeometry.MissingDefinition {
					e.recordMissingComponent(node.ID, replacementID)
				} else {
					replacement, _ = p.document.Node(replacementID)
					if err := p.inheritComponentEdits(ctx, copy, &physical, replacement, true, inheritedScale); err != nil {
						return nil, err
					}
					copy["name"], err = p.componentDefaultName(ctx, replacement)
					if err != nil {
						return nil, err
					}
				}
				rootEdit := replacementGeometry.Overrides[replacementID.String()]
				self, err := p.projectDanglingRootEdit(ctx, copy, physical, rootEdit, replacementGeometry.Scale)
				if err != nil {
					return nil, err
				}
				copy["componentId"] = replacementID.String()
				copy["instanceOverrides"] = map[string]any{"self": preparedInstanceRootClaims(self, rootEdit), "descendants": preparedMap(nil)}
				// 外层要求在新的根上求值，以免旧组件的布局及根覆盖泄漏到当前放置。
				node = instancePlacement(physical, copy, rootEdit, figcodec.InstanceEdit{})
				layoutClaims = placedLayoutClaims{}
				pluginClaims = (instancePluginClaims{}).with(rootEdit)
			} else {
				copy, replacement, err = p.projectReplacement(ctx, node, copy, replacementID, synthetic, inheritedScale, pluginClaims)
				if err != nil {
					return nil, err
				}
				layoutClaims.restore(copy, original)
				if priorPlacement.savedName {
					copy["name"] = original["name"]
				}
				// 祖先实例可按放置的 ID 保存轮廓，包括声明空路径。替换只重建主组件提供的轮廓。
				if priorPlacement.savedFill {
					copy["fillGeometry"] = original["fillGeometry"]
				}
				if priorPlacement.savedStroke {
					copy["strokeGeometry"] = original["strokeGeometry"]
				}
			}
		}
		copy["id"], copy["parentId"] = synthetic.String(), parent.String()
		if !replaceComponent {
			p.inheritEffectBindings(copy, original)
		}
		p.recordCornerRadii(synthetic, p.sourceCornerRadii[id])
		if node.Kind != "INSTANCE" && !materialized {
			copy["componentId"] = id.String()
		}
		componentScale := factor * inheritedScale
		outlineScale := inheritedOutlineScale * placement.outlineScale
		copy["componentScale"], copy["source"] = outlineScale, occurrenceSource(node, copy, p.occurrenceMetadataKeys()...)
		sourceOverrides := priorPlacement.sourceOverrides
		if !materialized && node.Kind == "INSTANCE" {
			sourceOverrides = e.rootSourceOverrides[id]
			if template.Layer != nil {
				sourceOverrides = template.RootSourceOverrides
			}
		}
		if replaceComponent {
			sourceOverrides = p.instanceSourceOverrides(replacementGeometry.Overrides[replacementID.String()])
		}
		if replaceComponent || !materialized {
			applyOccurrenceSourceOverrides(node, copy, sourceOverrides)
		}
		projectAssignmentScales(copy, outlineScale)
		textPlacement := componentTextBinding{rebound: materialized, hyperlink: priorPlacement.textHyperlink}
		if node.Kind == "TEXT" || node.Kind == "TEXT_PATH" {
			for i := len(localScopes) - 1; i >= 0; i-- {
				scope := localScopes[i]
				if link := scope.geometry.Overrides[strings.TrimPrefix(key, scope.prefix)].Hyperlink; link != nil {
					textPlacement.hyperlink = link
				}
			}
			if override.Hyperlink != nil {
				textPlacement.hyperlink = override.Hyperlink
			}
		}
		propertyText, err := p.applyInstanceProperties(ctx, copy, &node, b.root, bindings, replacementID != (figcodec.ID{}), textPlacement)
		if err != nil {
			return nil, err
		}
		slotContent, err := p.assignedSlotContent(copy, bindings)
		if err != nil {
			return nil, err
		}
		if slotContent != nil {
			b.discardSlotDefaultEdits(prefix, node.Children)
		}
		// The sparse layer is authoritative: an absent constraint means MIN, even
		// when a previously materialized component used SCALE.
		node.HorizontalConstraint, _ = copy["horizontalConstraint"].(string)
		node.VerticalConstraint, _ = copy["verticalConstraint"].(string)
		if positioning, ok := copy["layoutPositioning"].(string); ok {
			node.LayoutAbsolute = positioning == "ABSOLUTE"
		}
		outlineSize := [2]float64{float64(node.Width), float64(node.Height)}
		if materialized {
			outlineSize = priorPlacement.outlineSize
		}
		origin := [2]float64{float64(node.Transform[2]), float64(node.Transform[5])}
		if priorPlacement.affineOrigin != nil {
			origin = *priorPlacement.affineOrigin
		} else if materialized && translation(node.Transform) {
			for axis, key := range [2]string{"x", "y"} {
				if v, ok := original[key].(float64); ok {
					origin[axis] = v
				}
			}
		}
		outlineBefore := scaledOutlineSize(outlineSize, placement.outlineScale)
		if placement.outlineScale != 1 {
			scalePlacedMetrics(copy, placement.outlineScale)
		}
		if factor != 1 {
			if copy["textPathData"] != nil {
				return nil, fmt.Errorf("%w: 实例图层 %s 含缩放的路径文字", ErrUnsupported, id)
			}
			node = figcodec.ScaleInstancePlacement(node, factor)
			scaleComponentLayer(copy, factor, placement.outlineScale)
			if p.nativeOnly {
				scaleDimensions(copy, factor, "minWidth", "minHeight", "maxWidth", "maxHeight")
			}
			if err := projectPlacement(copy, node); err != nil {
				return nil, err
			}
		}
		ownPlacedSize := [2]float32{node.Width, node.Height}
		ownOutlineSize := outlineBefore
		if size := override.Size; size != nil {
			outlineBefore = scaledOutlineSize([2]float64{float64(size[0]), float64(size[1])}, float64(b.geometry.Scale))
		}
		if b.geometry.Scale != 1 {
			override = scaleComponentEdit(override, b.geometry.Scale)
		}
		if p.nativeOnly {
			node.SizeLimits = projectedSizeLimits(copy)
			if replaceComponent {
				derived = derived.WithSwapLayoutEvidence(override, b.geometry.LayoutSnapshot, replacement, node.Stack, componentScale, 1)
			}
		}
		inheritedStack := node.Stack
		inheritedSize := [2]float32{node.Width, node.Height}
		node = override.ApplyLayout(node, 1)
		node = override.Place(node, 1)
		if visible, ok := copy["visible"].(bool); ok {
			node.Visible = visible
		}
		if override.Visible != nil {
			node.Visible = *override.Visible
		}
		before := [2]float32{node.Width, node.Height}
		priorTransform := node.Transform
		placedNode, placeErr := figcodec.InstanceChildPlacement(node, placement.before, placement.after, placement.automatic, placement.changed, derived, placement.snapshot)
		if placeErr != nil && p.nativeBlock == "" {
			reason := fmt.Sprintf("图层 %s %s", id, placeErr)
			if placement.automatic && !node.LayoutAbsolute && p.checkDrawing != nil {
				if err := p.checkPlacedDrawing(ctx, b.root, reason); err != nil {
					return nil, err
				}
			} else {
				p.nativeBlock = fmt.Sprintf("实例 %s 的%s", b.root, reason)
			}
		}
		if placeErr == nil {
			node = placedNode
		}
		after := [2]float32{node.Width, node.Height}
		outlineAfter := outlineBefore
		resizable := node.HasSize && (!placement.automatic || node.LayoutAbsolute)
		if resizable {
			constraints := [2]string{node.HorizontalConstraint, node.VerticalConstraint}
			outlineAfter = resizeOutlineSize(outlineBefore, placement.outlineBefore, placement.outlineAfter, constraints)
			if override.Size == nil {
				ownOutlineSize = outlineAfter
			} else {
				ownOutlineSize = resizeOutlineSize(ownOutlineSize, placement.outlineBefore, placement.outlineAfter, constraints)
			}
		}
		var childResizeSteps []outlineResizeStep
		if len(placement.resizeSteps) != 0 && override.Size == nil {
			constraints := [2]string{node.HorizontalConstraint, node.VerticalConstraint}
			outlineAfter, childResizeSteps = placeNestedOutlineSize(outlineSize, placement.resizeSteps, constraints, resizable)
			ownOutlineSize = outlineAfter
		}
		if placement.before != placement.after && resizable && placeErr == nil {
			if override.Size == nil {
				ownPlacedSize = after
			} else {
				authoredPlacement := node
				authoredPlacement.Width, authoredPlacement.Height = ownPlacedSize[0], ownPlacedSize[1]
				authoredPlacement = figcodec.ResizeInstanceChild(authoredPlacement, placement.before, placement.after)
				ownPlacedSize = [2]float32{authoredPlacement.Width, authoredPlacement.Height}
			}
		}
		if override.Size != nil {
			override.Size = &[2]float32{node.Width, node.Height}
		}
		if override.Transform != nil {
			transform := node.Transform
			override.Transform = &transform
		}
		// 准备包的约束、几何和变量保留逐次放置后的双精度值，原生编辑图仍使用 FIG 的字段精度。
		if before != after || resizable && placement.outlineBefore != placement.outlineAfter || len(childResizeSteps) != 0 {
			copy["width"], copy["height"] = outlineAfter[0], outlineAfter[1]
		}
		if before != after || priorTransform != node.Transform {
			if err := projectPlacement(copy, node); err != nil {
				return nil, err
			}
		}
		var affineOrigin *[2]float64
		if override.Transform == nil && derived.Transform == nil {
			origin = scaledOutlineSize(origin, placement.outlineScale)
			if resizable {
				constraints := [2]string{node.HorizontalConstraint, node.VerticalConstraint}
				for axis, constraint := range constraints {
					before, after := placement.outlineBefore[axis], placement.outlineAfter[axis]
					switch constraint {
					case "SCALE":
						if before > 0 {
							origin[axis] *= after / before
						}
					case "CENTER":
						origin[axis] += (after - before) / 2
					case "MAX":
						origin[axis] += after - before
					}
				}
			}
			projectSceneTransform(copy, node, origin, outlineAfter)
			if !translation(node.Transform) && origin != [2]float64{float64(node.Transform[2]), float64(node.Transform[5])} {
				affineOrigin = &origin
			}
		}
		var outlines *instanceOutlines
		if node.Kind == "VECTOR" {
			outlines, err = resizeInstanceOutlines(ctx, copy, outlineBefore, outlineAfter, placement.outlineScale, priorPlacement.outlines, derived)
			if err != nil {
				return nil, fmt.Errorf("实例图层 %s 的矢量缩放: %w", id, err)
			}
		}
		savedNetwork := priorPlacement.savedNetwork
		if copy["vectorNetwork"] != nil {
			// 直线的归一化网络只有一个可缩放的轴。
			if err := p.placeOccurrenceNetwork(ctx, copy, node.ID, savedNetwork, outlineSize, outlineAfter, derived.Size); err != nil {
				return nil, fmt.Errorf("实例图层 %s 的网络缩放: %w", id, err)
			}
		}
		// The saved box and the glyph layout have different owners. Rebinding text
		// can invalidate the glyphs without changing an inner placement's box.
		textSize := priorPlacement.placedTextSize
		if textSize != nil && placement.outlineScale != 1 {
			scaled := scaledOutlineSize(*textSize, placement.outlineScale)
			textSize = &scaled
		}
		var localClaims []preparedEntry
		for i := len(localScopes) - 1; i >= 0; i-- {
			scope := localScopes[i]
			path := strings.TrimPrefix(key, scope.prefix)
			innerEdit, editFound := scope.geometry.Overrides[path]
			innerDerived, derivedFound := scope.geometry.Derived[path]
			if !editFound && !derivedFound {
				continue
			}
			// 结构替换已在上方按内外层优先级选定。
			innerEdit.Replacement = nil
			if copy["type"] == "TEXT" && innerDerived.Size != nil {
				textSize = placedTextBox(*innerDerived.Size, scope.enclosingScale)
			}
			if innerEdit.Transform != nil || innerDerived.Transform != nil {
				affineOrigin = nil
			}
			if innerDerived.VectorNetwork != nil {
				source := innerDerived.VectorNetwork.CoordinateSource()
				savedNetwork = &source
			}
			innerLengths := instanceLengths(innerEdit, placement.outlineScale)
			pluginClaims = pluginClaims.with(innerEdit)
			if factor != 1 {
				innerEdit = scaleComponentEdit(innerEdit, factor)
			}
			claims, err := p.projectPlacedInstanceEdit(ctx, copy, node, b.root, innerEdit, innerDerived, propertyText, factor, innerLengths)
			if err != nil {
				return nil, err
			}
			if node.Kind == "INSTANCE" {
				layoutClaims = layoutClaims.with(innerEdit, claims)
			}
			if scope.claims == replacedScope {
				localClaims = append(localClaims, claims...)
			} else if len(claims) != 0 {
				*scope.claims = append(*scope.claims, preparedEntry{synthetic.String(), preparedOverrideFields(claims)})
			}
		}
		if derived.VectorNetwork != nil {
			source := derived.VectorNetwork.CoordinateSource()
			savedNetwork = &source
		}
		edits, err := p.projectPlacedInstanceEdit(ctx, copy, node, b.root, override, derived, propertyText, b.geometry.Scale, sourceLengths)
		if err != nil {
			return nil, err
		}
		if node.Kind == "INSTANCE" {
			layoutClaims = layoutClaims.with(override, edits)
		}
		if copy["type"] == "TEXT" && derived.Size != nil {
			textSize = placedTextBox(*derived.Size, 1)
		}
		refreshInstanceLayoutHint(copy, textSize)
		unresolvedText, _ := copy["text"].(string)
		textBindingChanged, err := p.resolveLayoutBindings(ctx, id, copy, true, override.Size != nil || derived.Size != nil)
		if err != nil {
			return nil, err
		}
		if textBindingChanged {
			textSize = nil
		}
		if err := p.resolveOccurrencePaintBindings(ctx, id, copy); err != nil {
			return nil, err
		}
		delete(b.geometry.Overrides, key)
		delete(b.geometry.Derived, key)
		if replaceComponent && replacedScope == nil && override.Replacement == nil {
			edits = append(edits, preparedEntry{"componentId", copy["componentId"]})
		}
		if hasVisibilityAssignment(copy, bindings) {
			visible, _ := copy["visible"].(bool)
			if visibleClaims == nil {
				if override.Visible == nil {
					edits = append(edits, preparedEntry{"visible", visible})
				}
			} else {
				visibleClaims[synthetic.String()] = assignedVisibility(visible)
			}
		}
		if replacedScope == nil {
			edits = append(edits, preparedEntry{"sourceComponentId", id.String()})
		} else {
			origin := append(localClaims, preparedEntry{"sourceComponentId", id.String()})
			if replaceComponent {
				origin = append(origin, preparedEntry{"componentId", copy["componentId"]})
			}
			*replacedScope = append(*replacedScope, preparedEntry{synthetic.String(), preparedOverrideFields(origin)})
		}
		if len(edits) != 0 {
			b.descendants = append(b.descendants, preparedEntry{synthetic.String(), preparedOverrideFields(edits)})
		}
		p.nodes[synthetic] = copy
		for _, scope := range links {
			scope[id.String()] = synthetic.String()
		}
		var nestedLinks map[string]string
		childScope, childVisibility := replacedScope, visibleClaims
		childLocalScopes := localScopes
		childSource, childPrefix, childLinks, childBindings := node.Children, prefix, links, bindings
		copiedChildren := !replaceComponent && (materialized || node.Kind == "INSTANCE")
		if copiedChildren {
			childSource, err = preparedChildIDs(original)
			if err != nil {
				return nil, err
			}
		}
		if node.Kind == "INSTANCE" {
			childPrefix = key + "/"
			nestedLinks = make(map[string]string)
			childLinks = append(slices.Clone(links), nestedLinks)
			childVisibility = make(map[string]any)
			// 子实例已应用其主组件默认值及自身赋值。这里只有外层对该放置的新增赋值。
			childBindings = figcodec.ComponentPropertyAssignments(override.ComponentAssignments)
		}
		childPlacement := occurrenceResize{
			before: before, after: after, outlineBefore: outlineBefore, outlineAfter: outlineAfter,
			outlineScale: placement.outlineScale, resizeSteps: childResizeSteps, automatic: isAutomaticLayout(copy),
			changed: figcodec.InstanceLayoutChanged(inheritedStack, node.Stack) || inheritedSize != before,
		}
		childScale := factor
		if derived.Size != nil && childPlacement.automatic && after != *derived.Size {
			childPlacement.changed = true
		}
		if replaceComponent {
			newScope := make([]preparedEntry, 0)
			childScope = &newScope
			childScale = componentScale
			node.MainSymbol = replacementID
			childSource = replacement.Children
			// 子层按此实例自己的尺寸放置，外层派生缓存只影响被记录的图层。
			childPlacement = instanceResize(replacement, node, childScale, outlineScale, &ownPlacedSize, childPlacement.automatic)
			childPlacement.outlineAfter = ownOutlineSize
			if replacement.HasSize && node.HasSize && inheritedOutlineScale != 1 && placement.outlineScale != 1 {
				// A swapped subtree is expanded directly. Replay the replacement's
				// resize in its own coordinates before scaling it into the owner.
				localBefore := scaledOutlineSize([2]float64{float64(replacement.Width), float64(replacement.Height)}, inheritedOutlineScale)
				steps := []outlineResizeStep{{factor: inheritedOutlineScale, before: localBefore, after: outlineSize}}
				if len(childResizeSteps) != 0 {
					steps = append(steps, childResizeSteps...)
				} else {
					steps = append(steps, outlineResizeStep{factor: placement.outlineScale, before: scaledOutlineSize(outlineSize, placement.outlineScale), after: ownOutlineSize})
				}
				childPlacement.resizeSteps = steps
			}
			if !replacement.HasSize || !node.HasSize {
				childPlacement.outlineBefore = ownOutlineSize
			}
			if !replacementGeometry.MissingDefinition {
				childBindings, err = p.instanceProperties(ctx, node.ID, replacementID, layoutClaims.Assignments)
				if err != nil {
					return nil, err
				}
				childLocalScopes = append(slices.Clone(localScopes), occurrenceEditScope{prefix: childPrefix, geometry: replacementGeometry, claims: childScope, enclosingScale: placement.outlineScale})
			}
		}
		if node.Kind == "INSTANCE" {
			p.removeMissingSlotAssignments(copy, childBindings)
		}
		layoutSource := childSource
		if copiedChildren {
			layoutSource, err = e.occurrenceChildSources(childSource)
			if err != nil {
				return nil, err
			}
		}
		snapshot, changed := p.document.InstanceChildLayout(b.geometry, childPrefix, layoutSource)
		if replaceComponent {
			snapshot = snapshot.WithSwapBounds()
		}
		childPlacement.snapshot, childPlacement.changed = snapshot, changed || childPlacement.changed
		var children []string
		if slotContent != nil {
			children, err = b.slotChildren(ctx, *slotContent, synthetic, depth+1)
		} else {
			children, err = b.children(
				ctx,
				childSource,
				synthetic,
				childPlacement,
				childPrefix,
				childLinks,
				childBindings,
				childScope,
				childVisibility,
				childLocalScopes,
				childScale,
				depth+1,
			)
		}
		if err != nil {
			return nil, err
		}
		copy["childIds"] = children
		syncOccurrenceLayoutBounds(copy)
		if nestedLinks != nil {
			var replacement []preparedEntry
			if replaceComponent {
				replacement = *childScope
			}
			copy["instanceOverrides"], err = b.copyNestedClaims(synthetic, copy["instanceOverrides"], nestedLinks, childVisibility, replacement)
			if err != nil {
				return nil, err
			}
		}
		if raw := p.instanceSourceOverrides(override); len(raw) != 0 {
			if len(sourceOverrides) == 0 {
				sourceOverrides = raw
			} else {
				sourceOverrides = maps.Clone(sourceOverrides)
				maps.Copy(sourceOverrides, raw)
			}
		}
		if derived.Size != nil {
			outlineAfter = [2]float64{float64(derived.Size[0]), float64(derived.Size[1])}
		}
		if p.nativeOnly {
			node.SizeLimits = projectedSizeLimits(copy)
		}
		storedNode := instancePlacement(node, copy, override, derived)
		if textBindingChanged {
			storedNode.Text = unresolvedText
		}
		placed := materializedPlacement{
			outlineSize: outlineAfter, outlineScale: outlineScale, outlines: outlines, affineOrigin: affineOrigin, savedNetwork: savedNetwork,
			node:            storedNode,
			savedName:       priorPlacement.savedName || override.Name != nil,
			savedFill:       priorPlacement.savedFill || derived.FillGeometry != nil,
			savedStroke:     priorPlacement.savedStroke || derived.StrokeGeometry != nil,
			sourceOverrides: sourceOverrides, textHyperlink: textPlacement.hyperlink, layoutClaims: layoutClaims,
			pluginClaims: pluginClaims.with(override), placedTextSize: textSize,
		}
		if e.stagesOccurrences() {
			var template occurrenceTemplate
			if b.reusable {
				placement := stagePlacement(placed)
				template = occurrenceTemplate{Layer: copy, Placement: &placement}
			}
			if err := p.stageProjectionLayer(synthetic, node.ID, template); err != nil {
				return nil, fmt.Errorf("暂存派生图层 %s: %w", synthetic, err)
			}
			if !b.reusable {
				delete(p.sourceCornerRadii, synthetic)
			}
		} else {
			e.materialized[synthetic] = placed
		}
		ids = append(ids, synthetic.String())
	}
	return ids, nil
}

func (b *projectedOccurrence) discardSlotDefaultEdits(prefix string, children []figcodec.ID) {
	for _, id := range children {
		key := prefix + id.String()
		if _, found := b.geometry.Overrides[key]; found {
			b.expansion.scene.diagnostics++
		}
		if _, found := b.geometry.Derived[key]; found {
			b.expansion.scene.diagnostics++
		}
		delete(b.geometry.Overrides, key)
		delete(b.geometry.Derived, key)
		delete(b.geometry.PropertyReplacements, key)
		node, found := b.expansion.scene.document.Node(id)
		if !found {
			continue
		}
		childPrefix := prefix
		if node.Kind == "INSTANCE" {
			childPrefix = key + "/"
		}
		b.discardSlotDefaultEdits(childPrefix, node.Children)
	}
}

// slotChildren 将内部内容框的本地图层直接投影为实例拥有的子树。
// 这些图层不继承插槽所属组件的属性作用域，也不链接到同名组件图层。
func (b *projectedOccurrence) slotChildren(
	ctx context.Context,
	content, parent figcodec.ID,
	depth int,
) ([]string, error) {
	if depth >= 256 {
		return nil, kiwi.ErrLimit
	}
	p := b.expansion.scene
	root, found := p.document.Node(content)
	if !found {
		return nil, fmt.Errorf("%w: 插槽内容框 %s 不存在", ErrUnsupported, content)
	}
	return b.slotContentNodes(ctx, root.Children, parent, depth)
}

func (b *projectedOccurrence) slotContentNodes(
	ctx context.Context,
	sources []figcodec.ID,
	parent figcodec.ID,
	depth int,
) ([]string, error) {
	if depth >= 256 {
		return nil, kiwi.ErrLimit
	}
	e, p := b.expansion, b.expansion.scene
	ids := make([]string, 0, len(sources))
	for _, id := range sources {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if len(p.nodes)+len(p.staged) >= int(p.nodeBudget()) {
			return nil, p.nodeLimitError()
		}
		node, found := p.document.Node(id)
		if !found {
			return nil, fmt.Errorf("%w: 插槽内容图层 %s 不存在", ErrUnsupported, id)
		}
		synthetic := e.imported.mint()
		if node.Kind == "INSTANCE" {
			if err := e.expandSlotInstance(ctx, node, synthetic, parent, depth+1); err != nil {
				return nil, fmt.Errorf("插槽内实例 %s: %w", id, err)
			}
			ids = append(ids, synthetic.String())
			continue
		}
		original, err := p.componentLayer(ctx, id)
		if err != nil {
			return nil, err
		}
		if original == nil {
			return nil, fmt.Errorf("%w: 缺少插槽内容图层 %s", ErrUnsupported, id)
		}
		copy := maps.Clone(original)
		copy["id"], copy["parentId"], copy["componentId"] = synthetic.String(), parent.String(), nil
		copy["source"] = occurrenceSource(node, copy, p.occurrenceMetadataKeys()...)
		p.inheritEffectBindings(copy, original)
		p.recordCornerRadii(synthetic, p.sourceCornerRadii[id])
		p.nodes[synthetic] = copy
		children, err := b.slotContentNodes(ctx, node.Children, synthetic, depth+1)
		if err != nil {
			return nil, err
		}
		copy["childIds"] = children
		syncOccurrenceLayoutBounds(copy)
		if e.stagesOccurrences() {
			if err := p.stageProjectionLayer(synthetic, id, occurrenceTemplate{}); err != nil {
				return nil, fmt.Errorf("暂存插槽内容图层 %s: %w", id, err)
			}
		}
		ids = append(ids, synthetic.String())
	}
	return ids, nil
}

// 已展开的子层可来自替换后的定义。布局覆盖路径使用各子层的源 ID。
func (e *componentExpansion) occurrenceChildSources(children []figcodec.ID) ([]figcodec.ID, error) {
	sources := make([]figcodec.ID, 0, len(children))
	for _, id := range children {
		if placement, found := e.materialized[id]; found {
			sources = append(sources, placement.node.ID)
		} else if stored := e.scene.staged[id]; stored.template {
			sources = append(sources, stored.source)
		} else {
			return nil, fmt.Errorf("缺少实例子层 %s 的源记录", id)
		}
	}
	return sources, nil
}

func placedTextBox(size [2]float32, scale float64) *[2]float64 {
	return &[2]float64{float64(size[0]) * scale, float64(size[1]) * scale}
}

func refreshInstanceLayoutHint(layer map[string]any, derivedSize *[2]float64) {
	if layer["type"] == "TEXT" && derivedSize != nil {
		layer["derivedLayout"] = map[string]any{"width": derivedSize[0], "height": derivedSize[1]}
		return
	}
	if hint, ok := layer["derivedLayout"].(map[string]any); ok && hint["x"] != nil {
		delete(layer, "derivedLayout")
	}
	if !isAutomaticLayout(layer) || (layer["primaryAxisSizing"] != "HUG" && layer["counterAxisSizing"] != "HUG") {
		return
	}
	for _, field := range []string{"fills", "strokes"} {
		paints, _ := layer[field].([]map[string]any)
		if slices.ContainsFunc(paints, func(paint map[string]any) bool { return paint["visible"] == true }) {
			layer["derivedLayout"] = map[string]any{"x": layer["x"], "y": layer["y"], "width": layer["width"], "height": layer["height"]}
			return
		}
	}
}

func preparedChildIDs(layer map[string]any) ([]figcodec.ID, error) {
	children, _ := layer["childIds"].([]string)
	ids := make([]figcodec.ID, len(children))
	for i, child := range children {
		id, err := figcodec.ParseID(child)
		if err != nil {
			return nil, err
		}
		ids[i] = id
	}
	return ids, nil
}

// 给仍保留的外层声明标记已被替换的子树，避免其覆盖被套用到新组件的子层。
func (p *sceneProjection) markReplacedChildren(layer map[string]any, links []map[string]string) {
	if len(links) == 0 {
		return
	}
	pending := placementOf(layer).children
	for len(pending) != 0 {
		id := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		for _, scope := range links {
			scope[id.String()] = ""
		}
		_, placement := p.pageLayer(id)
		pending = append(pending, placement.children...)
	}
}

// copyNestedClaims 让嵌套实例自己的覆盖继续引用其新建的子层。
// 外层实例的覆盖单独存于外层实例，源图层的对应关系保持原值。
func (b *projectedOccurrence) copyNestedClaims(owner figcodec.ID, value any, links map[string]string, visible map[string]any, replacement []preparedEntry) (map[string]any, error) {
	p := b.expansion.scene
	claims, _ := value.(map[string]any)
	descendants, _ := claims["descendants"].(map[string]any)
	entries, _ := descendants["entries"].([]preparedEntry)
	rebased := make([]preparedEntry, 0, len(entries)+len(replacement))
	var restored []preparedEntry
	for _, entry := range entries {
		original, _ := entry[0].(string)
		id, found := links[original]
		if !found {
			return nil, fmt.Errorf("%w: 嵌套实例丢失覆盖目标 %s", ErrUnsupported, original)
		}
		if id == "" {
			continue
		}
		rebased = append(rebased, preparedEntry{id, p.rebaseClaimFields(id, entry[1], visible)})
		if component, changed := b.swappedTargets[id]; changed {
			fields, _ := entry[1].(map[string]any)["entries"].([]preparedEntry)
			for _, field := range fields {
				if field[0] != "sourceComponentId" {
					continue
				}
				source, err := figcodec.ParseID(field[1].(string))
				if err != nil {
					return nil, err
				}
				_, counterpart := p.pageLayer(source)
				if counterpart.instance && counterpart.hasComponent && counterpart.component == component {
					target, _ := figcodec.ParseID(id)
					if err := b.expansion.restoredChildClaims(target, source, &restored); err != nil {
						return nil, err
					}
				}
			}
		}
	}
	for _, entry := range replacement {
		id := entry[0].(string)
		rebased = append(rebased, preparedEntry{id, p.rebaseClaimFields(id, entry[1], visible)})
	}
	if len(restored) != 0 {
		var err error
		rebased, err = p.mergeRestoredClaims(owner, rebased, restored)
		if err != nil {
			return nil, err
		}
	}
	return map[string]any{"self": claims["self"], "descendants": preparedMap(rebased)}, nil
}

func (p *sceneProjection) rebaseClaimFields(target string, value any, visible map[string]any) map[string]any {
	prior, _ := value.(map[string]any)
	fields, _ := prior["entries"].([]preparedEntry)
	var componentSource string
	var declaredVisible bool
	for _, field := range fields {
		switch field[0] {
		case "sourceComponentId":
			componentSource, _ = field[1].(string)
		case "visible":
			_, assigned := field[1].(assignedVisibility)
			declaredVisible = !assigned
		}
	}
	if sourceID, err := figcodec.ParseID(componentSource); err == nil {
		newID, _ := figcodec.ParseID(target)
		_, source := p.pageLayer(sourceID)
		_, layer := p.pageLayer(newID)
		if layer.instance && (layer.hasComponent != source.hasComponent || layer.component != source.component) {
			target := ""
			if layer.hasComponent {
				target = layer.component.String()
			}
			fields = append(slices.Clone(fields), preparedEntry{"componentId", target})
		}
	}
	if value, found := visible[target]; found && !declaredVisible {
		// 外层放置可以改动有效可见性，原所有者已经声明的值仍供编辑重放。
		fields = append(slices.Clone(fields), preparedEntry{"visible", value})
	}
	return preparedOverrideFields(fields)
}

func instancePlacement(node figcodec.Node, layer map[string]any, override, derived figcodec.InstanceEdit) figcodec.Node {
	node = override.ApplyAppearance(node, 1)
	if width, ok := layer["width"].(float64); ok {
		node.Width = float32(width)
	}
	if height, ok := layer["height"].(float64); ok {
		node.Height = float32(height)
	}
	if derived.Transform != nil {
		node.Transform = *derived.Transform
	}
	if text, ok := layer["text"].(string); ok {
		node.Text = text
	}
	node.HasSize = node.HasSize || override.Size != nil || derived.Size != nil
	return node
}

func (p *sceneProjection) projectInstanceRootEdit(ctx context.Context, layer map[string]any, node figcodec.Node, edit, derived figcodec.InstanceEdit) ([]preparedEntry, error) {
	edit.Transform = nil
	return p.projectRootEdit(ctx, layer, node, edit, derived)
}

func (p *sceneProjection) projectDanglingRootEdit(ctx context.Context, layer map[string]any, node figcodec.Node, edit figcodec.InstanceEdit, scale float32) ([]preparedEntry, error) {
	edit.Replacement = nil
	if node.HasSize {
		edit.Size = nil
	}
	if scale != 1 {
		edit.Transform = nil
	}
	return p.projectRootEdit(ctx, layer, node, edit, figcodec.InstanceEdit{})
}

func (p *sceneProjection) projectRootEdit(ctx context.Context, layer map[string]any, node figcodec.Node, edit, derived figcodec.InstanceEdit) ([]preparedEntry, error) {
	edit = figcodec.PlacedRootEdit(node, edit)
	scale, ok := layer["componentScale"].(float32)
	if !ok {
		scale = 1
	}
	if scale != 1 && len(edit.StackDistances) != 0 {
		record, _ := layer["source"].(sourceRecord)
		layout, _ := record.FIG.Layout.(map[string]any)
		edit.StackDistances = maps.Clone(edit.StackDistances)
		for field, value := range edit.StackDistances {
			if field == "stackChildPrimaryGrow" {
				continue
			}
			placed := value * scale
			if saved, ok := layout[field].(float64); ok {
				placed = float32(saved)
			}
			edit.StackDistances[field] = placed
		}
	}
	scaleLayoutBindingUnits(layer, scale, true)
	projectAssignmentScales(layer, float64(scale))
	rootCache := figcodec.InstanceEdit{CachedPresentation: derived.CachedPresentation, Presentation: derived.Presentation}
	var declared []preparedEntry
	if record, ok := layer["source"].(sourceRecord); ok {
		if _, present := record.FIG.RawNodeFields["variableModeBySetMap"]; present {
			declared = append(declared, preparedEntry{"variableModes", layer["variableModes"]})
		}
	}
	// The scaling pass restores an instance's physical effects after applying
	// its component-space style claims. Keep the exact placed values and
	// attribute the effective effects to the same original claim.
	var restoreEffects bool
	var placedEffects any
	var placedBindings []any
	if !p.nativeOnly && scale != 1 && (edit.EffectStyle != nil || edit.Effects != nil) {
		record, _ := layer["source"].(sourceRecord)
		_, restoreEffects = record.FIG.RawNodeFields["effects"]
		if restoreEffects {
			placedEffects = layer["effects"]
			placedBindings = p.effectBindings[node.ID.String()]
		}
	}
	edits, err := p.projectInstanceEdit(ctx, layer, node, node.ID, edit, rootCache, false, scale)
	if err == nil && restoreEffects {
		layer["effects"] = placedEffects
		p.rememberEffectBindings(layer, placedBindings)
		p.refreshOccurrenceEffects(ctx, node, layer)
		for i, entry := range edits {
			if entry[0] == "effects" {
				edits[i][1] = layer["effects"]
			}
		}
	}
	// 根缓存的效果供原生绘制使用，审阅属性保留放置记录及显式覆盖的效果。
	if err == nil && p.nativeBlock == "" && derived.Effects != nil {
		if _, drawErr := p.resolveEffectRows(ctx, node.ID, layer, derived.Effects, true); drawErr != nil {
			p.nativeBlock = drawErr.Error()
		}
	}
	return append(declared, edits...), err
}

func (p *sceneProjection) projectInstanceEdit(ctx context.Context, layer map[string]any, node figcodec.Node, root figcodec.ID, override, derived figcodec.InstanceEdit, propertyText bool, scale float32) ([]preparedEntry, error) {
	edits, err := p.projectPlacedInstanceEdit(ctx, layer, node, root, override, derived, propertyText, scale, placedInstanceLengths{})
	if err != nil || node.Kind != "TEXT" {
		return edits, err
	}
	_, err = p.resolveTextBinding(ctx, root, layer, false, false)
	return edits, err
}

func (p *sceneProjection) projectPlacedInstanceEdit(ctx context.Context, layer map[string]any, node figcodec.Node, root figcodec.ID,
	override, derived figcodec.InstanceEdit, propertyText bool, scale float32, lengths placedInstanceLengths) ([]preparedEntry, error) {
	if lines, declared, err := override.OccurrenceMaxLines(node.Kind); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnsupported, err)
	} else if declared && node.Kind == "TEXT" && p.nativeBlock == "" {
		before := node.TextFormat
		if value, ok := layer["maxLines"].(int32); ok {
			before.MaxLines = value
		}
		if mode, ok := layer["textTruncation"].(string); ok {
			before.Truncate = mode == "ENDING"
		}
		after := before
		after.MaxLines = lines
		if mode, ok := override.Typography["textTruncation"].(string); ok {
			after.Truncate = mode == "ENDING"
		}
		if before.EffectiveLineLimit() != after.EffectiveLineLimit() {
			if err := p.checkPlacedDrawing(ctx, root, "实例的 maxLines 覆盖"); err != nil {
				return nil, err
			}
		}
	}
	if node.Kind == "VECTOR" && node.HasCustomCorners() && p.nativeBlock == "" {
		if err := p.checkPlacedDrawing(ctx, root, "实例中的平滑矢量轮廓"); err != nil {
			return nil, err
		}
	}
	edits := make([]preparedEntry, 0, 3)
	edits = append(edits, p.projectInstancePresentation(layer, node, override.Presentation, scale)...)
	if p.nativeOnly {
		node.SizeLimits = projectedSizeLimits(layer)
	}
	if override.ExportSettings != nil {
		projectDocumentMetadata(layer, map[string]any{"exportSettings": override.ExportSettings})
		edits = append(edits, preparedEntry{"exportSettings", layer["exportSettings"]})
	}
	if override.VariableModes != nil {
		modes := formatVariableModes(p.values.index.ModeIDs(override.VariableModes))
		inherited, _ := layer["variableModes"].(map[string]string)
		if len(inherited) != 0 {
			merged := maps.Clone(inherited)
			maps.Copy(merged, modes)
			layer["variableModes"] = merged
		} else {
			layer["variableModes"] = modes
		}
		edits = append(edits, preparedEntry{"variableModes", modes})
		if p.nativeBlock == "" {
			for _, mode := range override.VariableModes {
				collection, ok := p.values.index.Resolve(mode.Set)
				if !ok || collection.Kind != "VARIABLE_SET" || !slices.ContainsFunc(collection.Modes, func(saved figcodec.VariableMode) bool { return saved.ID == mode.Mode }) {
					p.nativeBlock = fmt.Sprintf("实例选择的变量集合或模式 %s 未随稿保存", mode.Mode)
					break
				}
			}
		}
	}
	applyOccurrenceSourceOverrides(node, layer, p.instanceSourceOverrides(override))
	if err := override.CheckOccurrenceLayout(override.ApplyLayout(node, 1)); err != nil && p.nativeBlock == "" {
		p.nativeBlock = err.Error()
	}
	if override.Replacement != nil {
		layer["componentId"] = override.Replacement.String()
		edits = append(edits, preparedEntry{"componentId", override.Replacement.String()})
		if node.ID == root && p.nativeBlock == "" {
			p.nativeBlock = "实例的主组件替换"
		}
	}
	if override.ComponentAssignments != nil {
		if node.Kind != "INSTANCE" {
			return nil, fmt.Errorf("%w: 组件属性赋值的目标不是实例", ErrUnsupported)
		}
		prior, _ := layer["componentPropertyAssignments"].(map[string]string)
		assignments := make(map[string]string, len(prior)+len(override.ComponentAssignments))
		maps.Copy(assignments, prior)
		maps.Copy(assignments, componentAssignments(override.ComponentAssignments))
		layer["componentPropertyAssignments"] = assignments
		if err := figcodec.CheckComponentPropertyAssignments(override.ComponentAssignments); p.nativeBlock == "" && err != nil {
			p.nativeBlock = fmt.Sprintf("图层 %s 的%s", node.ID, err)
		}
	}
	for _, field := range []struct{ key, value string }{
		{"layoutMode", override.StackMode},
		{"primaryAxisSizing", instanceSizing(override.StackPrimarySizing)},
		{"counterAxisSizing", instanceSizing(override.StackCounterSizing)},
		{"primaryAxisAlign", primaryLayoutAlignment(override.StackPrimaryAlign)},
		{"counterAxisAlign", counterLayoutAlignment(override.StackCounterAlign)},
		{"counterAxisAlignContent", override.StackAlignContent},
		{"layoutAlignSelf", override.StackChildAlign},
		{"layoutPositioning", override.StackPositioning},
	} {
		if field.value != "" {
			layer[field.key] = field.value
			edits = append(edits, preparedEntry{field.key, field.value})
		}
	}
	for _, field := range []struct{ source, key string }{
		{"stackSpacing", "itemSpacing"}, {"stackCounterSpacing", "counterAxisSpacing"},
		{"stackHorizontalPadding", "paddingLeft"}, {"stackVerticalPadding", "paddingTop"},
		{"stackPaddingRight", "paddingRight"}, {"stackPaddingBottom", "paddingBottom"},
		{"stackChildPrimaryGrow", "layoutGrow"},
	} {
		if value, declared := override.StackDistances[field.source]; declared {
			layer[field.key] = float64(value)
			edits = append(edits, preparedEntry{field.key, float64(value)})
		}
	}
	node = derived.Place(override.Place(node, 1), 1)
	if override.Size != nil || derived.Size != nil {
		if node.Width < 0 || node.Height < 0 {
			return nil, fmt.Errorf("%w: 实例图层 %s 尺寸无效", ErrUnsupported, node.ID)
		}
		layer["width"], layer["height"] = float64(node.Width), float64(node.Height)
	}
	// A size-only cache can move the pivot of a rotated layer. A pure
	// translation keeps the already scaled scene coordinates, including their precision.
	hasSize := override.Size != nil || derived.Size != nil
	if override.Transform != nil || derived.Transform != nil ||
		hasSize && (!translation(node.Transform) || layer["x"] == nil || layer["y"] == nil) {
		if err := projectPlacement(layer, node); err != nil {
			return nil, err
		}
		if p.nativeBlock == "" && !rigidTransform(node.Transform) {
			p.nativeBlock = "实例的派生缩放或斜切变换"
		}
	}
	if override.Name != nil {
		layer["name"] = *override.Name
	}
	if override.Visible != nil {
		layer["visible"] = *override.Visible
	}
	if override.Locked != nil {
		layer["locked"] = *override.Locked
	}
	if override.BlendMode != nil {
		layer["blendMode"] = *override.BlendMode
	}
	if override.Opacity != nil {
		layer["opacity"] = float64(*override.Opacity)
	}
	if override.ClipsContent != nil {
		layer["clipsContent"] = *override.ClipsContent && !node.ResizeToFit
	}
	if override.Mask != nil {
		node.IsMask = *override.Mask
		layer["isMask"] = node.IsMask
		edits = append(edits, preparedEntry{"isMask", node.IsMask})
	}
	if override.MaskType != nil {
		node.MaskType = *override.MaskType
		maskType := node.MaskType
		if maskType == "OUTLINE" {
			maskType = "VECTOR"
		}
		layer["maskType"] = maskType
		edits = append(edits, preparedEntry{"maskType", maskType})
	}
	if node.IsMask && node.Visible && !node.NativeMaskSupported() && p.nativeBlock == "" {
		p.nativeBlock = "图层的蒙版类型"
	}
	for _, item := range []struct {
		key string
		set bool
	}{{"name", override.Name != nil}, {"opacity", override.Opacity != nil}, {"visible", override.Visible != nil}, {"locked", override.Locked != nil}, {"blendMode", override.BlendMode != nil}} {
		if item.set {
			edits = append(edits, preparedEntry{item.key, layer[item.key]})
		}
	}
	if override.HasCornerOverride() {
		key, _ := layer["id"].(string)
		id, err := figcodec.ParseID(key)
		if err != nil {
			return nil, err
		}
		var placed *figcodec.Node
		factor := float64(1)
		if id == root && scale != 1 {
			placed, factor = &node, float64(scale)
		}
		cornerEdit := override
		if lengths.factor != 0 && !p.nativeOnly {
			cornerEdit.CornerRadius, cornerEdit.CornerRadii = lengths.radius, lengths.radii
			factor = lengths.factor
		}
		edits = append(edits, p.projectInstanceCorners(id, layer, cornerEdit, placed, factor)...)
	}
	if override.PluginData != nil {
		for _, entry := range override.PluginData {
			if p.nativeOnly && node.Kind == "TEXT" && entry.PluginID == "open-pencil" && entry.Key == "textDirection" {
				if entry.Value != "AUTO" && entry.Value != "LTR" && entry.Value != "RTL" {
					return nil, fmt.Errorf("%w: 实例文字方向无效", ErrUnsupported)
				}
				layer["textDirection"] = entry.Value
				continue
			}
			if entry.PluginID == "open-pencil" {
				return nil, fmt.Errorf("%w: 实例插件字段 %q", ErrUnsupported, entry.Key)
			}
		}
		layer["pluginData"] = override.PluginData
	}
	if override.PluginRelaunch != nil {
		layer["pluginRelaunchData"] = projectedRelaunchData(override.PluginRelaunch)
	}
	// 审阅包保留已存轮廓。原生实例在绘制时按有效的圆角及描边决定是否重建。
	if derived.FillGeometry != nil || derived.StrokeGeometry != nil {
		if paths := derived.FillGeometry; paths != nil {
			layer["fillGeometry"] = projectGeometry(paths)
		}
		if paths := derived.StrokeGeometry; paths != nil {
			layer["strokeGeometry"] = projectGeometry(paths)
		}
		if err := p.applyPlacedPathStyles(ctx, node, layer, derived); err != nil {
			return nil, err
		}
	}
	if network := derived.VectorNetwork; network != nil {
		if node.Kind != "VECTOR" {
			return nil, fmt.Errorf("%w: 派生矢量网络用于非矢量图层 %s", ErrUnsupported, node.ID)
		}
		if err := p.projectVectorNetwork(ctx, node.ID, layer, network); err != nil {
			return nil, err
		}
		source := [2]float64{network.SourceSize.X, network.SourceSize.Y}
		placed := [2]float64{float64(node.Width), float64(node.Height)}
		if err := resizePreparedNetwork(layer, source, placed, nil); err != nil {
			return nil, err
		}
		if p.nativeBlock == "" {
			if _, err := derived.SavedVectorRegions(); err != nil {
				p.nativeBlock = err.Error()
			} else if err := p.checkPlacedDrawing(ctx, root, "实例的派生可编辑矢量网络"); err != nil {
				return nil, err
			}
		}
	}
	if derived.Parameters != nil || derived.Consumption != nil {
		return nil, fmt.Errorf("%w: 实例的派生变量绑定", ErrUnsupported)
	}
	bindings, textBinding, err := p.projectInstanceBindings(ctx, layer, node, root, override, scale)
	if err != nil {
		return nil, err
	}
	if override.TextData != nil || override.TextMetrics != nil || override.Hyperlink != nil || derived.TextMetrics != nil || derived.TextData != nil || textBinding {
		literal, hasLiteral := override.TextData["characters"].(string)
		hasTextSemantics := override.Hyperlink != nil || derived.TextData != nil || textBinding
		if propertyText && hasLiteral && !hasTextSemantics && figcodec.CheckComponentTextData(override.TextData) == nil {
			if err := p.checkPropertyTextSource(ctx, root, layer, node, literal); err != nil {
				return nil, err
			}
			if node.Text == literal && p.nativeBlock == "" && (override.TextMetrics != nil || derived.TextMetrics != nil) {
				if err := p.checkPlacedDrawing(ctx, root, fmt.Sprintf("图层 %s 的实例派生文字排版", node.ID)); err != nil {
					return nil, err
				}
			}
		} else if p.nativeBlock == "" {
			if err := p.checkPlacedDrawing(ctx, root, fmt.Sprintf("图层 %s 的实例文字覆盖", node.ID)); err != nil {
				return nil, err
			}
		}
		// 属性求值只使继承的缓存失效。此处的缓存来自当前放置路径，
		// 原生绘制另行核对缓存与最终字符是否匹配。
		text, err := p.projectInstanceText(ctx, layer, node, root, override, derived)
		if err != nil {
			return nil, err
		}
		edits = append(edits, text...)
	}
	edits = append(edits, bindings...)
	if err := p.invalidateInstanceTextShape(ctx, layer, node, override, derived); err != nil {
		return nil, err
	}
	typography, err := p.projectInstanceTypography(ctx, layer, node, root, override, false)
	if err != nil {
		return nil, err
	}
	edits = append(edits, typography...)
	if _, err := p.projectInstanceTypography(ctx, layer, node, root, derived, true); err != nil {
		return nil, err
	}
	metrics := derived.TextMetrics
	if metrics == nil {
		metrics = override.TextMetrics
	}
	if metrics != nil && (node.Kind == "TEXT" || node.Kind == "TEXT_PATH") {
		applySavedFirstLineHeight(layer, metrics)
		for i, claim := range edits {
			if claim[0] == "lineHeight" {
				edits[i][1] = layer["lineHeight"]
			}
		}
	}
	appearance := override.ApplyAppearance(node, 1)
	if node.Kind == "INSTANCE" {
		appearance.Kind = "FRAME"
	}
	if p.nativeBlock == "" {
		if err := override.CheckOccurrenceAppearanceWithGeometry(node, appearance, derived); err != nil {
			p.nativeBlock = fmt.Sprintf("图层 %s 的覆盖: %s", node.ID, err)
		} else if node.Kind == "VECTOR" && override.CornerRadius != nil {
			if err := p.checkPlacedDrawing(ctx, root, fmt.Sprintf("图层 %s 的矢量圆角覆盖", node.ID)); err != nil {
				return nil, err
			}
		}
	}
	node.StrokeAlign, node.StrokeWeight, node.StrokeJoin = appearance.StrokeAlign, appearance.StrokeWeight, appearance.StrokeJoin
	if override.StrokeWeight != nil {
		// Native geometry uses float32. The review scene and its owned claims use
		// the source float multiplied in double precision, as the importer does.
		weight := float64(appearance.StrokeWeight)
		if lengths.stroke != nil && !p.nativeOnly {
			weight = float64(*lengths.stroke) * lengths.factor
		}
		layer["strokeWeight"] = weight
	}
	// A stroke paint claim records the geometry of this placement, including
	// a cleared dash pattern, as it will be replayed on component edits.
	if override.HasStrokeOverride() {
		rootScale := float32(1)
		if layer["id"] == root.String() {
			rootScale = scale
		}
		edits = append(edits, p.projectInstanceStroke(layer, node, override, rootScale)...)
	}
	paints, styles, err := p.projectInstancePaints(ctx, layer, node, root, override)
	if err != nil {
		return nil, err
	}
	if slices.ContainsFunc(edits, isBindingClaim) {
		paints = slices.DeleteFunc(paints, isBindingClaim)
	}
	edits = append(edits, paints...)
	if override.Size != nil {
		edits = append(edits, preparedEntry{"width", layer["width"]}, preparedEntry{"height", layer["height"]})
	}
	edits = append(edits, styles...)
	if override.EffectStyle != nil || override.Effects != nil {
		effects, err := p.projectInstanceEffects(ctx, layer, node, override, scale, true)
		if err != nil {
			return nil, err
		}
		edits = append(edits, effects...)
	}
	nativeCache := p.nativeOnly && (derived.Effects != nil || derived.EffectStyle != nil)
	if nativeCache {
		if _, err := p.projectInstanceEffects(ctx, layer, node, derived, 1, false); err != nil {
			return nil, err
		}
	} else {
		// The editor imports derived bounds and paths, but an effect in that
		// cache is only the native renderer's snapshot, not a scene property.
		if derived.Effects != nil && p.nativeBlock == "" {
			if _, e := p.resolveEffectRows(ctx, node.ID, layer, derived.Effects, true); e != nil {
				p.nativeBlock = e.Error()
			}
		}
		if override.EffectStyle == nil && override.Effects == nil {
			p.refreshOccurrenceEffects(ctx, node, layer)
		}
	}
	if p.nativeBlock == "" {
		if err := checkDerivedPresentation(layer, appearance, override, derived); err != nil {
			p.nativeBlock = fmt.Sprintf("实例 %s 的图层 %s: %s", root, node.ID, err)
		}
	}
	for i, entry := range edits {
		if entry[0] == "styleRuns" {
			if runs, ok := entry[1].([]map[string]any); ok {
				edits[i][1] = placedTextRuns(layer, runs)
			}
		}
	}
	return edits, nil
}

func instanceSizing(value string) string {
	switch value {
	case "RESIZE_TO_FIT", "RESIZE_TO_FIT_WITH_IMPLICIT_SIZE":
		return "HUG"
	case "FIXED":
		return "FIXED"
	default:
		return ""
	}
}

func isBindingClaim(entry preparedEntry) bool {
	return entry[0] == "boundVariables"
}

func preparedMap(entries []preparedEntry) map[string]any {
	return map[string]any{"$openPencilType": "openpencil/map", "entries": entries}
}

// 换件的目标值属于声明它的实例。即使祖先为同一放置选择了其他主组件，仍保留此值供编辑回放。
func preparedInstanceRootClaims(entries []preparedEntry, edit figcodec.InstanceEdit) map[string]any {
	if edit.Replacement != nil {
		entries = append(entries, preparedEntry{"componentId", edit.Replacement.String()})
	}
	return preparedOverrideFields(entries)
}

func preparedOverrideFields(entries []preparedEntry) map[string]any {
	// 同一字段的后写值生效。投影完成后按字段名编码，免受字段识别阶段的执行次序影响。
	fields := make(map[string]any, len(entries))
	for _, entry := range entries {
		fields[entry[0].(string)] = entry[1]
	}
	ordered := make([]preparedEntry, 0, len(fields))
	for _, field := range slices.Sorted(maps.Keys(fields)) {
		ordered = append(ordered, preparedEntry{field, fields[field]})
	}
	return preparedMap(ordered)
}
