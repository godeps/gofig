package prepare

import (
	"context"
	"fmt"
	"iter"
	"maps"
	"math"
	"slices"
	"strings"

	figcodec "github.com/godeps/gofig/codec"
)

type preparedVariables struct {
	variables   []preparedEntry
	collections []preparedEntry
	active      []preparedEntry
	index       *figcodec.VariableIndex
}

func formatVariableModes(modes map[figcodec.ID]figcodec.ID) map[string]string {
	formatted := make(map[string]string, len(modes))
	for set, mode := range modes {
		formatted[set.String()] = mode.String()
	}
	return formatted
}

// 颜料颜色及各渐变锚点独立绑定，位置使用浏览器场景的字段路径。
func paintColorReferences(category string, index int, paint figcodec.Paint) iter.Seq2[string, figcodec.ResourceRef] {
	return func(yield func(string, figcodec.ResourceRef) bool) {
		if paint.ColorBinding != nil && !yield(fmt.Sprintf("%s/%d/color", category, index), *paint.ColorBinding) {
			return
		}
		if paint.Gradient == nil || !paint.StopBindings {
			return
		}
		for i, stop := range paint.Gradient.Stops {
			if stop.Binding != nil && !yield(fmt.Sprintf("%s/%d/gradientStops/%d/color", category, index, i), *stop.Binding) {
				return
			}
		}
	}
}

func (p *sceneProjection) resolvePaints(ctx context.Context, node figcodec.ID, fills, strokes []figcodec.Paint) (map[string]string, error) {
	var scope *figcodec.VariableScope
	var bindings map[string]string
	for _, category := range []struct {
		name   string
		paints []figcodec.Paint
	}{{"fills", fills}, {"strokes", strokes}} {
		for i, paint := range category.paints {
			if !paint.Bound {
				continue
			}
			for key, ref := range paintColorReferences(category.name, i, paint) {
				resource, found := p.values.index.Resolve(ref)
				var id figcodec.ID
				if found {
					id = resource.ID
				} else if ref.GUID != nil {
					id = *ref.GUID
				} else {
					continue
				}
				if bindings == nil {
					bindings = make(map[string]string)
				}
				bindings[key] = id.String()
			}
			if paint.ColorBinding != nil && !paint.OtherBinding {
				if _, exists := p.values.index.Resolve(*paint.ColorBinding); !exists {
					paint.Bound = false
					category.paints[i] = paint
					if p.nativeBlock == "" {
						p.nativeBlock = "未随稿件保存的颜色变量"
					}
					continue
				}
			}
			if paint.StopBindings && !paint.OtherBinding && paint.ColorBinding == nil && paint.Gradient != nil {
				// 缺失变量的锚点沿用自己的缓存，其他锚点仍按当前模式求值。
				var stops []figcodec.ColorStop
				for j, stop := range paint.Gradient.Stops {
					if stop.Binding == nil {
						continue
					}
					if _, found := p.values.index.Resolve(*stop.Binding); found {
						continue
					}
					if stops == nil {
						stops = slices.Clone(paint.Gradient.Stops)
					}
					stops[j].Binding = nil
					if p.nativeBlock == "" {
						p.nativeBlock = "未随稿件保存的渐变颜色变量"
					}
				}
				if stops != nil {
					gradient := *paint.Gradient
					gradient.Stops = stops
					paint.Gradient = &gradient
				}
			}
			if scope == nil {
				resolver, err := p.styles.Variables(ctx, p.values.index)
				if err != nil {
					return nil, err
				}
				scope, err = resolver.Scope(ctx, node)
				if err != nil {
					return nil, err
				}
			}
			resolved, _, err := scope.ResolvePaintColor(paint)
			if err != nil {
				return nil, fmt.Errorf("%w: %v", ErrUnsupported, err)
			}
			category.paints[i] = resolved
		}
	}
	return bindings, nil
}

// mergePluginBindings 补录只出现在插件中的场景绑定，不覆盖已解析的原生声明。
func (p *sceneProjection) mergePluginBindings(ctx context.Context, node figcodec.Node, bindings map[string]string) (map[string]string, error) {
	refs, err := p.styles.QueryVariableReferences(ctx, node)
	if err != nil {
		return nil, err
	}
	// 发布版会将绑定同时写进插件和原生字段；原生声明已按当前模式求值。
	// 未随稿附带的插件引用仍是可查询的属性，且不会产生变量值。
	for field, ref := range refs {
		if _, ok := bindings[field]; ok {
			continue
		}
		id := ref.Key
		if ref.GUID != nil {
			id = ref.GUID.String()
		}
		if variable, found := p.values.index.Resolve(ref); found {
			id = variable.ID.String()
			if p.nativeBlock == "" {
				p.nativeBlock = fmt.Sprintf("图层 %s 的插件变量 %q 缺少原生字段声明", node.ID, field)
			}
		}
		if bindings == nil {
			bindings = make(map[string]string)
		}
		bindings[field] = id
	}
	return bindings, nil
}

