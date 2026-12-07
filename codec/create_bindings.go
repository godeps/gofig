package codec

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"maps"
	"slices"
)

type createdBindings struct {
	IDs        map[string]string
	properties []any
}

// PrepareLayerBindings 为新图层解析字面量变量 ID 并保存当前模式下的值及原生声明。
func (r *VariableResolver) PrepareLayerBindings(ctx context.Context, spec *LayerSpec, ids map[string]string) error {
	scope, err := r.Scope(ctx, spec.Parent)
	if err != nil {
		return err
	}
	bindings := &createdBindings{IDs: ids}
	for _, path := range slices.Sorted(maps.Keys(ids)) {
		rawID := ids[path]
		id, err := ParseID(rawID)
		resource, found := r.index.Resource(id)
		if err != nil || id.String() != rawID || !found || resource.Kind != "VARIABLE" {
			return fmt.Errorf("Variable %q not found.", rawID)
		}
		if paint, ok := parseCreatedPaintBinding(path); ok {
			if err := scope.prepareCreatedPaintBinding(spec, path, paint, resource); err != nil {
				return err
			}
			continue
		}
		field := createdPropertyField(path)
		if field == "" {
			return fmt.Errorf("Unknown binding field %q.", path)
		}
		data, err := createdPropertyBinding(path, field, resource)
		if err != nil {
			return err
		}
		value, err := scope.createdPropertyValue(field, resource, data)
		if err != nil {
			return fmt.Errorf("Design JSX binding %q: %w", path, err)
		}
		if err := applyCreatedProperty(spec, field, value); err != nil {
			return err
		}
		bindings.properties = append(bindings.properties, map[string]any{"variableField": field, "variableData": data})
	}
	spec.bindings = bindings
	return nil
}

func (bindings *createdBindings) write(fields map[string]any) error {
	if bindings == nil {
		return nil
	}
	value, err := json.Marshal(bindings.IDs)
	if err != nil {
		return err
	}
	plugin, _ := fields["pluginData"].([]any)
	fields["pluginData"] = append(plugin, map[string]any{
		"pluginID": "open-pencil", "key": "boundVariables", "value": string(value),
	})
	if len(bindings.properties) > 0 {
		consumption := map[string]any{"entries": bindings.properties}
		fields["variableConsumptionMap"], fields["parameterConsumptionMap"] = consumption, consumption
	}
	return nil
}

func createdPropertyField(path string) string {
	for field, name := range queryVariableFields {
		if name == path {
			return field
		}
	}
	return ""
}

func createdPropertyBinding(path, field string, variable VariableResource) (map[string]any, error) {
	kind := variable.ValueType
	target := propertyType(field)
	if field == "ROTATION" {
		target = "FLOAT"
	}
	matches := target == kind || field == "VISIBLE" && kind == "STRING" || field == "TEXT_DATA" && kind == "FLOAT"
	if !matches {
		return nil, fmt.Errorf("Cannot bind %s variable to %s field %q.", kind, target, path)
	}
	alias := createdVariableAlias(kind, variable)
	var function string
	args := []any{alias}
	switch {
	case field == "VISIBLE":
		function = "IS_TRUTHY"
	case field == "TEXT_DATA" && kind == "FLOAT":
		function = "STRINGIFY"
	case field == "OPACITY":
		function = "MULTIPLY"
		percent := map[string]any{
			"dataType": "FLOAT", "resolvedDataType": "FLOAT", "value": map[string]any{"floatValue": float32(100)},
		}
		args = []any{percent, alias}
	default:
		return alias, nil
	}
	return map[string]any{"dataType": "EXPRESSION", "resolvedDataType": target, "value": map[string]any{
		"expressionValue": map[string]any{"expressionFunction": function, "expressionArguments": args},
	}}, nil
}

func createdVariableAlias(kind string, resource VariableResource) map[string]any {
	return createdAlias(kind, createdVariableRef(resource))
}

func createdVariableRef(resource VariableResource) ResourceRef {
	if resource.Key == "" {
		return ResourceRef{GUID: new(resource.ID)}
	}
	return ResourceRef{Key: resource.Key, Version: resource.Version}
}

