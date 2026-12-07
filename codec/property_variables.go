package codec

import (
	"context"
	"encoding/binary"
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/godeps/gofig/codec/kiwi"
)

// PropertyBinding 保存一条可由原生画布计算的 FIG 变量声明。
type PropertyBinding struct {
	Reference  ResourceRef
	Scale      float64
	operation  string
	result     string
	fontWeight bool
}

// ParsePropertyBinding 解码直接别名和单个别名的线性换算。缩放采用 TS 场景属性的单位。
func ParsePropertyBinding(field string, data map[string]any) (PropertyBinding, error) {
	var fontWeight bool
	if field == "FONT_STYLE" && data["dataType"] == "FONT_STYLE" {
		value, _ := data["value"].(map[string]any)
		candidates, _ := value["fontStyleValue"].(map[string]any)
		named, _ := candidates["asString"].(map[string]any)
		if named == nil {
			named, _ = candidates["asFloat"].(map[string]any)
			fontWeight = named != nil
		}
		if len(value) != 1 || len(candidates) != 1 || named == nil {
			return PropertyBinding{}, fmt.Errorf("图层属性 %q 的复合字体样式需要额外能力", field)
		}
		data = named
	}
	term, ok := variableTerm(data, 0)
	if !ok || term.ref == nil {
		return PropertyBinding{}, fmt.Errorf("图层属性 %q 的变量表达式不支持", field)
	}
	term.result, _ = data["resolvedDataType"].(string)
	if field == "OPACITY" || field == "opacity" {
		term.Scale *= .01
	}
	return PropertyBinding{Reference: *term.ref, Scale: term.Scale, operation: term.operation, result: term.result, fontWeight: fontWeight}, nil
}

type variableFactor struct {
	ref       *ResourceRef
	Scale     float64
	operation string
	result    string
}

func variableTerm(data map[string]any, depth int) (variableFactor, bool) {
	if depth >= 64 {
		return variableFactor{}, false
	}
	value, _ := data["value"].(map[string]any)
	switch {
	case len(value) != 1:
		return variableFactor{}, false
	case value["alias"] != nil:
		kind, _ := data["dataType"].(string)
		if kind != "ALIAS" {
			return variableFactor{}, false
		}
		ref, ok := variableReference(value["alias"])
		return variableFactor{ref: &ref, Scale: 1}, ok
	case value["floatValue"] != nil:
		constant, ok := value["floatValue"].(float32)
		kind := data["dataType"]
		return variableFactor{Scale: float64(constant)}, ok && finite(constant) && (kind == nil || kind == "FLOAT")
	}
	expression, _ := value["expressionValue"].(map[string]any)
	args, _ := expression["expressionArguments"].([]any)
	if data["dataType"] != "EXPRESSION" || len(args) == 0 {
		return variableFactor{}, false
	}
	operation, _ := expression["expressionFunction"].(string)
	switch operation {
	case "STRINGIFY", "IS_TRUTHY":
		if len(args) != 1 {
			return variableFactor{}, false
		}
		arg, _ := args[0].(map[string]any)
		argValue, _ := arg["value"].(map[string]any)
		if arg["dataType"] != "ALIAS" || len(argValue) != 1 {
			return variableFactor{}, false
		}
		ref, ok := variableReference(argValue["alias"])
		return variableFactor{ref: &ref, Scale: 1, operation: operation}, ok
	case "MULTIPLY":
		result := variableFactor{Scale: 1, operation: operation}
		for _, child := range args {
			arg, _ := child.(map[string]any)
			term, ok := variableTerm(arg, depth+1)
			if !ok || term.operation != "" && term.operation != "MULTIPLY" || term.ref != nil && result.ref != nil {
				return variableFactor{}, false
			}
			if term.ref != nil {
				result.ref = term.ref
			}
			result.Scale *= term.Scale
		}
		return result, !math.IsNaN(result.Scale) && !math.IsInf(result.Scale, 0)
	default:
		return variableFactor{}, false
	}
}

