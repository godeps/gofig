package prepare

import (
	"context"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"

	figcodec "github.com/godeps/gofig/codec"
)

// 变量覆盖的声明保存在实例覆盖表。准备场景在最终放置的模式下另行计算显示值。
func (p *sceneProjection) resolveLayoutBindings(ctx context.Context, source figcodec.ID, layer map[string]any, occurrence, savedSize bool) (bool, error) {
	scales, _ := layer["variableBindingScales"].(map[string]float64)
	bindings, _ := layer["boundVariables"].(map[string]string)
	var modes map[figcodec.ID]figcodec.ID
	for field, scale := range scales {
		switch field {
		case "width", "height":
			if savedSize {
				continue
			}
		case "opacity", "cornerRadius", "topLeftRadius", "topRightRadius", "bottomLeftRadius", "bottomRightRadius",
			"paddingLeft", "paddingTop", "paddingRight", "paddingBottom", "itemSpacing", "counterAxisSpacing",
			"gridRowGap", "gridColumnGap", "minWidth", "maxWidth", "minHeight", "maxHeight", "x", "y", "rotation",
			"strokeWeight", "borderTopWeight", "borderRightWeight", "borderBottomWeight", "borderLeftWeight",
			"fontSize", "lineHeight", "letterSpacing":
		default:
			continue
		}
		id, err := figcodec.ParseID(bindings[field])
		if err != nil {
			continue
		}
		variable, found := p.values.index.Resource(id)
		if !found || variable.ValueType != "FLOAT" {
			continue
		}
		if modes == nil {
			modes, err = p.layoutBindingModes(ctx, source, layer, occurrence)
			if err != nil {
				return false, err
			}
		}
		value, err := p.values.index.Value(variable, modes)
		number, ok := value.Value.(float32)
		if err != nil || !ok {
			// 兼容读取保留无法求值的声明与已保存数值。
			continue
		}
		effective := float64(number) * scale
		switch field {
		case "opacity":
			layer[field] = min(max(effective, 0), 1)
		case "lineHeight", "letterSpacing":
			layer[field] = map[string]any{"value": effective, "unit": "PIXELS"}
		default:
			layer[field] = effective
		}
	}
	if layer["type"] != "TEXT" {
		return false, nil
	}
	return p.resolveTextBinding(ctx, source, layer, occurrence, true)
}

func (p *sceneProjection) resolveTextBinding(ctx context.Context, source figcodec.ID, layer map[string]any, occurrence, invalidate bool) (bool, error) {
	bindings, _ := layer["boundVariables"].(map[string]string)
	if bindings["text"] == "" {
		return false, nil
	}
	id, err := figcodec.ParseID(bindings["text"])
	if err != nil {
		return false, err
	}
	variable, found := p.values.index.Resource(id)
	if !found {
		return false, nil
	}
	modes, err := p.layoutBindingModes(ctx, source, layer, occurrence)
	if err != nil {
		return false, err
	}
	value, err := p.values.index.Value(variable, modes)
	if err != nil {
		return false, err
	}
	text, ok := value.Value.(string)
	if !ok {
		return false, fmt.Errorf("%w: 实例文字绑定的非字符串值", ErrUnsupported)
	}
	if layer["text"] == text {
		return false, nil
	}
	layer["text"] = text
	if invalidate {
		// TS 在实例覆盖全部物化后解析文字变量；文字变化使布局框和字形失效，
		// 但保存的行底高度仍用于判断固定框中的溢出。
		layer["derivedLayout"], layer["derivedTextGlyphs"] = nil, nil
	}
	return true, nil
}

