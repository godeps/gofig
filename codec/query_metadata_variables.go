package codec

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"strings"

	"github.com/godeps/gofig/codec/kiwi"
)

// 按场景序列化的字段路径展示绑定，其中颜料和渐变锚点保留列表索引。
var queryVariableFields = map[string]string{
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

// QueryVariableBindings 返回源图层绑定及其在图层当前模式下的值。
func (r *StyleResolver) QueryVariableBindings(ctx context.Context, node Node) (map[string]map[string]any, error) {
	refs, err := r.QueryVariableReferences(ctx, node)
	if err != nil || len(refs) == 0 {
		return nil, err
	}
	resolver, err := r.Variables(ctx, nil)
	if err != nil {
		return nil, err
	}
	scope, err := resolver.Scope(ctx, node.ID)
	if err != nil {
		return nil, err
	}
	result := make(map[string]map[string]any, len(refs))
	for field, ref := range refs {
		if entry := scope.queryVariable(ref); entry != nil {
			result[field] = entry
		}
	}
	return result, nil
}

// QueryVariableReferences 合并插件声明、属性消费表和原生颜料中的绑定，保持场景的覆盖顺序。
func (r *StyleResolver) QueryVariableReferences(ctx context.Context, node Node) (map[string]ResourceRef, error) {
	refs := make(map[string]ResourceRef)
	var hasFill, hasStroke, fillStyle, strokeStyle, hasPluginBindings bool
	err := r.document.VisitFields(ctx, node.ID, func(field *kiwi.Field, raw []byte) error {
		switch field.Name {
		case "fillPaints":
			hasFill = true
		case "strokePaints":
			hasStroke = true
		case "styleIdForFill":
			fillStyle = true
		case "styleIdForStrokeFill":
			strokeStyle = true
		case "pluginData":
			return VisitPluginData(ctx, field, raw, func(entry PluginDataEntry) error {
				if hasPluginBindings || entry.PluginID != "open-pencil" || entry.Key != "boundVariables" {
					return nil
				}
				hasPluginBindings = true
				if len(entry.Value) > 65_536 {
					return kiwi.ErrLimit
				}
				var bindings map[string]any
				if json.Unmarshal([]byte(entry.Value), &bindings) == nil {
					for field, value := range bindings {
						id, ok := value.(string)
						if !ok || id == "" {
							continue
						}
						if guid, err := ParseID(id); err == nil {
							refs[field] = ResourceRef{GUID: &guid}
						} else {
							refs[field] = ResourceRef{Key: id}
						}
					}
				}
				return nil
			})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	bindings, err := r.document.PropertyBindings(ctx, node)
	if err != nil {
		return nil, err
	}
	for field, data := range bindings {
		name, supported := queryVariableFields[field]
		if !supported {
			continue
		}
		switch data["dataType"] {
		case "ALIAS", "EXPRESSION":
			if binding, err := ParsePropertyBinding(field, data); err == nil {
				refs[name] = binding.Reference
			}
		default:
			delete(refs, name)
		}
	}
	for _, list := range []struct {
		name    string
		fields  paintFields
		present bool
		styled  bool
	}{{"fills", fillFields, hasFill, fillStyle}, {"strokes", strokeFields, hasStroke, strokeStyle}} {
		if !list.present && !list.styled {
			continue
		}
		source, field, err := r.paintSource(ctx, node.ID, list.fields)
		if err != nil {
			return nil, err
		}
		if !list.present && source == node.ID && field == list.fields.value {
			continue
		}
		for field := range refs {
			if strings.HasPrefix(field, list.name+"/") && strings.HasSuffix(field, "/color") {
				delete(refs, field)
			}
		}
		paints, err := r.document.paints(ctx, source, field)
		if err != nil {
			return nil, err
		}
		for i, paint := range paints {
			if paint.ColorBinding != nil {
				refs[fmt.Sprintf("%s/%d/color", list.name, i)] = *paint.ColorBinding
			}
			if paint.Gradient != nil {
				for j, stop := range paint.Gradient.Stops {
					if stop.Binding != nil {
						refs[fmt.Sprintf("%s/%d/gradientStops/%d/color", list.name, i, j)] = *stop.Binding
					}
				}
			}
		}
	}
	return refs, nil
}

func (scope *VariableScope) queryVariable(ref ResourceRef) map[string]any {
	index := scope.resolver.index
	variable, found := index.Resolve(ref)
	if !found || variable.Kind != "VARIABLE" {
		id := ref.Key
		if ref.GUID != nil {
			id = ref.GUID.String()
		}
		if id == "" {
			return nil
		}
		return map[string]any{"variableId": id, "variableName": id}
	}
	result := map[string]any{"variableId": variable.ID.String(), "variableName": variable.Name}
	if set, ok := index.Collection(variable); ok && len(set.Modes) != 0 {
		mode := set.Modes[0]
		if id, ok := scope.mode(set.ID); ok {
			for _, candidate := range set.Modes {
				if candidate.ID == id {
					mode = candidate
					break
				}
			}
		}
		result["modeId"], result["modeName"] = mode.ID.String(), mode.Name
	}
	if value, err := scope.Value(variable); err == nil {
		result["resolvedValue"] = value.Value
		if color, ok := value.Value.(Color); ok {
			result["resolvedValue"] = queryColor(color)
		}
	}
	return result
}
