package codec

import (
	"context"
	"fmt"
	"maps"
	"math"
	"reflect"
	"slices"
	"strings"
)

// InstanceLayoutChanged 判断容器布局字段是否要求重新放置流内子图层。
func InstanceLayoutChanged(before, after StackLayout) bool {
	normalize := func(stack StackLayout) StackLayout {
		stack.ReverseZIndex, stack.paddingSet = false, [4]bool{}
		stack.Justify = stack.primaryAlignment()
		primary, counter := stack.HugAxes()
		stack.PrimarySize, stack.CounterSize = "FIXED", "FIXED"
		if primary {
			stack.PrimarySize = "RESIZE_TO_FIT"
		}
		if counter {
			stack.CounterSize = "RESIZE_TO_FIT"
		}
		if stack.Justify == "" {
			stack.Justify = "MIN"
		}
		if !stack.Wrap || stack.AlignContent == "AUTO" {
			stack.AlignContent = ""
		}
		if stack.Align == "" || stack.Align == "AUTO" {
			stack.Align = "MIN"
		}
		return stack
	}
	return !normalize(before).Equal(normalize(after))
}

// InstanceLayoutSnapshot 表示一个可按差量读取的 Figma 布局缓存。
// 版本 1 的缺省坐标和尺寸由源图层及显式覆盖提供。
type InstanceLayoutSnapshot struct {
	Version int32
	Bounds  bool
	swapped bool
}

// WithSwapBounds 要求重排中可见的换版子层存在同路径几何差量。
// 版本 1 的同路径差量仍可省略与新主组件相同的坐标或尺寸。
func (snapshot InstanceLayoutSnapshot) WithSwapBounds() InstanceLayoutSnapshot {
	snapshot.swapped = true
	return snapshot
}

// InstanceChildPlacement 应用父容器的自由约束。自动布局保留缓存未写出的源属性。
func InstanceChildPlacement(node Node, before, after [2]float32, automatic, layoutChanged bool, saved InstanceEdit, snapshot InstanceLayoutSnapshot) (Node, error) {
	if !node.HasSize || before == after && !layoutChanged {
		return node, nil
	}
	if automatic && !node.LayoutAbsolute {
		// 版本 1 只记录偏离源放置的字段，整个容器的子层都可没有派生几何。
		// 换件 v1 记录明确列出的目标在父尺寸未变时可只含展示差量。
		// 没有命中这条原路径，或实际改变父尺寸时，仍需有效几何。
		placed := saved.Size != nil || saved.Transform != nil || before == after && saved.IsDerivedRecord() && len(saved.Path) > 0
		sparse := snapshot.Version == 1 && (!snapshot.swapped || placed)
		if node.Visible && !sparse && (saved.Size == nil || saved.Transform == nil) {
			return node, fmt.Errorf("需要重新计算自动布局，缺少有效的派生尺寸和坐标")
		}
		return node, nil
	}
	if before == after {
		return node, nil
	}
	unknownX := before[0] != after[0] && !SupportsResizeConstraint(node.HorizontalConstraint)
	unknownY := before[1] != after[1] && !SupportsResizeConstraint(node.VerticalConstraint)
	if (unknownX || unknownY) && (saved.Size == nil || saved.Transform == nil) {
		return node, fmt.Errorf("缩放约束未支持，缺少完整的派生几何")
	}
	return ResizeInstanceChild(node, before, after), nil
}

// 换版后缺少同路径缓存时，只有布局求值能证明源放置仍成立才复用它。
// 同一个容器的子项共用一次核验。
type sparseSwapFlow struct {
	master, placed Node
	scopes         []occurrenceContext
	parentEdits    []InstanceEdit
	owner          int
	oldStack       StackLayout
	savedSize      bool
	checked        bool
	matches        map[ID]Node
}

func (flow *sparseSwapFlow) check(ctx context.Context, walk *occurrenceWalk, child Node) bool {
	if !flow.checked {
		flow.checked = true
		if expected := flow.verify(ctx, walk); expected != nil {
			flow.matches = make(map[ID]Node, len(expected))
			for _, node := range expected {
				flow.matches[node.ID] = node
			}
		}
	}
	expected, found := flow.matches[child.ID]
	return found && expected.Visible == child.Visible && expected.LayoutAbsolute == child.LayoutAbsolute &&
		expected.Width == child.Width && expected.Height == child.Height && expected.Transform == child.Transform
}