func (p *sceneProjection) layoutBindingModes(ctx context.Context, source figcodec.ID, layer map[string]any, occurrence bool) (map[figcodec.ID]figcodec.ID, error) {
	if !occurrence {
		return p.document.EffectiveVariableModes(ctx, source, p.values.index)
	}
	modes := make(map[figcodec.ID]figcodec.ID)
	for current := layer; current != nil; {
		explicit, _ := current["variableModes"].(map[string]string)
		for key, value := range explicit {
			set, setErr := figcodec.ParseID(key)
			mode, modeErr := figcodec.ParseID(value)
			if _, found := modes[set]; !found && setErr == nil && modeErr == nil {
				modes[set] = mode
			}
		}
		parent, _ := current["parentId"].(string)
		id, err := figcodec.ParseID(parent)
		if err != nil {
			break
		}
		current = p.nodes[id]
		if current == nil {
			saved, err := p.document.EffectiveVariableModes(ctx, id, p.values.index)
			if err != nil {
				return nil, err
			}
			for set, mode := range saved {
				if _, found := modes[set]; !found {
					modes[set] = mode
				}
			}
		}
	}
	return modes, nil
}

var sceneVariableFields = map[string]string{
	"CORNER_RADIUS": "cornerRadius", "RECTANGLE_TOP_LEFT_CORNER_RADIUS": "topLeftRadius",
	"RECTANGLE_TOP_RIGHT_CORNER_RADIUS": "topRightRadius", "RECTANGLE_BOTTOM_LEFT_CORNER_RADIUS": "bottomLeftRadius",
	"RECTANGLE_BOTTOM_RIGHT_CORNER_RADIUS": "bottomRightRadius", "STROKE_WEIGHT": "strokeWeight",
	"BORDER_TOP_WEIGHT": "borderTopWeight", "BORDER_RIGHT_WEIGHT": "borderRightWeight",
	"BORDER_BOTTOM_WEIGHT": "borderBottomWeight", "BORDER_LEFT_WEIGHT": "borderLeftWeight",
	"STACK_SPACING": "itemSpacing", "STACK_PADDING_LEFT": "paddingLeft", "STACK_PADDING_TOP": "paddingTop",
	"STACK_PADDING_RIGHT": "paddingRight", "STACK_PADDING_BOTTOM": "paddingBottom", "STACK_COUNTER_SPACING": "counterAxisSpacing",
	"GRID_ROW_GAP": "gridRowGap", "GRID_COLUMN_GAP": "gridColumnGap", "TEXT_DATA": "text", "VISIBLE": "visible",
	"OPACITY": "opacity", "WIDTH": "width", "HEIGHT": "height", "MIN_WIDTH": "minWidth", "MAX_WIDTH": "maxWidth",
	"MIN_HEIGHT": "minHeight", "MAX_HEIGHT": "maxHeight", "X_POSITION": "x", "Y_POSITION": "y", "ROTATION": "rotation",
	"FONT_SIZE": "fontSize", "LETTER_SPACING": "letterSpacing", "LINE_HEIGHT": "lineHeight", "FONT_FAMILY": "fontFamily",
}

func scaledBindingUnit(field string, unit, factor float64) float64 {
	if field == "opacity" || field == "rotation" {
		return unit
	}
	return unit * factor
}

func scaleLayoutBindingUnits(layer map[string]any, factor float32, placedRoot bool) {
	if factor == 1 {
		return
	}
	scales, _ := layer["variableBindingScales"].(map[string]float64)
	if len(scales) == 0 {
		return
	}
	var placedEntries map[string]map[string]any
	if placedRoot {
		record, _ := layer["source"].(sourceRecord)
		placedEntries = variableBindingEntries(record.FIG.RawNodeFields)
	}
	scales = maps.Clone(scales)
	for field, unit := range scales {
		value, _ := placedEntries[field]["value"].(map[string]any)
		if value["expressionValue"] == nil {
			scales[field] = scaledBindingUnit(field, unit, float64(factor))
		}
	}
	layer["variableBindingScales"] = scales
}