func createdAlias(kind string, ref ResourceRef) map[string]any {
	alias := make(map[string]any, 1)
	if ref.GUID != nil {
		alias["guid"] = encodeID(*ref.GUID)
	} else {
		asset := map[string]any{"key": ref.Key}
		if ref.Version != "" {
			asset["version"] = ref.Version
		}
		alias["assetRef"] = asset
	}
	return map[string]any{"dataType": "ALIAS", "resolvedDataType": kind, "value": map[string]any{"alias": alias}}
}

func (scope *VariableScope) createdPropertyValue(field string, resource VariableResource, data map[string]any) (any, error) {
	if field == "ROTATION" {
		value, err := scope.Value(resource)
		return value.Value, err
	}
	binding, err := ParsePropertyBinding(field, data)
	if err != nil {
		return nil, err
	}
	value, _, err := scope.PropertyValue(field, binding)
	return value, err
}

func applyCreatedProperty(spec *LayerSpec, field string, value any) error {
	number, _ := value.(float32)
	if axis := slices.Index(sizeLimitProperties[:], field); axis >= 0 {
		*spec.Layout.Limits.axes()[axis] = &number
		return nil
	}
	switch field {
	case "WIDTH":
		spec.Bounds.Width = number
	case "HEIGHT":
		spec.Bounds.Height = number
	case "X_POSITION":
		spec.Bounds.X = number
	case "Y_POSITION":
		spec.Bounds.Y = number
	case "ROTATION":
		spec.Visual.Rotation = number
	case "CORNER_RADIUS":
		spec.Radius = number
	case "OPACITY":
		spec.Opacity = new(max(0, min(1, number)))
	case "VISIBLE":
		spec.Visual.Visible = new(value.(bool))
	case "TEXT_DATA":
		if spec.Kind == "TEXT" {
			spec.Text = value.(string)
		}
	case "FONT_FAMILY":
		// TS 保留已加载的字体族，在消费表中记录变量。
	case "FONT_SIZE":
		if spec.Kind == "TEXT" {
			spec.FontSize = number
		}
	case "LINE_HEIGHT", "LETTER_SPACING":
		if spec.Kind == "TEXT" {
			length := TextLength{Value: number, Unit: "PIXELS"}
			if field == "LINE_HEIGHT" {
				spec.Typography.LineHeight = length
			} else {
				spec.Typography.LetterSpacing = length
			}
		}
	case "STROKE_WEIGHT":
		if spec.Visual.Stroke == nil {
			spec.Visual.Stroke = new(LayerStroke)
		}
		spec.Visual.Stroke.Weight = number
	default:
		return applyCreatedLayoutOrEdge(spec, field, number)
	}
	return nil
}

func applyCreatedLayoutOrEdge(spec *LayerSpec, field string, number float32) error {
	if i := slices.Index(cornerVariableFields[:], field); i >= 0 {
		if corners := spec.Visual.IndependentCorners; corners != nil {
			corners[i] = number
		}
		return nil
	}
	if i := slices.Index(strokeSideVariableFields[:], field); i >= 0 {
		if stroke := spec.Visual.Stroke; stroke != nil && stroke.SideWeights != nil {
			stroke.SideWeights[i] = number
		}
		return nil
	}
	if i := slices.Index([]string{"STACK_PADDING_TOP", "STACK_PADDING_RIGHT", "STACK_PADDING_BOTTOM", "STACK_PADDING_LEFT"}, field); i >= 0 {
		if spec.Layout.Stack != nil {
			spec.Layout.Stack.Padding[i] = number
		}
		if spec.Layout.Grid != nil {
			spec.Layout.Grid.Padding[i] = number
		}
		return nil
	}
	switch field {
	case "STACK_SPACING":
		if spec.Layout.Stack != nil {
			spec.Layout.Stack.Gap = number
		}
	case "STACK_COUNTER_SPACING":
		if spec.Layout.Stack != nil {
			spec.Layout.Stack.CrossGap = number
		}
	case "GRID_ROW_GAP":
		if spec.Layout.Grid != nil {
			spec.Layout.Grid.RowGap = number
		}
	case "GRID_COLUMN_GAP":
		if spec.Layout.Grid != nil {
			spec.Layout.Grid.ColumnGap = number
		}
	default:
		return fmt.Errorf("Unsupported FIG binding field %q.", field)
	}
	return nil
}
