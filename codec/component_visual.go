package codec

import "fmt"

// PropertyVariableEntries 返回路径上定义或清除的绑定，保留现代参数的优先级。
func (edit InstanceEdit) PropertyVariableEntries() (map[string]map[string]any, error) {
	if edit.IsDerivedRecord() {
		if edit.Consumption != nil {
			return nil, fmt.Errorf("实例派生字段 %q 不能声明变量绑定", "variableConsumptionMap")
		}
		if edit.Parameters != nil {
			return nil, fmt.Errorf("实例派生字段 %q 不能声明变量绑定", "parameterConsumptionMap")
		}
	}
	for _, group := range []map[string]any{edit.Consumption, edit.Parameters} {
		if group == nil {
			continue
		}
		rows, ok := group["entries"].([]any)
		if !ok || len(group) != 1 {
			return nil, fmt.Errorf("实例的变量绑定 entries 无效")
		}
		if err := checkSizeLimitBindingEntries(group); err != nil {
			return nil, err
		}
		for _, value := range rows {
			entry, _ := value.(map[string]any)
			field, _ := entry["variableField"].(string)
			_, hasValue := entry["variableData"].(map[string]any)
			if field == "" || len(entry) != 1 && !(len(entry) == 2 && hasValue) {
				return nil, fmt.Errorf("实例变量绑定字段 %q 无效", field)
			}
		}
	}
	return PropertyVariableEntries(map[string]any{
		"variableConsumptionMap": edit.Consumption, "parameterConsumptionMap": edit.Parameters,
	}), nil
}

// ApplyAppearance 将显式圆角和描边覆盖转换到当前放置空间。
func (edit InstanceEdit) ApplyAppearance(node Node, scale float32) Node {
	if edit.CornerRadius != nil {
		node.Radius = *edit.CornerRadius * scale
	}
	for i, radius := range edit.CornerRadii {
		if radius != nil {
			node.CornerRadii[i], node.CornerRadiiSet[i] = *radius*scale, true
		}
	}
	if edit.SeparateCorners != nil {
		node.IndependentCorners = *edit.SeparateCorners
	}
	if edit.CornerSmoothing != nil {
		node.CornerSmoothing = *edit.CornerSmoothing
	}
	if edit.SeparateBorder != nil {
		node.IndependentStrokeWeights = *edit.SeparateBorder
	}
	if edit.StrokeWeight != nil {
		node.StrokeWeight = *edit.StrokeWeight * scale
	}
	if edit.StrokeAlign != nil {
		node.StrokeAlign = *edit.StrokeAlign
	}
	if edit.StrokeJoin != nil {
		node.StrokeJoin = *edit.StrokeJoin
	}
	return node
}

// ApplyLayout 将覆盖的布局单位、容器设置和子项设置应用到有效图层。
func (edit InstanceEdit) ApplyLayout(node Node, scale float32) Node {
	for _, field := range []struct {
		target *string
		value  string
	}{
		{&node.Stack.Direction, edit.StackMode},
		{&node.Stack.PrimarySize, edit.StackPrimarySizing},
		{&node.Stack.CounterSize, edit.StackCounterSizing},
		{&node.Stack.Justify, edit.StackPrimaryAlign},
		{&node.Stack.Align, edit.StackCounterAlign},
		{&node.Stack.AlignContent, edit.StackAlignContent},
		{&node.LayoutAlign, edit.StackChildAlign},
	} {
		if field.value != "" {
			*field.target = field.value
		}
	}
	if edit.StackPositioning != "" {
		node.LayoutAbsolute = edit.StackPositioning == "ABSOLUTE"
	}
	if value, ok := edit.Presentation["stackReverseZIndex"].(bool); ok {
		node.Stack.ReverseZIndex = value
	}
	for _, field := range []struct {
		key    string
		target *float32
	}{
		{"stackSpacing", &node.Stack.Gap}, {"stackCounterSpacing", &node.Stack.CrossGap},
		{"stackVerticalPadding", &node.Stack.Padding[0]}, {"stackPaddingRight", &node.Stack.Padding[1]},
		{"stackPaddingBottom", &node.Stack.Padding[2]}, {"stackHorizontalPadding", &node.Stack.Padding[3]},
	} {
		if value, ok := edit.StackDistances[field.key]; ok {
			*field.target = value * scale
		}
	}
	if grow, ok := edit.StackDistances["stackChildPrimaryGrow"]; ok {
		node.LayoutGrow = grow
	}
	return node
}

// CheckOccurrenceLayout 校验实例保存的布局覆盖。
func (edit InstanceEdit) CheckOccurrenceLayout(node Node) error {
	valid := func(value string, allowed ...string) bool {
		if value == "" {
			return true
		}
		for _, candidate := range allowed {
			if value == candidate {
				return true
			}
		}
		return false
	}
	if !valid(edit.StackMode, "NONE", "HORIZONTAL", "VERTICAL", "GRID") ||
		!valid(edit.StackPositioning, "AUTO", "ABSOLUTE") ||
		!valid(edit.StackPrimarySizing, "FIXED", "RESIZE_TO_FIT", "RESIZE_TO_FIT_WITH_IMPLICIT_SIZE") ||
		!valid(edit.StackCounterSizing, "FIXED", "RESIZE_TO_FIT", "RESIZE_TO_FIT_WITH_IMPLICIT_SIZE") ||
		!valid(edit.StackPrimaryAlign, "MIN", "CENTER", "MAX", "SPACE_BETWEEN", "SPACE_EVENLY", "BASELINE") ||
		!valid(edit.StackAlignContent, "AUTO", "SPACE_BETWEEN") ||
		!valid(edit.StackCounterAlign, "AUTO", "MIN", "CENTER", "MAX", "STRETCH", "BASELINE") ||
		!valid(edit.StackChildAlign, "AUTO", "INHERIT", "MIN", "CENTER", "MAX", "STRETCH", "BASELINE") {
		return fmt.Errorf("实例布局模式未支持")
	}
	if _, declared := edit.StackDistances["stackChildPrimaryGrow"]; declared && node.LayoutGrow < 0 {
		return fmt.Errorf("实例布局扩张比例无效")
	}
	if value, declared := edit.Presentation["targetAspectRatio"]; declared && !matchesPlacedAspectRatio(node, value) {
		return fmt.Errorf("实例布局字段 %q 与有效放置的宽高比锁不同", "targetAspectRatio")
	}
	return nil
}

