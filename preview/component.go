package preview

import (
	"context"
	"fmt"
	"maps"
	"slices"

	figcodec "github.com/godeps/gofig/codec"
)

func (b *frameBuilder) visitInstance(ctx context.Context, root figcodec.Node, parent [6]float32, siblings *paintMasks) error {
	return b.visitInstancePaths(ctx, root, parent, siblings, nil)
}

func (b *frameBuilder) visitInstancePaths(ctx context.Context, root figcodec.Node, parent [6]float32, siblings *paintMasks, paths map[string]bool) error {
	variables, err := b.styles.Variables(ctx, nil)
	if err != nil {
		return err
	}
	scope, err := variables.Scope(ctx, root.Parent)
	if err != nil {
		return err
	}
	transform := parent
	var parentStack stackAllocation
	var booleanResult *figcodec.OccurrenceOutline
	var paddedParent *checkedStackPadding
	return b.doc.WalkInstanceDrawing(ctx, root, func() bool { return siblings != nil }, func(layer figcodec.InstanceOccurrence, children func() error) error {
		whole, relevant := paths[layer.Path]
		if paths != nil && !relevant && paddedParent == nil {
			// 仍遍历以消费实例覆盖，但不为选区外的子树生成几何或指令。
			prior := siblings
			siblings = nil
			defer func() { siblings = prior }()
			return children()
		}
		if b.doc.IsBooleanOperand(layer.Layer.ID) {
			if !coveredBooleanOperand(layer.Edits, booleanResult) {
				return fmt.Errorf("实例操作数覆盖需要重新计算布尔轮廓: %s", layer.Path)
			}
			return children()
		}
		for _, edit := range layer.Edits {
			if _, err := edit.PropertyVariableEntries(); err != nil {
				return fmt.Errorf("实例图层 %s: %w", layer.Path, err)
			}
			if err := b.checkInstanceSourceEdit(ctx, layer.Layer, edit); err != nil {
				return fmt.Errorf("实例图层 %s: %w", layer.Path, err)
			}
		}
		if siblings == nil {
			return children()
		}
		priorTransform, priorSiblings, priorScope, priorStack := transform, siblings, scope, parentStack
		defer func() {
			transform, siblings, scope, parentStack = priorTransform, priorSiblings, priorScope, priorStack
		}()
		before := layer.Layer
		padding := checkedStackPadding{doc: b.doc, ctx: ctx, enclosingStack: priorStack}
		nextScope, textChanged, err := b.layout.resolveOccurrenceVariables(ctx, variables, &layer, scope, &padding)
		if err != nil {
			return fmt.Errorf("实例图层 %s: %w", layer.Path, err)
		}
		scope = nextScope
		node := layer.Layer
		if node.Kind == "INSTANCE" && layer.Definition == (figcodec.ID{}) {
			node.Kind = "FRAME"
		}
		if parentCheck := paddedParent; parentCheck != nil {
			paddedParent = nil
			defer func() { paddedParent = parentCheck }()
			if !parentCheck.checkChild(node) {
				return fmt.Errorf("实例图层 %s 的缓存子项与当前内边距不匹配", layer.Path)
			}
		}
		if layer.HasDerivedPresentation() && node.Visible && !node.Internal && node.Opacity > 0 {
			strokes, err := b.layerPaints(ctx, node.ID, &layer, true)
			if err != nil {
				return fmt.Errorf("实例图层 %s: %w", layer.Path, err)
			}
			if err := b.resolvePaintVariables(ctx, node.ID, strokes, scope); err != nil {
				return fmt.Errorf("实例图层 %s: %w", layer.Path, err)
			}
			if err := layer.CheckDerivedPresentation(ctx, b.doc, slices.ContainsFunc(strokes, visiblePaint)); err != nil {
				return fmt.Errorf("实例图层 %s: %w", layer.Path, err)
			}
		}
		if isStack(priorStack.layout) && !node.LayoutAbsolute &&
			(node.Visible != before.Visible || node.Width != before.Width || node.Height != before.Height ||
				node.Transform[2] != before.Transform[2] || node.Transform[5] != before.Transform[5] ||
				!before.SizeLimits.Equal(node.SizeLimits)) {
			return fmt.Errorf("实例图层 %s 的变量需要重算父容器自动布局", layer.Path)
		}
		if paths != nil && !relevant {
			siblings = nil
			return children()
		}
		ancestorOnly := paths != nil && !whole
		if whole {
			prior := paths
			paths = nil
			defer func() { paths = prior }()
		}
		draw := func() error {
			if !node.Visible || node.Internal || node.Opacity <= 0 {
				// 隐藏的子树仍需验证组件路径和未应用的覆盖。
				siblings = nil
				return children()
			}
			layerParent := transform
			if whole && b.isolateOccurrence {
				// 从选中图层的已有局部变换开始绘制，保留它自身及后代的几何。
				if b.geometry != nil {
					b.geometryPageParent = &priorTransform
					defer func() { b.geometryPageParent = nil }()
				}
				layerParent = b.selectionViewport
			}
			node.Transform, _ = node.SceneAffineTransform()
			transform = multiply(layerParent, node.Transform)
			parentStack = stackAllocation{layout: node.Stack, width: node.Width, height: node.Height, hasSize: node.HasSize}
			visitChildren := func(masks *paintMasks) error {
				siblings = masks
				if node.Kind == "BOOLEAN_OPERATION" && layer.FillOutline.Paths != nil {
					prior := booleanResult
					defer func() { booleanResult = prior }()
					booleanResult = &layer.FillOutline
				}
				if padding.parent != nil {
					prior := paddedParent
					paddedParent = &padding
					defer func() { paddedParent = prior }()
					if err := children(); err != nil {
						return err
					}
					if !padding.checked {
						return fmt.Errorf("实例图层 %s 缺少可验证内边距的流内子项", layer.Path)
					}
					return nil
				}
				return children()
			}
			if ancestorOnly {
				// 未选中的祖先参与放置、变量和可见性解析。导出只应用选中子树的绘制状态。
				var masks paintMasks
				if err := visitChildren(&masks); err != nil {
					return err
				}
				masks.finish(b)
				return nil
			}
			return b.visitLayer(ctx, node, transform, layerParent, &layer, scope, textChanged, visitChildren)
		}
		if ancestorOnly {
			return draw()
		}
		return siblings.paint(b, node, draw)
	})
}