func variableReference(raw any) (ResourceRef, bool) {
	ref, _ := raw.(map[string]any)
	if id, ok := styleGUID(ref["guid"]); ok {
		return ResourceRef{GUID: &id}, true
	}
	asset, _ := ref["assetRef"].(map[string]any)
	key, _ := asset["key"].(string)
	version, _ := asset["version"].(string)
	return ResourceRef{Key: key, Version: version}, key != ""
}

var cornerVariableFields = [...]string{"RECTANGLE_TOP_LEFT_CORNER_RADIUS", "RECTANGLE_TOP_RIGHT_CORNER_RADIUS",
	"RECTANGLE_BOTTOM_RIGHT_CORNER_RADIUS", "RECTANGLE_BOTTOM_LEFT_CORNER_RADIUS"}

var strokeSideVariableFields = [...]string{"BORDER_TOP_WEIGHT", "BORDER_RIGHT_WEIGHT", "BORDER_BOTTOM_WEIGHT", "BORDER_LEFT_WEIGHT"}

var consumptionFields = [...]string{"variableConsumptionMap", "parameterConsumptionMap"}

// PropertyVariableEntries 按 FIG 的现代参数覆盖旧消费表，含用于清除旧绑定的字面量声明。
func PropertyVariableEntries(fields map[string]any) map[string]map[string]any {
	var entries map[string]map[string]any
	for _, key := range consumptionFields {
		raw, _ := fields[key].(map[string]any)
		list, _ := raw["entries"].([]any)
		for _, item := range list {
			entry, _ := item.(map[string]any)
			if entries == nil {
				entries = make(map[string]map[string]any)
			}
			field, _ := entry["variableField"].(string)
			entries[field], _ = entry["variableData"].(map[string]any)
		}
	}
	return entries
}

// HasPropertyVariables 报告图层是否保存了任一属性消费表。
func (node Node) HasPropertyVariables() bool { return node.hasVariableBindings }

// PropertyBindings 读取源图层的绑定和原始字段名，不修改底层记录。
func (d *Document) PropertyBindings(ctx context.Context, node Node) (map[string]map[string]any, error) {
	if !node.hasVariableBindings {
		return nil, nil
	}
	fields := make(map[string]any, len(consumptionFields))
	err := d.VisitFields(ctx, node.ID, func(field *kiwi.Field, raw []byte) error {
		if !slices.Contains(consumptionFields[:], field.Name) {
			return nil
		}
		value, err := field.DecodeValue(ctx, raw, 65_536)
		fields[field.Name] = value
		if err != nil {
			return err
		}
		group, _ := value.(map[string]any)
		return checkSizeLimitBindingEntries(group)
	})
	return PropertyVariableEntries(fields), err
}

func checkSizeLimitBindingEntries(group map[string]any) error {
	rows, _ := group["entries"].([]any)
	var declared [len(sizeLimitProperties)]bool
	for _, row := range rows {
		entry, _ := row.(map[string]any)
		field, _ := entry["variableField"].(string)
		axis := slices.Index(sizeLimitProperties[:], field)
		if axis < 0 {
			continue
		}
		_, hasData := entry["variableData"].(map[string]any)
		if declared[axis] || len(entry) != 1 && !(len(entry) == 2 && hasData) {
			return fmt.Errorf("图层的 %s 变量声明重复或无效", field)
		}
		declared[axis] = true
	}
	return nil
}