func (flow *sparseSwapFlow) verify(ctx context.Context, walk *occurrenceWalk) []Node {
	master, placed := flow.master, flow.placed
	if (master.Stack.Direction != "HORIZONTAL" && master.Stack.Direction != "VERTICAL") || !master.HasSize || !placed.HasSize {
		return nil
	}
	if master.Stack.Direction != placed.Stack.Direction {
		// 换件可保留旧放置的轴及尺寸模式。若同一份派生记录把容器恢复为
		// 新主组件的尺寸，只用新主组件的布局核验其保存的子项几何。
		old := flow.oldStack
		oldMain, oldCross := old.HugAxes()
		main, cross := placed.Stack.HugAxes()
		if !flow.savedSize || placed.Width != master.Width || placed.Height != master.Height ||
			placed.Stack.Direction != old.Direction || oldMain != main || oldCross != cross {
			return nil
		}
		placed.Stack.Direction = master.Stack.Direction
		placed.Stack.PrimarySize, placed.Stack.CounterSize = master.Stack.PrimarySize, master.Stack.CounterSize
		if InstanceLayoutChanged(master.Stack, placed.Stack) {
			return nil
		}
	}
	doc := walk.document
	scale := flow.scopes[0].scale
	for _, parent := range []Node{master, placed} {
		binds, err := doc.PropertyBindings(ctx, parent)
		if err != nil || !walk.sameStoredFlowInputs(ctx, parent, binds, scale) {
			return nil
		}
	}
	for _, edit := range flow.parentEdits {
		binds, err := edit.PropertyVariableEntries()
		if err != nil || !walk.sameStoredFlowInputs(ctx, placed, binds, edit.PlacementUnits()) {
			return nil
		}
	}
	base := make([]Node, 0, len(placed.Children))
	inputs := make([]Node, 0, len(placed.Children))
	expected := make([]Node, 0, len(placed.Children))
	unchanged := true
	for _, id := range placed.Children {
		raw, found := doc.Node(id)
		if !found {
			return nil
		}
		source := ScaleInstancePlacement(raw, scale)
		properties, err := walk.layerProperties(ctx, raw, flow.scopes)
		if err != nil || properties.visible.value.Visible != nil && *properties.visible.value.Visible != raw.Visible ||
			properties.text.value.Text != nil && *properties.text.value.Text != raw.Text {
			return nil
		}
		binds, err := doc.PropertyBindings(ctx, raw)
		if err != nil {
			return nil
		}
		if binds["VISIBLE"]["dataType"] == "PROP_REF" && properties.visible.value.Visible != nil &&
			*properties.visible.value.Visible == source.Visible {
			// The component-property resolver has already established this
			// visibility. It is not a variable collection lookup.
			binds = maps.Clone(binds)
			delete(binds, "VISIBLE")
		}
		if binds["TEXT_DATA"]["dataType"] == "PROP_REF" && properties.text.value.Text != nil &&
			*properties.text.value.Text == source.Text && !strings.ContainsAny(source.Text, "\n\r") &&
			CheckComponentTextData(properties.text.value.TextData) == nil {
			// The current property selected the same plain label. Its advance and
			// bounds still come from the physical text layer and its own layout.
			literal, _, err := doc.TextData(ctx, raw.ID)
			if err == nil && literal["characters"] == source.Text && CheckComponentTextData(literal) == nil {
				binds = maps.Clone(binds)
				delete(binds, "TEXT_DATA")
			}
		}
		if !walk.sameStoredFlowInputs(ctx, source, binds, scale) {
			return nil
		}
		current, cached := source, source
		for i, scope := range flow.scopes {
			if scope.scope == nil {
				continue
			}
			geometry := scope.scope.geometry
			key := scope.prefix + id.String()
			edit, saved := geometry.Overrides[key], geometry.Derived[key]
			entries, err := edit.PropertyVariableEntries()
			if err != nil || hasFlowBindings(entries) || geometry.ReplacementAt(key) != (ID{}) ||
				edit.TextData != nil || len(edit.Typography) != 0 || len(edit.Presentation) != 0 {
				return nil
			}
			if i != flow.owner && (edit.Size != nil || edit.Transform != nil || edit.Visible != nil ||
				edit.StackPositioning != "" || edit.StackChildAlign != "" || len(edit.StackDistances) != 0 ||
				saved.Size != nil || saved.Transform != nil) {
				return nil
			}
			if i == flow.owner {
				current = edit.ApplyLayout(edit.Place(current, scope.scale), scope.scale)
				if edit.Visible != nil {
					current.Visible = *edit.Visible
				}
				cached = saved.Place(current, scope.outerScale)
			}
		}
		if !source.LayoutAbsolute && source.Visible && !source.HasSize ||
			!cached.LayoutAbsolute && cached.Visible && !cached.HasSize {
			return nil
		}
		if current.Kind == "TEXT" && source.Width != cached.Width &&
			(current.TextFormat.AutoResize == "HEIGHT" || current.TextFormat.AutoResize == "WIDTH_AND_HEIGHT") {
			return nil
		}
		unchanged = unchanged && sameFlowChild(source, current) && sameFlowChild(source, cached)
		base, inputs, expected = append(base, source), append(inputs, current), append(expected, cached)
	}
	if !doc.matchesSparseFlow(ctx, master, base, base) {
		return nil
	}
	if doc.matchesSparseFlow(ctx, placed, inputs, expected) || unchanged && flow.retainsPreviousPadding() {
		return expected
	}
	return nil
}