// InstanceRoot 返回实例预览及导出共同使用的有效根。
func (v *LayoutView) InstanceRoot(ctx context.Context, node figcodec.Node) (figcodec.InstanceOccurrence, error) {
	layer, err := v.document.InstancePlacementRoot(ctx, node)
	if err != nil {
		return layer, err
	}
	variables, err := v.styles.Variables(ctx, nil)
	if err != nil {
		return layer, err
	}
	scope, err := variables.Scope(ctx, node.Parent)
	if err != nil {
		return layer, err
	}
	_, _, err = v.applyOccurrenceVariables(ctx, variables, &layer, scope)
	return layer, err
}

func (v *LayoutView) applyOccurrenceVariables(ctx context.Context, variables *figcodec.VariableResolver,
	layer *figcodec.InstanceOccurrence, scope *figcodec.VariableScope) (*figcodec.VariableScope, bool, error) {
	return v.resolveOccurrenceVariables(ctx, variables, layer, scope, nil)
}

func (v *LayoutView) resolveOccurrenceVariables(ctx context.Context, variables *figcodec.VariableResolver,
	layer *figcodec.InstanceOccurrence, scope *figcodec.VariableScope, padding *checkedStackPadding) (*figcodec.VariableScope, bool, error) {
	node := layer.Layer
	if layer.Definition != (figcodec.ID{}) {
		var err error
		scope, err = variables.LocalScope(ctx, scope, layer.Definition)
		if err != nil {
			return nil, false, err
		}
	}
	scope, err := variables.LocalScope(ctx, scope, node.ID)
	if err != nil {
		return nil, false, err
	}
	for _, edit := range layer.Edits {
		scope = scope.WithModes(edit.VariableModes)
	}
	bindings, err := occurrenceBindings(layer.Edits)
	if err != nil {
		return nil, false, err
	}
	claimed := func(field string) bool {
		_, bound := bindings[field]
		return bound || layer.OverridesProperty(field)
	}
	source, _ := v.document.Node(node.ID)
	sourceBindings, err := variables.Entries(ctx, source)
	if err != nil {
		return nil, false, err
	}
	if layer.Definition != (figcodec.ID{}) {
		inherited, _ := v.document.Node(layer.Definition)
		definition := node
		definition.ID = inherited.ID
		result, err := v.resolve(ctx, definition, inherited, scope, func(field string) bool {
			if figcodec.SizeLimitSourceField(field) != "" {
				if _, declared := sourceBindings[field]; declared {
					return true
				}
			}
			return layer.UsesPlacementProperty(field) || claimed(field)
		}, layer.Scale)
		if err != nil {
			return nil, false, err
		}
		node = result.node
		node.ID = layer.Layer.ID
	}
	skip := func(field string) bool {
		if claimed(field) {
			return true
		}
		if layer.Path == node.ID.String() {
			switch field {
			case "WIDTH", "HEIGHT", "X_POSITION", "Y_POSITION":
				// 真实根的尺寸和位置已由源视图求得，并参与组件约束。
				return true
			}
		}
		return false
	}
	result, err := v.resolvePlacement(ctx, node, source, scope, skip, layer.PlacementScale, layer)
	if err != nil {
		return nil, false, err
	}
	before := layer.Layer
	node = result.node
	for _, field := range [...]string{"VISIBLE", "OPACITY"} {
		if binding, declared := bindings[field]; declared {
			if node, err = applyOccurrenceBinding(scope, node, field, binding); err != nil {
				return nil, false, err
			}
		}
	}
	if node.Visible && !node.Internal && node.Opacity > 0 {
		for _, field := range slices.Sorted(maps.Keys(bindings)) {
			if field == "VISIBLE" || field == "OPACITY" || figcodec.SizeLimitSourceField(field) == "" && layer.OverridesProperty(field) {
				continue
			}
			if occurrenceTextField(field) && node.Kind == "TEXT" {
				// 在放置排版和当前缓存确定后检查有效值。
				continue
			}
			if node, err = applyOccurrenceBinding(scope, node, field, bindings[field]); err != nil {
				return nil, false, err
			}
		}
		if layer.Definition != (figcodec.ID{}) {
			inherited, _ := v.document.Node(layer.Definition)
			if err := v.checkRenderBindings(ctx, inherited, scope); err != nil {
				return nil, false, err
			}
		}
		cornersChanged := !node.SameCornerShape(before)
		fillChanged := cornersChanged && layer.FillOutline.Paths != nil
		strokeChanged := node.Kind != "BOOLEAN_OPERATION" &&
			(cornersChanged || node.StrokeWeight != before.StrokeWeight) && layer.StrokeOutline.Paths != nil
		if fillChanged || strokeChanged {
			leafRect := (node.Kind == "RECTANGLE" || node.Kind == "ROUNDED_RECTANGLE") && len(node.Children) == 0
			// A frame's background follows its current rectangular outline. Its children
			// retain their own geometry when only the four corner bindings change.
			frameFill := node.Kind == "FRAME" && node.SupportsRectCorners() && !node.ComponentSet && !strokeChanged
			if (!leafRect && !frameFill) || node.IsMask || v.document.IsBooleanOperand(node.ID) {
				return nil, false, fmt.Errorf("圆角或描边变量需要重新生成保存的实例轮廓")
			}
			// CanvasKit 的矩形填充按有效圆角重建，当前画面不能沿用旧模式的轮廓。
			if fillChanged {
				layer.FillOutline.Paths = nil
			}
			if strokeChanged {
				layer.StrokeOutline.Paths = nil
			}
		}
		if !node.Stack.Equal(before.Stack) {
			matches, err := v.document.MatchesStoredInstanceStack(ctx, before, node.Stack)
			if err != nil {
				return nil, false, err
			}
			if !matches && (padding == nil || !padding.acceptParent(before, node)) {
				return nil, false, fmt.Errorf("变量需要重算实例自动布局")
			}
		}
		if isStack(node.Stack) {
			rootBinding := func(field string) bool {
				kind := sourceBindings[field]["dataType"]
				return (kind == "ALIAS" || kind == "EXPRESSION") && !claimed(field)
			}
			if sizeLimitNeedsReflow(before, node, nil) ||
				layer.Path == node.ID.String() && sizeLimitNeedsReflow(source, node, rootBinding) {
				return nil, false, fmt.Errorf("尺寸限制变量需要重算实例自动布局")
			}
		}
		if node.Width != before.Width || node.Height != before.Height {
			if len(node.Children) != 0 || layer.FillOutline.Paths != nil || layer.StrokeOutline.Paths != nil || node.Kind == "BOOLEAN_OPERATION" {
				return nil, false, fmt.Errorf("变量需要重算实例子层或已保存轮廓")
			}
			factors := figcodec.GeometryScale([2]float32{before.Width, before.Height}, [2]float32{node.Width, node.Height})
			for axis, factor := range factors {
				layer.FillOutline.Scale[axis] *= factor
				layer.StrokeOutline.Scale[axis] *= factor
			}
		}
	}
	layer.Layer = node
	return scope, result.textChanged, nil
}