// PropertyValue 返回绑定的有效值和源变量。类型和表达式在写入渲染属性前检查。
func (scope *VariableScope) PropertyValue(field string, binding PropertyBinding) (any, ID, error) {
	variable, found := scope.resolver.index.Resolve(binding.Reference)
	if !found || variable.Kind != "VARIABLE" {
		return nil, ID{}, fmt.Errorf("图层属性 %q 缺少变量引用", field)
	}
	value, err := scope.Value(variable)
	if err != nil {
		return nil, ID{}, fmt.Errorf("图层属性 %q: %w", field, err)
	}
	target := propertyType(field)
	if binding.fontWeight {
		target = "FLOAT"
	}
	if binding.result != "" && binding.result != target &&
		!(field == "TEXT_DATA" && binding.result == "TEXT_DATA" && target == "STRING") {
		return nil, ID{}, fmt.Errorf("图层属性 %q 的绑定结果类型为 %s，预期 %s", field, binding.result, target)
	}
	switch target {
	case "FLOAT":
		number, ok := value.Value.(float32)
		scaled := float32(float64(number) * binding.Scale)
		if ok && finite(scaled) && (binding.operation == "" || binding.operation == "MULTIPLY") {
			return scaled, variable.ID, nil
		}
	case "STRING":
		if binding.operation == "" && value.Type == "STRING" {
			return value.Value, variable.ID, nil
		}
		if field == "TEXT_DATA" && binding.operation == "STRINGIFY" {
			switch value := value.Value.(type) {
			case float32:
				return variableNumberText(value), variable.ID, nil
			case bool:
				return strconv.FormatBool(value), variable.ID, nil
			case string:
				return value, variable.ID, nil
			}
		}
	case "BOOLEAN":
		if value.Type == "BOOLEAN" && (binding.operation == "" || binding.operation == "IS_TRUTHY") {
			return value.Value, variable.ID, nil
		}
		if binding.operation == "IS_TRUTHY" {
			switch value := value.Value.(type) {
			case string:
				return value != "" && !slices.Contains([]string{"false", "no", "off"}, strings.ToLower(strings.TrimSpace(value))), variable.ID, nil
			case float32:
				return value != 0, variable.ID, nil
			}
		}
	}
	return nil, ID{}, fmt.Errorf("图层属性 %q 的变量类型 %s 或换算不支持", field, value.Type)
}

func propertyType(field string) string {
	switch field {
	case "TEXT_DATA", "FONT_FAMILY", "FONT_STYLE":
		return "STRING"
	case "VISIBLE":
		return "BOOLEAN"
	case "WIDTH", "HEIGHT", "MIN_WIDTH", "MAX_WIDTH", "MIN_HEIGHT", "MAX_HEIGHT", "OPACITY",
		"CORNER_RADIUS", "RECTANGLE_TOP_LEFT_CORNER_RADIUS", "RECTANGLE_TOP_RIGHT_CORNER_RADIUS",
		"RECTANGLE_BOTTOM_LEFT_CORNER_RADIUS", "RECTANGLE_BOTTOM_RIGHT_CORNER_RADIUS",
		"STROKE_WEIGHT", "BORDER_TOP_WEIGHT", "BORDER_RIGHT_WEIGHT", "BORDER_BOTTOM_WEIGHT", "BORDER_LEFT_WEIGHT",
		"STACK_SPACING", "STACK_COUNTER_SPACING", "STACK_PADDING_TOP", "STACK_PADDING_RIGHT", "STACK_PADDING_BOTTOM",
		"STACK_PADDING_LEFT", "FONT_SIZE", "LINE_HEIGHT", "LETTER_SPACING",
		"GRID_ROW_GAP", "GRID_COLUMN_GAP", "X_POSITION", "Y_POSITION":
		return "FLOAT"
	default:
		return ""
	}
}

func variableNumberText(value float32) string {
	number := float64(value)
	if math.Abs(number) < 1e-6 {
		return "0"
	}
	if math.Trunc(number) == number {
		return strconv.FormatInt(int64(min(math.MaxInt32, max(math.MinInt32, number))), 10)
	}
	return strconv.FormatFloat(number, 'f', 2, 64)
}

