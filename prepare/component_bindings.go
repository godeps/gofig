package prepare

import (
	"context"
	"fmt"
	"maps"
	"slices"

	figcodec "github.com/godeps/gofig/codec"
)

func (p *sceneProjection) projectInstanceBindings(ctx context.Context, layer map[string]any, node figcodec.Node, root figcodec.ID, edit figcodec.InstanceEdit, scale float32) ([]preparedEntry, bool, error) {
	var savedFontStyle bool
	for _, group := range []map[string]any{edit.Consumption, edit.Parameters} {
		list, _ := group["entries"].([]any)
		for _, value := range list {
			entry, _ := value.(map[string]any)
			source, _ := entry["variableField"].(string)
			if source == "FONT_STYLE" {
				savedFontStyle = true
				continue
			}
			if _, ok := sceneVariableFields[source]; !ok {
				return nil, false, fmt.Errorf("%w: 实例变量覆盖字段 %q", ErrUnsupported, source)
			}
		}
	}
	fields := map[string]any{"variableConsumptionMap": edit.Consumption, "parameterConsumptionMap": edit.Parameters}
	if savedFontStyle {
		// 完整变量声明位于所属实例的原始覆盖内。字形使用保存的字体信息。
		if p.nativeBlock == "" {
			if err := p.checkPlacedDrawing(ctx, root, "实例的复合字体样式变量"); err != nil {
				return nil, false, err
			}
		}
	}
	entries := variableBindingEntries(fields)
	if len(entries) == 0 {
		return nil, false, nil
	}
	bindings, scales, err := p.projectVariableBindingEntries(entries)
	if err != nil {
		return nil, false, err
	}
	old, _ := layer["boundVariables"].(map[string]string)
	oldScales, _ := layer["variableBindingScales"].(map[string]float64)
	bound, multiplied := make(map[string]string, len(old)+len(bindings)), make(map[string]float64, len(oldScales)+len(scales))
	maps.Copy(bound, old)
	maps.Copy(multiplied, oldScales)
	claims := make([]preparedEntry, 0, len(entries)+1)
	for _, field := range slices.Sorted(maps.Keys(entries)) {
		var declared any
		delete(bound, field)
		delete(multiplied, field)
		if id, found := bindings[field]; found {
			bound[field], declared = id, id
		}
		if unit, found := scales[field]; found {
			multiplied[field] = scaledBindingUnit(field, unit, float64(scale))
		}
		data := entries[field]
		if data != nil && data["dataType"] != "ALIAS" && data["dataType"] != "EXPRESSION" {
			continue
		}
		claims = append(claims, preparedEntry{"boundVariables/" + field, declared})
	}
	layer["boundVariables"], layer["variableBindingScales"] = bound, multiplied
	if p.nativeBlock == "" {
		block, err := p.checkPlacedVariableBindings(ctx, node, root, edit, scale)
		if err != nil {
			return nil, false, err
		}
		if block != "" {
			// 中间主组件的保存模式可能在真正的外层放置中发生改变。
			if err := p.checkPlacedDrawing(ctx, root, block); err != nil {
				return nil, false, err
			}
		}
	}
	_, text := entries["text"]
	if len(claims) != 0 {
		claims = append(claims, preparedEntry{"boundVariables", true})
	}
	return claims, text, nil
}

// 放置路径上的属性与原生画布使用同一套别名、表达式和缩放规则。
// 需要重算文本、轮廓或流内子项时保留具体的兼容性原因。
func (p *sceneProjection) checkPlacedVariableBindings(ctx context.Context, node figcodec.Node, root figcodec.ID, edit figcodec.InstanceEdit, scale float32) (string, error) {
	entries, err := edit.PropertyVariableEntries()
	if err != nil {
		return "", err
	}
	if p.styles == nil {
		p.styles = figcodec.NewStyleResolver(p.document)
	}
	variables, err := p.styles.Variables(ctx, p.values.index)
	if err != nil {
		return "", err
	}
	scope, err := variables.Scope(ctx, root)
	if err != nil {
		return "", err
	}
	if node.ID != root {
		scope, err = variables.LocalScope(ctx, scope, node.ID)
		if err != nil {
			return "", err
		}
	}
	scope = scope.WithModes(edit.VariableModes)
	for _, field := range slices.Sorted(maps.Keys(entries)) {
		data := entries[field]
		if data == nil {
			continue
		}
		switch field {
		case "TEXT_DATA", "FONT_FAMILY", "FONT_STYLE", "FONT_SIZE", "LINE_HEIGHT", "LETTER_SPACING":
			return fmt.Sprintf("实例排版变量字段 %q 需要重算文字", field), nil
		}
	}
	effective, err := scope.ApplyScaledPropertyVariables(node, entries, nil, scale)
	if err != nil {
		return err.Error(), nil
	}
	if !effective.Stack.Equal(node.Stack) {
		matches, err := p.document.MatchesStoredInstanceStack(ctx, node, effective.Stack)
		if err != nil {
			return "", err
		}
		if !matches {
			return "变量需要重算实例自动布局", nil
		}
	}
	sizeChanged := effective.Width != node.Width || effective.Height != node.Height
	moved := effective.Transform != node.Transform || effective.Visible != node.Visible
	if parent, ok := p.document.Node(node.Parent); ok && !node.LayoutAbsolute && parent.Stack.Direction != "" && parent.Stack.Direction != "NONE" && (moved || sizeChanged) {
		return "变量需要重算实例子层的父级自动布局", nil
	}
	if sizeChanged && (len(node.Children) != 0 || node.Kind == "INSTANCE" || node.Kind == "BOOLEAN_OPERATION" || node.Kind == "TEXT" || node.Kind == "VECTOR") {
		return fmt.Sprintf("尺寸变量需要重算实例图层 %s 的内容", node.ID), nil
	}
	if !effective.SameCornerShape(node) || effective.StrokeWeight != node.StrokeWeight {
		return fmt.Sprintf("实例图层 %s 的变量需要验证圆角或描边轮廓", node.ID), nil
	}
	return "", nil
}