func sameFlowChild(source, current Node) bool {
	return (!source.Visible || source.Internal || source.LayoutAbsolute || isTranslation(source.Transform)) &&
		source.Visible == current.Visible && source.LayoutAbsolute == current.LayoutAbsolute &&
		source.Transform == current.Transform && source.Width == current.Width && source.Height == current.Height &&
		source.LayoutGrow == current.LayoutGrow && source.LayoutAlign == current.LayoutAlign &&
		source.SizeLimits.Equal(current.SizeLimits)
}

// 换版快照可恢复新主组件的尺寸和未变的子项放置，同时在实例记录上保留旧内边距。
// 只有同一份快照覆盖根尺寸，且子项全部复现新主组件的几何，才可采用该来源。
func (flow *sparseSwapFlow) retainsPreviousPadding() bool {
	master, placed := flow.master, flow.placed
	if !flow.savedSize || !master.HasSize || !placed.HasSize || placed.Width != master.Width || placed.Height != master.Height ||
		master.Stack.Padding == placed.Stack.Padding || InstanceLayoutChanged(flow.oldStack, placed.Stack) {
		return false
	}
	layout := placed.Stack
	layout.Padding = master.Stack.Padding
	if InstanceLayoutChanged(master.Stack, layout) {
		return false
	}
	for _, edit := range flow.parentEdits {
		for _, field := range stackDistanceFields {
			if _, declared := edit.StackDistances[field]; declared {
				return false
			}
		}
		binds, err := edit.PropertyVariableEntries()
		if err != nil {
			return false
		}
		for _, field := range [...]string{"STACK_PADDING_TOP", "STACK_PADDING_RIGHT", "STACK_PADDING_BOTTOM", "STACK_PADDING_LEFT"} {
			if _, declared := binds[field]; declared {
				return false
			}
		}
	}
	return true
}

func isFlowBinding(key string) bool {
	switch key {
	case "WIDTH", "HEIGHT", "MIN_WIDTH", "MAX_WIDTH", "MIN_HEIGHT", "MAX_HEIGHT",
		"X_POSITION", "Y_POSITION", "VISIBLE", "STACK_SPACING", "STACK_COUNTER_SPACING",
		"STACK_PADDING_TOP", "STACK_PADDING_RIGHT", "STACK_PADDING_BOTTOM", "STACK_PADDING_LEFT",
		"TEXT_DATA", "FONT_FAMILY", "FONT_STYLE", "FONT_SIZE", "LINE_HEIGHT", "LETTER_SPACING":
		return true
	}
	return false
}

func hasFlowBindings(bindings map[string]map[string]any) bool {
	for key := range bindings {
		if isFlowBinding(key) {
			return true
		}
	}
	return false
}

func (walk *occurrenceWalk) sameStoredFlowInputs(ctx context.Context, node Node, entries map[string]map[string]any, scale float32) bool {
	if !hasFlowBindings(entries) {
		return true
	}
	resolver, err := walk.styles.Variables(ctx, nil)
	return err == nil && resolver.fixedFlowInputs(node, entries, scale)
}

// A pure alias with one literal in its collection cannot acquire a different
// value through an enclosing mode selection. Reapply it at the placement's
// scale. Matching the archived scalar alone is insufficient for a changed box.
func (r *VariableResolver) fixedFlowInputs(node Node, entries map[string]map[string]any, scale float32) bool {
	for field, data := range entries {
		if !isFlowBinding(field) {
			continue
		}
		if data["dataType"] != "ALIAS" {
			return false
		}
		binding, err := ParsePropertyBinding(field, data)
		if err != nil || binding.operation != "" || binding.Scale != 1 {
			return false
		}
		variable, ok := r.index.Resolve(binding.Reference)
		if !ok {
			return false
		}
		set, ok := r.index.Collection(variable)
		if !ok || set.ExtendedModes || len(set.Modes) != 1 || len(variable.Values) != 1 {
			return false
		}
		v := variable.Values[set.Modes[0].ID]
		if v.Alias != nil || v.Type != variable.ValueType || v.Value == nil {
			return false
		}
	}
	applied, err := r.defaults.ApplyScaledPropertyVariables(node, entries, func(field string) bool { return !isFlowBinding(field) }, scale)
	applied.boundSizeLimits = node.boundSizeLimits
	return err == nil && reflect.DeepEqual(applied, node)
}