// ApplyPropertyVariables 求当前渲染属性。显式实例覆盖由调用方跳过，原始记录不变。
func (scope *VariableScope) ApplyPropertyVariables(node Node, entries map[string]map[string]any, skip func(string) bool) (Node, error) {
	return scope.ApplyScaledPropertyVariables(node, entries, skip, 1)
}

// ApplyScaledPropertyVariables 按放置比例换算尺寸和位置变量。
func (scope *VariableScope) ApplyScaledPropertyVariables(node Node, entries map[string]map[string]any, skip func(string) bool, scale float32) (Node, error) {
	var unsupported string
	for _, field := range slices.Sorted(maps.Keys(entries)) {
		data := entries[field]
		if skip != nil && skip(field) {
			continue
		}
		// TS 保留其他图层的文本内容绑定，但仅文字图层使用它。
		if field == "TEXT_DATA" && node.Kind != "TEXT" && node.Kind != "TEXT_PATH" {
			continue
		}
		if SizeLimitSourceField(field) != "" && data != nil {
			switch data["dataType"] {
			case "ALIAS", "EXPRESSION":
			case "FLOAT":
				if data["resolvedDataType"] != nil && data["resolvedDataType"] != "FLOAT" {
					return node, fmt.Errorf("图层属性 %q 的字面声明类型无效", field)
				}
				values, _ := data["value"].(map[string]any)
				if number, ok := values["floatValue"].(float32); len(values) == 1 && ok && finite(number) && number >= 0 {
					continue
				}
				return node, fmt.Errorf("图层属性 %q 的字面声明无效", field)
			default:
				return node, fmt.Errorf("图层属性 %q 的变量声明类型无效", field)
			}
		}
		if data["dataType"] == nil || data["dataType"] == "PROP_REF" {
			continue
		}
		switch data["dataType"] {
		case "ALIAS", "EXPRESSION":
		case "FONT_STYLE":
			if field != "FONT_STYLE" {
				unsupported = field
				continue
			}
		case "BOOLEAN", "FLOAT", "STRING", "TEXT_DATA", "COLOR", "INVALID":
			continue
		default:
			unsupported = field
			continue
		}
		if propertyType(field) == "" {
			unsupported = field
			continue
		}
		binding, err := ParsePropertyBinding(field, data)
		if err != nil {
			return node, err
		}
		value, _, err := scope.PropertyValue(field, binding)
		if err != nil {
			return node, err
		}
		switch field {
		case "FONT_FAMILY":
			// Keep the recorded font face when the collection's authored default names it
			// with token separators. The scene renderer retains the stored family for
			// string bindings; a different family or mode still follows the live path.
			family := value.(string)
			if strings.Contains(node.FontFamily, " ") && family == strings.ReplaceAll(node.FontFamily, " ", "_") {
				authored, _, err := scope.resolver.defaults.PropertyValue(field, binding)
				if err != nil {
					return node, err
				}
				if family == authored {
					continue
				}
			}
		case "WIDTH", "HEIGHT", "MIN_WIDTH", "MIN_HEIGHT", "MAX_WIDTH", "MAX_HEIGHT", "X_POSITION", "Y_POSITION", "CORNER_RADIUS", "STROKE_WEIGHT",
			"STACK_SPACING", "STACK_COUNTER_SPACING", "STACK_PADDING_TOP", "STACK_PADDING_RIGHT", "STACK_PADDING_BOTTOM", "STACK_PADDING_LEFT",
			"RECTANGLE_TOP_LEFT_CORNER_RADIUS", "RECTANGLE_TOP_RIGHT_CORNER_RADIUS", "RECTANGLE_BOTTOM_RIGHT_CORNER_RADIUS", "RECTANGLE_BOTTOM_LEFT_CORNER_RADIUS",
			"BORDER_TOP_WEIGHT", "BORDER_RIGHT_WEIGHT", "BORDER_BOTTOM_WEIGHT", "BORDER_LEFT_WEIGHT":
			value = value.(float32) * scale
			if !finite(value.(float32)) || SizeLimitSourceField(field) != "" && scale <= 0 {
				return node, fmt.Errorf("图层属性 %q 的变量缩放无效", field)
			}
		}
		if !applyPropertyValue(&node, field, value) {
			unsupported = field
		}
	}
	if unsupported != "" {
		return node, fmt.Errorf("图层属性 %q 的变量绑定尚未支持", unsupported)
	}
	return node, nil
}