func (p *sceneProjection) resolveOccurrencePaintBindings(ctx context.Context, source figcodec.ID, layer map[string]any) error {
	bindings, _ := layer["boundVariables"].(map[string]string)
	if len(bindings) == 0 {
		return nil
	}
	var modes map[figcodec.ID]figcodec.ID
	colorFor := func(key string) (figcodec.Color, bool, error) {
		raw, exists := bindings[key]
		if !exists {
			return figcodec.Color{}, false, nil
		}
		id, err := figcodec.ParseID(raw)
		if err != nil {
			return figcodec.Color{}, false, nil
		}
		variable, found := p.values.index.Resource(id)
		if !found || variable.ValueType != "COLOR" {
			return figcodec.Color{}, false, nil
		}
		if modes == nil {
			modes, err = p.layoutBindingModes(ctx, source, layer, true)
			if err != nil {
				return figcodec.Color{}, false, err
			}
		}
		value, err := p.values.index.Value(variable, modes)
		color, ok := value.Value.(figcodec.Color)
		return color, ok && err == nil, nil
	}
	for _, field := range []string{"fills", "strokes"} {
		paints, _ := layer[field].([]map[string]any)
		if len(paints) == 0 {
			prefix := field + "/"
			for key := range bindings {
				if strings.HasPrefix(key, prefix) {
					bindings = maps.Clone(bindings)
					maps.DeleteFunc(bindings, func(key, _ string) bool { return strings.HasPrefix(key, prefix) })
					layer["boundVariables"] = bindings
					break
				}
			}
			continue
		}
		var resolved []map[string]any
		for i, paint := range paints {
			prefix := fmt.Sprintf("%s/%d/", field, i)
			color, found, err := colorFor(prefix + "color")
			if err != nil {
				return err
			}
			var copy map[string]any
			if found {
				copy = maps.Clone(paint)
				copy["opacity"], color.A = float64(color.A), 1
				copy["color"] = projectPaintColor(color)
			}
			stops, _ := paint["gradientStops"].([]map[string]any)
			var updated []map[string]any
			for j, stop := range stops {
				color, found, err := colorFor(fmt.Sprintf("%sgradientStops/%d/color", prefix, j))
				if err != nil {
					return err
				}
				if !found {
					continue
				}
				if updated == nil {
					updated = slices.Clone(stops)
				}
				updated[j] = maps.Clone(stop)
				updated[j]["color"] = map[string]float32{"r": color.R, "g": color.G, "b": color.B, "a": color.A}
			}
			if updated != nil {
				if copy == nil {
					copy = maps.Clone(paint)
				}
				copy["gradientStops"] = updated
			}
			if copy != nil {
				if resolved == nil {
					resolved = slices.Clone(paints)
				}
				resolved[i] = copy
			}
		}
		if resolved != nil {
			layer[field] = resolved
		}
	}
	return nil
}

func projectVariables(ctx context.Context, document *figcodec.Document) (*preparedVariables, error) {
	source, err := document.VariableResources(ctx)
	if err != nil {
		return nil, err
	}
	index, err := figcodec.IndexVariables(source)
	if err != nil {
		return nil, err
	}
	result := &preparedVariables{
		index:     index,
		variables: make([]preparedEntry, 0), collections: make([]preparedEntry, 0), active: make([]preparedEntry, 0),
	}
	collections := make(map[figcodec.ID]map[string]any)
	for _, item := range source {
		if item.UnsupportedKey != "" {
			return nil, fmt.Errorf("%w: 变量 %s 字段 %q", ErrUnsupported, item.ID, item.UnsupportedKey)
		}
		for _, entry := range item.Plugins {
			if entry.PluginID == "open-pencil" {
				return nil, fmt.Errorf("%w: 变量资源带有插件属性 %q", ErrUnsupported, entry.Key)
			}
		}
		if item.Kind != "VARIABLE_SET" {
			continue
		}
		collection, active, err := projectCollection(item)
		if err != nil {
			return nil, err
		}
		collections[item.ID] = collection
		result.collections = append(result.collections, preparedEntry{item.ID.String(), collection})
		result.active = append(result.active, preparedEntry{item.ID.String(), active})
	}
	for _, item := range source {
		if item.Kind != "VARIABLE" {
			continue
		}
		definition, found := index.Collection(item)
		collection := collections[definition.ID]
		if !found || collection == nil {
			return nil, fmt.Errorf("%w: 变量 %s 缺少集合", ErrUnsupported, item.ID)
		}
		layer, err := result.projectValue(item, definition)
		if err != nil {
			return nil, err
		}
		ids, _ := collection["variableIds"].([]string)
		collection["variableIds"] = append(ids, item.ID.String())
		result.variables = append(result.variables, preparedEntry{item.ID.String(), layer})
	}
	return result, nil
}