func isTranslation(matrix [6]float32) bool {
	return matrix[0] == 1 && matrix[1] == 0 && matrix[3] == 0 && matrix[4] == 1
}

// Yoga places a quarter-turned, fixed child by its axis-aligned bounds. Keep
// its original transform in the occurrence, and use the bounds only to check
// that the parent's allocation and every sibling agree with the saved scene.
func sparseFlowBoxes(children []Node) ([]Node, bool) {
	var out []Node
	for i, child := range children {
		m := child.Transform
		if !child.Visible || child.Internal || child.LayoutAbsolute || isTranslation(m) {
			continue
		}
		if (child.Kind != "FRAME" && child.Kind != "RECTANGLE") || child.LayoutGrow != 0 || child.LayoutAlign == "STRETCH" ||
			child.autoLayout() || child.TargetAspectRatio != nil || child.SizeLimits != (SizeLimits{}) {
			return nil, false
		}
		if math.Abs(float64(m[0])) > 1e-6 || math.Abs(float64(m[4])) > 1e-6 ||
			(m[1] != -1 && m[1] != 1) || m[3] != -m[1] {
			return nil, false
		}
		if out == nil {
			out = slices.Clone(children)
		}
		left := m[2] + min(float32(0), m[1]*child.Height)
		top := m[5] + min(float32(0), m[3]*child.Width)
		child.Width, child.Height = child.Height, child.Width
		child.Transform = [6]float32{1, 0, left, 0, 1, top}
		out[i] = child
	}
	if out == nil {
		return children, true
	}
	return out, true
}

func (d *Document) matchesSparseFlow(ctx context.Context, parent Node, inputs, expected []Node) bool {
	// 父尺寸是源记录或缓存已经分配的尺寸。核验只计算其流内子项。
	inputs, ok := sparseFlowBoxes(inputs)
	if !ok {
		return false
	}
	expected, ok = sparseFlowBoxes(expected)
	if !ok {
		return false
	}
	_, geometry, err := d.MeasureStack(ctx, parent, inputs, [2]bool{true, true})
	if err != nil {
		return false
	}
	for _, child := range expected {
		if !child.Visible || child.Internal || child.LayoutAbsolute {
			continue
		}
		p, found := geometry[child.ID]
		if !found || !sameCachedDistance(p.X, child.Transform[2]) || !sameCachedDistance(p.Y, child.Transform[5]) ||
			!sameCachedDistance(p.Width, child.Width) || !sameCachedDistance(p.Height, child.Height) {
			return false
		}
	}
	return true
}

// InheritInstanceStack 逐字段继承主组件。默认内边距只填充各方向未声明的部分。
func InheritInstanceStack(placed, inherited StackLayout, present map[string]bool) StackLayout {
	target := &inherited
	for _, field := range []struct {
		target  *string
		value   string
		present bool
	}{
		{&target.Direction, placed.Direction, present["stackMode"]},
		{&target.PrimarySize, placed.PrimarySize, present["stackPrimarySizing"]},
		{&target.CounterSize, placed.CounterSize, present["stackCounterSizing"]},
		{&target.Justify, placed.Justify, present["stackPrimaryAlignItems"] || present["stackJustify"]},
		{&target.Align, placed.Align, present["stackCounterAlignItems"] || present["stackCounterAlign"]},
		{&target.Flow, placed.Flow, placed.Flow != ""},
		{&target.AlignContent, placed.AlignContent, present["stackCounterAlignContent"]},
	} {
		if field.present {
			*field.target = field.value
		}
	}
	if present["stackSpacing"] {
		target.Gap = placed.Gap
	}
	if present["stackCounterSpacing"] {
		target.CrossGap = placed.CrossGap
	}
	for i, name := range [...]string{"stackVerticalPadding", "stackPaddingRight", "stackPaddingBottom", "stackHorizontalPadding"} {
		if present[name] || present["stackPadding"] && !target.paddingSet[i] {
			target.Padding[i] = placed.Padding[i]
			target.paddingSet[i] = present[name]
		}
	}
	if present["stackWrap"] {
		target.Wrap = placed.Wrap
	}
	if present["stackReverseZIndex"] {
		target.ReverseZIndex = placed.ReverseZIndex
	}
	if placed.unsupportedReflow != "" {
		target.unsupportedReflow = placed.unsupportedReflow
	}
	return inherited
}