func applyPropertyValue(node *Node, field string, value any) bool {
	number, _ := value.(float32)
	if axis := slices.Index(sizeLimitProperties[:], field); axis >= 0 {
		if number < 0 {
			return false
		}
		*node.SizeLimits.axes()[axis], _ = sizeLimitAxis(&number, axis >= 2)
		node.boundSizeLimits |= 1 << axis
		return true
	}
	switch field {
	case "WIDTH", "HEIGHT":
		if number < 0 {
			return false
		}
		if field == "WIDTH" {
			node.Width = number
		} else {
			node.Height = number
		}
		node.HasSize = true
	case "X_POSITION":
		node.Transform[2] = number
	case "Y_POSITION":
		node.Transform[5] = number
	case "OPACITY":
		node.Opacity = max(0, min(1, number))
	case "VISIBLE":
		node.Visible = value.(bool)
	case "CORNER_RADIUS":
		if number < 0 || node.Kind == "VECTOR" || node.Kind == "LINE" {
			return false
		}
		node.Radius = number
	case "RECTANGLE_TOP_LEFT_CORNER_RADIUS", "RECTANGLE_TOP_RIGHT_CORNER_RADIUS",
		"RECTANGLE_BOTTOM_RIGHT_CORNER_RADIUS", "RECTANGLE_BOTTOM_LEFT_CORNER_RADIUS":
		// Figma 可在统一圆角的其他形状上保留四角别名；保存值不等于启用独立圆角。
		if !strokeLength(number) || node.IndependentCorners && node.Kind != "INSTANCE" && !node.SupportsRectCorners() {
			return false
		}
		i := slices.Index(cornerVariableFields[:], field)
		node.CornerRadii[i], node.CornerRadiiSet[i] = number, true
	case "BORDER_TOP_WEIGHT", "BORDER_RIGHT_WEIGHT", "BORDER_BOTTOM_WEIGHT", "BORDER_LEFT_WEIGHT":
		if !strokeLength(number) || node.Kind != "INSTANCE" && !node.SupportsRectCorners() {
			return false
		}
		var sides [4]*float32
		if node.variableStrokeSides != nil {
			sides = *node.variableStrokeSides
		}
		i := slices.Index(strokeSideVariableFields[:], field)
		sides[i], node.variableStrokeSides = &number, &sides
	case "STROKE_WEIGHT":
		if number < 0 || node.Kind == "VECTOR" || node.Kind == "LINE" {
			return false
		}
		node.StrokeWeight = number
	case "STACK_SPACING":
		node.Stack.Gap = number
	case "STACK_COUNTER_SPACING":
		node.Stack.CrossGap = number
	case "STACK_PADDING_TOP", "STACK_PADDING_RIGHT", "STACK_PADDING_BOTTOM", "STACK_PADDING_LEFT":
		if number < 0 {
			return false
		}
		index := slices.Index([]string{"STACK_PADDING_TOP", "STACK_PADDING_RIGHT", "STACK_PADDING_BOTTOM", "STACK_PADDING_LEFT"}, field)
		node.Stack.Padding[index] = number
	case "TEXT_DATA", "FONT_FAMILY", "FONT_STYLE", "FONT_SIZE", "LINE_HEIGHT", "LETTER_SPACING":
		if node.Kind != "TEXT" {
			return false
		}
		switch field {
		case "TEXT_DATA":
			node.Text = value.(string)
		case "FONT_FAMILY":
			if node.FontFamily != value.(string) {
				node.FontPostScript = ""
			}
			node.FontFamily = value.(string)
		case "FONT_STYLE":
			if weight, ok := value.(float32); ok {
				return applyFontWeight(node, weight)
			}
			name := value.(string)
			if name == "" {
				return false
			}
			// Figma string variables use "italic" for the regular italic face.
			// Keep the authored face name, including the distinction from oblique,
			// optical-size masters, and heavier italic weights.
			if strings.EqualFold(name, node.FontStyle) ||
				strings.EqualFold(name, "italic") && strings.EqualFold(node.FontStyle, "Regular Italic") {
				return true
			}
			node.FontPostScript = ""
			node.FontStyle = name
		case "FONT_SIZE":
			if number <= 0 {
				return false
			}
			node.FontSize = number
		case "LINE_HEIGHT":
			if number <= 0 {
				return false
			}
			node.LineHeight = TextLength{Value: number, Unit: "PIXELS"}
		case "LETTER_SPACING":
			node.LetterSpacing = TextLength{Value: number, Unit: "PIXELS"}
		}
	default:
		return false
	}
	return true
}