func projectCollection(item figcodec.VariableResource) (map[string]any, string, error) {
	if len(item.Modes) == 0 || item.ExtendedModes {
		return nil, "", fmt.Errorf("%w: 变量集合 %s 的模式或继承", ErrUnsupported, item.ID)
	}
	modes := make([]map[string]string, 0, len(item.Modes))
	for _, mode := range item.Modes {
		entry := map[string]string{"modeId": mode.ID.String(), "name": mode.Name}
		if mode.Position != "" {
			entry["sortPosition"] = mode.Position
		}
		modes = append(modes, entry)
	}
	active := item.Modes[0].ID.String()
	set := map[string]any{
		"id": item.ID.String(), "name": item.Name, "defaultModeId": active, "modes": modes,
		"variableIds": []string{},
	}
	projectResourceMetadata(set, item)
	return set, active, nil
}

func (p *preparedVariables) projectValue(item, collection figcodec.VariableResource) (map[string]any, error) {
	if !slices.Contains([]string{"COLOR", "BOOLEAN", "STRING", "FLOAT"}, item.ValueType) || len(item.Values) == 0 {
		return nil, fmt.Errorf("%w: 变量 %s 的类型或模式值", ErrUnsupported, item.ID)
	}
	values := make(map[string]any, len(item.Values))
	for id, value := range item.Values {
		if !slices.ContainsFunc(collection.Modes, func(mode figcodec.VariableMode) bool { return mode.ID == id }) {
			return nil, fmt.Errorf("%w: 变量 %s 的模式引用无效", ErrUnsupported, item.ID)
		}
		if value.Type == "ALIAS" && value.Alias != nil {
			target, ok := p.index.Resolve(*value.Alias)
			if !ok || target.ValueType != item.ValueType {
				return nil, fmt.Errorf("%w: 变量 %s 的别名引用无效", ErrUnsupported, item.ID)
			}
			values[id.String()] = map[string]string{"aliasId": target.ID.String()}
			continue
		}
		if value.Type != item.ValueType || value.Value == nil {
			return nil, fmt.Errorf("%w: 变量 %s 含表达式或异类模式值", ErrUnsupported, item.ID)
		}
		encoded, ok := projectLiteralValue(value)
		if !ok {
			return nil, fmt.Errorf("%w: 变量 %s 的字面量类型不符", ErrUnsupported, item.ID)
		}
		values[id.String()] = encoded
	}
	layer := map[string]any{
		"id": item.ID.String(), "name": item.Name, "type": item.ValueType, "collectionId": collection.ID.String(),
		"valuesByMode": values, "description": item.Description, "hiddenFromPublishing": !item.Published,
	}
	if len(item.Scopes) != 0 {
		layer["scopes"] = item.Scopes
	}
	if len(item.CodeSyntax) != 0 {
		layer["codeSyntax"] = item.CodeSyntax
	}
	projectResourceMetadata(layer, item)
	return layer, nil
}

func projectLiteralValue(value figcodec.VariableValue) (any, bool) {
	switch value.Type {
	case "COLOR":
		color, ok := value.Value.(figcodec.Color)
		return map[string]float32{"r": color.R, "g": color.G, "b": color.B, "a": color.A}, ok
	case "BOOLEAN":
		flag, ok := value.Value.(bool)
		return flag, ok
	case "FLOAT":
		number, ok := value.Value.(float32)
		return number, ok && !math.IsNaN(float64(number)) && !math.IsInf(float64(number), 0)
	case "STRING":
		text, ok := value.Value.(string)
		return text, ok
	default:
		return nil, false
	}
}

func projectResourceMetadata(value map[string]any, resource figcodec.VariableResource) {
	if resource.Key != "" {
		value["key"] = resource.Key
	}
	if resource.Version != "" {
		value["version"] = resource.Version
	}
	if len(resource.Plugins) != 0 {
		value["pluginData"] = resource.Plugins
	}
}