func matchesPlacedAspectRatio(node Node, value any) bool {
	record, ok := value.(map[string]any)
	if !ok {
		return false
	}
	if len(record) == 0 {
		return node.TargetAspectRatio == nil
	}
	target, _ := record["value"].(map[string]any)
	x, xSet := target["x"].(float32)
	y, ySet := target["y"].(float32)
	// 排版和尺寸编辑读取放置层的锁。只接纳与该值一致的重复声明。
	return len(record) == 1 && len(target) == 2 && xSet && ySet && finite(x) && finite(y) && x >= 0 && y >= 0 &&
		node.TargetAspectRatio != nil && *node.TargetAspectRatio == (AspectRatioTarget{X: x, Y: y})
}

// CheckOccurrenceAppearance 比较覆盖前后的形状，检查原生绘制能否表达有效属性。
func (edit InstanceEdit) CheckOccurrenceAppearance(before, node Node) error {
	return edit.CheckOccurrenceAppearanceWithGeometry(before, node, InstanceEdit{})
}

// CheckOccurrenceAppearanceWithGeometry 额外核对与覆盖同路径保存的派生轮廓。
func (edit InstanceEdit) CheckOccurrenceAppearanceWithGeometry(before, node Node, derived InstanceEdit) error {
	if edit.HasCornerOverride() {
		// 轮廓化图标可显式保存默认平滑度。该声明须保留，但不会改变矢量轮廓。
		defaultVectorSmoothing := node.Kind == "VECTOR" && before.CornerSmoothing == 0 &&
			edit.CornerSmoothing != nil && *edit.CornerSmoothing == 0 &&
			edit.CornerRadius == nil && edit.CornerRadii == [4]*float32{} && edit.SeparateCorners == nil
		if !node.SupportsRectCorners() && !defaultVectorSmoothing && !edit.usesPlacedVectorRadius(before, node, derived) {
			if node.Kind == "VECTOR" && edit.CornerRadius != nil {
				return fmt.Errorf("矢量圆角覆盖 %g 需要同路径的原稿描边轮廓", node.Radius)
			}
			return fmt.Errorf("该实例形状需要额外的圆角绘制能力")
		}
		if !finite(node.Radius) || node.Radius < 0 || !finite(node.CornerSmoothing) ||
			node.CornerSmoothing < 0 || node.CornerSmoothing > 1 {
			return fmt.Errorf("实例圆角参数无效")
		}
		for _, radius := range node.ResolvedCornerRadii() {
			if !finite(radius) || radius < 0 {
				return fmt.Errorf("实例独立圆角半径无效")
			}
		}
	}
	if !edit.HasStrokeOverride() {
		return nil
	}
	if edit.HasBorderOverride() {
		for _, width := range edit.BorderWidths {
			if width != nil && !strokeLength(*width) {
				return fmt.Errorf("实例独立边框宽度无效")
			}
		}
		if node.IndependentStrokeWeights && !node.SupportsRectCorners() {
			return fmt.Errorf("该实例图层需要不支持的独立边框宽度")
		}
	}
	if edit.StrokeCap != nil && !supportsStrokeCap(*edit.StrokeCap) {
		return fmt.Errorf("实例描边端点未支持")
	}
	if edit.StrokeMiterLimit != nil && (!finite(*edit.StrokeMiterLimit) || *edit.StrokeMiterLimit < 0) {
		return fmt.Errorf("实例描边的尖角限制无效")
	}
	if edit.StrokeWeight != nil && (!finite(node.StrokeWeight) || node.StrokeWeight < 0) {
		return fmt.Errorf("实例描边宽度无效")
	}
	if edit.StrokeJoin != nil && node.StrokeJoin != "MITER" && node.StrokeJoin != "ROUND" && node.StrokeJoin != "BEVEL" {
		return fmt.Errorf("实例描边连接方式未支持")
	}
	if edit.DashPattern != nil {
		_, err := scaledDashPattern(edit.DashPattern, 1)
		return err
	}
	return nil
}

// SupportsOccurrenceSourceField 判断原生展示是否支持这种原始覆盖。
func SupportsOccurrenceSourceField(kind, field string, value any) bool {
	switch field {
	case "stackReverseZIndex":
		_, ok := value.(bool)
		return ok // The walker uses the placed value to order children without changing layout.
	case "autoRename":
		_, ok := value.(bool)
		return ok // naming metadata for future edits; the source renderer does not paint it
	case "exportBackgroundDisabled":
		disabled, ok := value.(bool)
		return ok && !disabled
	case "layoutGrids":
		// 空数组清除绘制辅助线，不影响约束或网格流布局。
		guides, ok := value.([]any)
		return ok && len(guides) == 0
	case "lockMode":
		if kind == "VECTOR" {
			switch value {
			case "NONE", "ALL", "BACKGROUND_ONLY":
				return true
			}
		}
	}
	return false
}