type occurrenceBinding struct {
	editIndex int
	data      map[string]any
	scale     float32
}

func occurrenceBindings(edits []figcodec.InstanceEdit) (map[string]occurrenceBinding, error) {
	var bindings map[string]occurrenceBinding
	for index, edit := range edits {
		entries, err := edit.PropertyVariableEntries()
		if err != nil {
			return nil, err
		}
		if !edit.IsDerivedRecord() {
			for field := range bindings {
				source := figcodec.SizeLimitSourceField(field)
				if _, literal := edit.Presentation[source]; source != "" && literal {
					delete(bindings, field)
				}
			}
		}
		for field, data := range entries {
			if bindings == nil {
				bindings = make(map[string]occurrenceBinding)
			}
			bindings[field] = occurrenceBinding{data: data, scale: edit.PlacementUnits(), editIndex: index}
		}
	}
	return bindings, nil
}

func applyOccurrenceBinding(scope *figcodec.VariableScope, node figcodec.Node, field string, binding occurrenceBinding) (figcodec.Node, error) {
	return scope.ApplyScaledPropertyVariables(node, map[string]map[string]any{field: binding.data}, nil, binding.scale)
}

func checkInstanceEdit(node figcodec.Node, change figcodec.InstanceEdit) error {
	kind := node.Kind
	if change.VectorNetwork != nil {
		if kind != "VECTOR" {
			return fmt.Errorf("派生矢量网络用于非矢量图层")
		}
		if _, err := change.SavedVectorRegions(); err != nil {
			return err
		}
	}
	if kind != "TEXT" && (change.TextData != nil || change.TextMetrics != nil || change.Hyperlink != nil) {
		return fmt.Errorf("实例文字内容、排版缓存或超链接用于非文字图层")
	}
	if change.Hyperlink != nil {
		if err := figcodec.CheckOccurrenceHyperlink(change.Hyperlink); err != nil {
			return err
		}
	}
	if kind != "VECTOR" && kind != "TEXT" && (len(change.Typography) != 0 || len(change.FontFeatures) != 0 || len(change.FontFeatureTags) != 0) {
		return fmt.Errorf("该实例需要渲染文字样式覆盖")
	}
	for field := range change.Presentation {
		switch field {
		case "minSize", "maxSize", "targetAspectRatio":
			// 显式限制由放置层应用，派生限制和宽高比锁按有效放置值核对。
			continue
		case "gridRowGap", "gridColumnGap", "gridColumnsSizing", "gridRowsSizing":
			if figcodec.IsInactiveGridSetting(node.Stack.Direction, field, change.Presentation[field]) {
				continue
			}
		case "autoRename", "lockMode", "exportBackgroundDisabled", "layoutGrids", "stackReverseZIndex":
			if figcodec.SupportsOccurrenceSourceField(kind, field, change.Presentation[field]) {
				continue
			}
		case "maxLines":
			_, _, err := change.OccurrenceMaxLines(kind)
			if err != nil {
				return err
			}
			continue
		case "paragraphIndent", "paragraphSpacing", "listSpacing":
			// 原稿矢量图标会保留轮廓化之前的文字配置。
			if kind == "VECTOR" {
				continue
			}
		}
		return fmt.Errorf("该实例需要渲染布局和展示属性覆盖 %q", field)
	}
	for _, entry := range change.PluginData {
		if kind == "TEXT" && entry.PluginID == "open-pencil" && entry.Key == "textDirection" {
			continue
		}
		if entry.PluginID == "open-pencil" {
			return fmt.Errorf("该实例含尚未渲染的编辑器插件字段 %q", entry.Key)
		}
	}
	return nil
}