// unbindProperties 只从两个消费表移除显式编辑的声明，复制其余条目的原始字节。
func (d *Document) unbindProperties(ctx context.Context, node *Node, fields ...string) (map[string][]byte, error) {
	patch := make(map[string][]byte)
	if !node.hasVariableBindings || len(fields) == 0 {
		return patch, nil
	}
	err := d.VisitFields(ctx, node.ID, func(field *kiwi.Field, raw []byte) error {
		if !slices.Contains(consumptionFields[:], field.Name) {
			return nil
		}
		def := field.RecordDefinition()
		list := def.Field("entries")
		if list == nil {
			return fmt.Errorf("图层属性绑定缺少条目定义")
		}
		encoded, err := lookupField(ctx, def, raw, "entries")
		if err != nil || encoded == nil {
			return err
		}
		var kept [][]byte
		var changed bool
		err = list.VisitRecords(ctx, encoded, func(def *kiwi.Definition, raw []byte) error {
			enum, err := lookupField(ctx, def, raw, "variableField")
			if err != nil {
				return err
			}
			if enum != nil {
				name, err := readEnum(ctx, def.Field("variableField"), enum)
				if err != nil {
					return err
				}
				if slices.Contains(fields, name) {
					data, err := lookupField(ctx, def, raw, "variableData")
					if err != nil {
						return err
					}
					if data != nil {
						kind := def.Field("variableData").RecordDefinition()
						encoded, err := lookupField(ctx, kind, data, "dataType")
						if err != nil {
							return err
						}
						if encoded != nil {
							name, err := readEnum(ctx, kind.Field("dataType"), encoded)
							if err != nil {
								return err
							}
							if name == "ALIAS" || name == "EXPRESSION" {
								changed = true
								return nil
							}
						}
					}
				}
			}
			kept = append(kept, raw)
			return nil
		})
		if err != nil || !changed {
			return err
		}
		encoded, err = list.EncodeRecords(kept)
		if err != nil {
			return err
		}
		patch[field.Name], err = def.Rewrite(ctx, raw, map[string][]byte{"entries": encoded})
		return err
	})
	return patch, err
}

// CheckVariableText 拒绝会因改变运行时文字而失效的字符级样式。
func (d *Document) CheckVariableText(ctx context.Context, id ID) error {
	return d.VisitFields(ctx, id, func(field *kiwi.Field, raw []byte) error {
		if field.Name != "textData" {
			return nil
		}
		return visitRecord(ctx, field, raw, func(item *kiwi.Field, data []byte) error {
			switch item.Name {
			case "styleOverrideTable", "characterStyleIDs":
				count, n := binary.Uvarint(data)
				if n < 1 || count != 0 {
					return fmt.Errorf("图层 %s 的变量文字含分段样式", id)
				}
			}
			return nil
		})
	})
}
