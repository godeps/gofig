package codec

import (
	"cmp"
	"context"

	"github.com/godeps/gofig/codec/kiwi"
)

// QueryEffects 返回场景序列化中的效果，保留隐藏效果和原始顺序。
func (r *StyleResolver) QueryEffects(ctx context.Context, id ID) ([]map[string]any, error) {
	style, err := r.layerStyle(ctx, id, "styleIdForEffect", "EFFECT")
	if err != nil {
		return nil, err
	}
	value, present := style.Fields["effects"]
	if !present {
		err := r.document.VisitFields(ctx, id, func(field *kiwi.Field, raw []byte) error {
			if field.Name != "effects" {
				return nil
			}
			var err error
			value, err = field.DecodeValue(ctx, raw, 65_536)
			return err
		})
		if err != nil {
			return nil, err
		}
	}
	rows, _ := value.([]any)
	if len(rows) > 256 {
		return nil, kiwi.ErrLimit
	}
	effects := make([]map[string]any, 0, len(rows))
	for _, item := range rows {
		row, _ := item.(map[string]any)
		kind, _ := row["type"].(string)
		blend, _ := row["blendMode"].(string)
		color, _ := row["color"].(map[string]any)
		offset, _ := row["offset"].(map[string]any)
		visible := row["visible"] != false
		tint := Color{effectScalar(color, "r", 0), effectScalar(color, "g", 0), effectScalar(color, "b", 0), effectScalar(color, "a", 1)}
		if visible && row["colorVar"] != nil {
			// 复用绘制路径的解析。只读时也可展示原生绘制暂不支持的效果。
			resolved, err := r.ResolveEffects(ctx, id, []any{row}, nil)
			if err == nil && len(resolved) == 1 {
				tint = resolved[0].Color
			}
			if err := ctx.Err(); err != nil {
				return nil, err
			}
		}
		effects = append(effects, map[string]any{
			"type": kind, "color": queryColor(tint), "visible": visible,
			"offset": map[string]float32{"x": effectScalar(offset, "x", 0), "y": effectScalar(offset, "y", 0)},
			"radius": effectScalar(row, "radius", 0), "spread": effectScalar(row, "spread", 0),
			"blendMode": cmp.Or(blend, "NORMAL"), "showShadowBehindNode": row["showShadowBehindNode"] != false,
		})
	}
	return effects, nil
}

// QueryComponentProperties 追加源图层的定义、活动引用及放置的有效赋值。
func (d *Document) QueryComponentProperties(ctx context.Context, node Node, props map[string]any, edits ...InstanceEdit) error {
	if node.Kind == "SYMBOL" || node.ComponentSet {
		rows, err := NewComponentDefinitionResolver(d).Read(ctx, node)
		if err != nil {
			return err
		}
		if definitions := queryComponentDefinitions(rows); len(definitions) != 0 {
			props["componentPropertyDefinitions"] = definitions
		}
	}
	if node.HasPropertyVariables() {
		refs, err := d.componentReferences(ctx, node.ID)
		if err != nil {
			return err
		}
		var result []map[string]string
		for _, ref := range refs {
			var field string
			switch ref.Field {
			case "VISIBLE":
				field = "VISIBLE"
			case "TEXT_DATA":
				field = "TEXT"
			case "OVERRIDDEN_SYMBOL_ID":
				field = "INSTANCE_SWAP"
			case "SLOT_CONTENT_ID":
				field = "SLOT_CONTENT"
			default:
				continue
			}
			result = append(result, map[string]string{"propertyId": ref.ID.String(), "field": field})
		}
		if len(result) != 0 {
			props["componentPropertyReferences"] = result
		}
	}
	if node.Kind == "INSTANCE" {
		rows, err := d.instanceAssignments(ctx, node.ID)
		if err != nil {
			return err
		}
		values := ComponentPropertyAssignments(rows)
		for _, edit := range edits {
			values = mergeComponentAssignments(values, edit.ComponentAssignments, true, nil)
		}
		if len(values) != 0 {
			result := make(map[string]string, len(values))
			for id, value := range values {
				result[id.String()], _ = value.Literal()
			}
			props["componentPropertyAssignments"] = result
		}
	}
	return nil
}

func queryComponentDefinitions(rows []any) []map[string]any {
	definitions := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		definition, _ := row.(map[string]any)
		id, ok := ComponentPropertyID(definition["id"])
		name, _ := definition["name"].(string)
		if !ok || name == "" {
			continue
		}
		kind, _ := definition["type"].(string)
		switch kind {
		case "TEXT", "INSTANCE_SWAP", "SLOT", "BOOLEAN", "VARIANT":
		case "BOOL":
			kind = "BOOLEAN"
		default:
			kind = "VARIANT"
		}
		value, _ := ReadComponentPropertyValue(definition, "initialValue").Literal()
		entry := map[string]any{"id": id.String(), "name": name, "type": kind, "defaultValue": value}
		if description, ok := definition["description"].(string); ok && description != "" {
			entry["description"] = description
		}
		preferred, _ := definition["preferredValues"].(map[string]any)
		switch kind {
		case "VARIANT":
			if options, ok := preferred["stringValues"].([]any); ok {
				entry["variantOptions"] = options
			}
		case "INSTANCE_SWAP", "SLOT":
			if values, ok := preferred["instanceSwapValues"].([]any); ok {
				keys := make([]string, 0, len(values))
				for _, value := range values {
					item, _ := value.(map[string]any)
					if key, ok := item["key"].(string); ok {
						keys = append(keys, key)
					}
				}
				entry["preferredValues"] = keys
			}
			if config, ok := definition["slotPropConfig"].(map[string]any); ok && kind == "SLOT" {
				settings := map[string]any{
					"allowPreferredValuesOnly": config["allowPreferredValuesOnly"] == true,
					"displayEmptyByDefault":    config["displayByDefault"] == true,
					"stretchChildOnInsert":     config["stretchChildOnInsert"] == true,
				}
				for _, key := range []string{"minChildren", "maxChildren"} {
					if value, found := config[key]; found {
						settings[key] = value
					}
				}
				entry["slotSettings"] = settings
			}
		}
		definitions = append(definitions, entry)
	}
	return definitions
}

func queryColor(color Color) map[string]float32 {
	return map[string]float32{"r": color.R, "g": color.G, "b": color.B, "a": color.A}
}