func (b *frameBuilder) layerPaints(ctx context.Context, id figcodec.ID, occurrence *figcodec.InstanceOccurrence, stroke bool) ([]figcodec.Paint, error) {
	if occurrence == nil {
		return b.styles.Paints(ctx, id, stroke)
	}
	return b.styles.OccurrencePaints(ctx, *occurrence, stroke)
}

func (b *frameBuilder) resolvedLayerPaints(ctx context.Context, node figcodec.Node, occurrence *figcodec.InstanceOccurrence,
	scope *figcodec.VariableScope, stroke bool) ([]figcodec.Paint, error) {
	paints, err := b.layerPaints(ctx, node.ID, occurrence, stroke)
	if err != nil {
		return nil, err
	}
	if err := b.resolvePaintVariables(ctx, node.ID, paints, scope); err != nil {
		return nil, err
	}
	if b.maskSource {
		for i := range paints {
			paints[i] = paints[i].MaskSourcePaint()
		}
	}
	if !stroke && node.IsMask && node.MaskType == "OUTLINE" {
		// VECTOR 提升蒙版自身的填充不透明度，保留渐变色标、图像和子图层的透明度。
		for i := range paints {
			paints[i].Opacity, paints[i].Color.A = 1, 1
		}
	}
	return paints, nil
}