func projectAssignmentScales(layer map[string]any, factor float64) {
	if layer["type"] != "INSTANCE" || factor == 1 {
		return
	}
	scales := map[string]float64{"opacity": 0.01}
	for _, field := range sceneVariableFields {
		switch field {
		case "opacity", "rotation", "visible", "text", "fontFamily":
		default:
			scales[field] = factor
		}
	}
	layer["variableAssignmentScales"] = scales
}

// 放置逐字段覆盖主组件绑定。显式清除及未解析的声明仍占用该字段。
func (p *sceneProjection) inheritComponentVariableBindings(layer, definition map[string]any, factor float32) error {
	base, _ := definition["boundVariables"].(map[string]string)
	record, _ := layer["source"].(sourceRecord)
	baseScales, _ := definition["variableBindingScales"].(map[string]float64)
	baseSource, _ := definition["source"].(sourceRecord)
	if remaining, reset := inheritedVariableMaps(baseSource.FIG.RawNodeFields, record.FIG.RawNodeFields); reset {
		var err error
		base, baseScales, err = p.projectVariableBindings(remaining)
		if err != nil {
			return err
		}
		for field, unit := range baseScales {
			baseScales[field] = scaledBindingUnit(field, unit, float64(factor))
		}
	}
	if len(base) == 0 {
		return nil
	}
	declared := variableBindingEntries(record.FIG.RawNodeFields)
	local, _ := layer["boundVariables"].(map[string]string)
	localScales, _ := layer["variableBindingScales"].(map[string]float64)
	var inherited map[string]string
	var scales map[string]float64
	for field, id := range base {
		// 填充和描边按各自的绘制列表继承，不能混用两个列表中的位置。
		_, owned := declared[field]
		if owned || strings.Contains(field, "/") || local[field] != "" {
			continue
		}
		if inherited == nil {
			inherited = make(map[string]string, len(base)+len(local))
			maps.Copy(inherited, local)
		}
		inherited[field] = id
		if unit, found := baseScales[field]; found {
			if scales == nil {
				scales = make(map[string]float64, len(baseScales)+len(localScales))
				maps.Copy(scales, localScales)
			}
			scales[field] = unit
		}
	}
	if inherited != nil {
		layer["boundVariables"] = inherited
	}
	if scales != nil {
		layer["variableBindingScales"] = scales
	}
	return nil
}

// A placement with entries merges property declarations by field. With no entries,
// an explicitly saved empty list replaces just that list on the component.
func inheritedVariableMaps(definition, placement map[string]any) (map[string]any, bool) {
	const variables, parameters = "variableConsumptionMap", "parameterConsumptionMap"
	_, hasVariables := placement[variables]
	_, hasParameters := placement[parameters]
	if !hasVariables && !hasParameters {
		return nil, false
	}
	for _, key := range [...]string{variables, parameters} {
		group, _ := placement[key].(map[string]any)
		entries, _ := group["entries"].([]any)
		if len(entries) != 0 {
			return nil, false
		}
	}
	remaining := map[string]any{}
	if !hasVariables {
		remaining[variables] = definition[variables]
	}
	if !hasParameters {
		remaining[parameters] = definition[parameters]
	}
	return remaining, true
}

func (p *sceneProjection) projectVariableBindings(fields map[string]any) (map[string]string, map[string]float64, error) {
	return p.projectVariableBindingEntries(variableBindingEntries(fields))
}

func variableBindingEntries(fields map[string]any) map[string]map[string]any {
	return variableBindingEntriesForFields(fields, sceneVariableFields)
}

func variableBindingEntriesForFields(fields map[string]any, names map[string]string) map[string]map[string]any {
	var entries map[string]map[string]any
	for _, key := range []string{"variableConsumptionMap", "parameterConsumptionMap"} {
		raw, _ := fields[key].(map[string]any)
		list, _ := raw["entries"].([]any)
		for _, item := range list {
			entry, _ := item.(map[string]any)
			source, _ := entry["variableField"].(string)
			if field, supported := names[source]; supported {
				if entries == nil {
					entries = make(map[string]map[string]any)
				}
				entries[field], _ = entry["variableData"].(map[string]any)
			}
		}
	}
	return entries
}

func (p *sceneProjection) projectVariableBindingEntries(entries map[string]map[string]any) (map[string]string, map[string]float64, error) {
	if len(entries) == 0 {
		return nil, nil, nil
	}
	bindings, scales := make(map[string]string), make(map[string]float64)
	for _, field := range slices.Sorted(maps.Keys(entries)) {
		data := entries[field]
		if data["dataType"] != "ALIAS" && data["dataType"] != "EXPRESSION" {
			continue
		}
		term, ok := variableTerm(data, 0)
		if !ok || term.ref == nil {
			return nil, nil, fmt.Errorf("%w: 图层属性 %q 的变量表达式", ErrUnsupported, field)
		}
		variable, exists := p.values.index.Resolve(*term.ref)
		if !exists || variable.Kind != "VARIABLE" {
			if term.ref.GUID == nil {
				// 未随稿件保存的图库变量保留原始引用，并继续使用记录中的字面量。
				continue
			}
			variable.ID = *term.ref.GUID
		} else if term.ref.GUID == nil {
			term.alias["guid"] = map[string]any{"sessionID": variable.ID.Session, "localID": variable.ID.Local}
		}
		bindings[field] = variable.ID.String()
		switch field {
		case "text", "visible", "fontFamily":
		case "opacity":
			scales[field] = term.multiplier * 0.01
		default:
			scales[field] = term.multiplier
		}
	}
	return bindings, scales, nil
}

type linearVariable struct {
	multiplier float64
	ref        *figcodec.ResourceRef
	alias      map[string]any
}

func variableTerm(data map[string]any, depth int) (linearVariable, bool) {
	if depth >= 32 {
		return linearVariable{}, false
	}
	value, _ := data["value"].(map[string]any)
	if ref, ok := value["alias"].(map[string]any); ok {
		return aliasTerm(ref)
	}
	if constant, ok := value["floatValue"].(float32); ok {
		number := float64(constant)
		return linearVariable{multiplier: number}, !math.IsNaN(number) && !math.IsInf(number, 0)
	}
	expression, _ := value["expressionValue"].(map[string]any)
	args, _ := expression["expressionArguments"].([]any)
	switch expression["expressionFunction"] {
	case "STRINGIFY", "IS_TRUTHY":
		if len(args) == 1 {
			arg, _ := args[0].(map[string]any)
			value, _ := arg["value"].(map[string]any)
			ref, _ := value["alias"].(map[string]any)
			return aliasTerm(ref)
		}
	case "MULTIPLY":
		if len(args) == 0 {
			return linearVariable{}, false
		}
		result := linearVariable{multiplier: 1}
		for _, child := range args {
			arg, _ := child.(map[string]any)
			term, ok := variableTerm(arg, depth+1)
			if !ok || term.ref != nil && result.ref != nil {
				return linearVariable{}, false
			}
			if term.ref != nil {
				result.ref, result.alias = term.ref, term.alias
			}
			result.multiplier *= term.multiplier
		}
		return result, !math.IsNaN(result.multiplier) && !math.IsInf(result.multiplier, 0)
	}
	return linearVariable{}, false
}

func aliasTerm(value map[string]any) (linearVariable, bool) {
	if guid, ok := componentGUID(value["guid"]); ok {
		return linearVariable{multiplier: 1, ref: &figcodec.ResourceRef{GUID: &guid}, alias: value}, true
	}
	if asset, ok := value["assetRef"].(map[string]any); ok {
		if key, ok := asset["key"].(string); ok && key != "" {
			version, _ := asset["version"].(string)
			return linearVariable{multiplier: 1, ref: &figcodec.ResourceRef{Key: key, Version: version}, alias: value}, true
		}
	}
	return linearVariable{}, false
}
