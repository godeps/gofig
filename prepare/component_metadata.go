package prepare

import (
	"context"
	"errors"
	"fmt"
	"strings"

	figcodec "github.com/godeps/gofig/codec"
)

func (p *sceneProjection) definitionResolver() *figcodec.ComponentDefinitionResolver {
	if p.componentDefs == nil {
		p.componentDefs = figcodec.NewComponentDefinitionResolver(p.document)
	}
	return p.componentDefs
}

func prepareDefinitionError(err error) error {
	if errors.Is(err, figcodec.ErrComponentDefinition) {
		return fmt.Errorf("%w: %w", ErrUnsupported, err)
	}
	return err
}

func (p *sceneProjection) resolveVariantValues(ctx context.Context, node figcodec.Node, layer map[string]any) error {
	specs, _ := layer["variantPropSpecs"].([]map[string]string)
	if layer["type"] != "COMPONENT" || len(specs) == 0 || !node.HasParent {
		return nil
	}
	parent, found := p.document.Node(node.Parent)
	if !found || parent.Kind != "FRAME" {
		return nil
	}
	defs, err := p.definitionResolver().Read(ctx, parent)
	if err != nil {
		return prepareDefinitionError(err)
	}
	_, placement := p.pageLayer(parent.ID)
	if hasVariantDefinition(defs) || placement.variantSet {
		// 变体选择引用组件集的定义，组件自己的属性属于另一个作用域。
		_, names := componentDefinitions(defs)
		layer["componentPropertyValues"] = variantValuesByDefinition(specs, names)
	}
	return nil
}

func hasVariantDefinition(value any) bool {
	rows, _ := value.([]any)
	return figcodec.IsComponentSet(false, rows)
}

func projectComponentMetadata(layer, fields map[string]any) {
	if len(fields) == 0 {
		if name, _ := layer["name"].(string); strings.Contains(name, "=") {
			layer["componentPropertyValues"] = componentVariantValues(name, nil, nil)
		}
		return
	}
	for _, key := range []string{"componentKey", "sourceLibraryKey", "sharedSymbolVersion", "publishedVersion", "symbolDescription"} {
		if value, ok := fields[key].(string); ok {
			layer[key] = value
		}
	}
	for _, key := range []string{"isPublishable", "isSymbolPublishable"} {
		if value, ok := fields[key].(bool); ok {
			layer[key] = value
		}
	}
	if value, ok := fields["propsAreBubbled"].(bool); ok {
		layer["isExposedInstance"] = value
	}
	for _, pair := range [][2]string{{"publishID", "publishId"}, {"overrideKey", "overrideKey"}} {
		if id, ok := componentGUID(fields[pair[0]]); ok {
			layer[pair[1]] = id.String()
		}
	}
	if links, ok := fields["symbolLinks"].([]any); ok {
		data := make([]map[string]any, 0, len(links))
		for _, value := range links {
			link, _ := value.(map[string]any)
			if uri, ok := link["uri"].(string); ok {
				item := map[string]any{"uri": uri}
				for _, key := range []string{"displayName", "displayText"} {
					if text, ok := link[key].(string); ok {
						item[key] = text
					}
				}
				data = append(data, item)
			}
		}
		layer["symbolLinks"] = data
	}
	definitions, names := componentDefinitions(fields["componentPropDefs"])
	if layer["type"] != "INSTANCE" && len(definitions) != 0 {
		layer["componentPropertyDefinitions"] = definitions
	}
	projectedVariants := variantSpecs(fields["variantPropSpecs"])
	if len(projectedVariants) != 0 {
		layer["variantPropSpecs"] = projectedVariants
	}
	if values := componentVariantValues(layer["name"], projectedVariants, names); len(values) != 0 {
		layer["componentPropertyValues"] = values
	}
	if refs := componentReferences(fields["componentPropRefs"]); len(refs) != 0 {
		layer["componentPropertyReferences"] = refs
	}
	if assignments := componentAssignments(fields["componentPropAssignments"]); len(assignments) != 0 {
		layer["componentPropertyAssignments"] = assignments
	}
}

func componentGUID(value any) (figcodec.ID, bool) {
	return figcodec.ComponentPropertyID(value)
}

func componentDefinitions(value any) ([]map[string]any, map[string]string) {
	raw, _ := value.([]any)
	definitions := make([]map[string]any, 0, len(raw))
	names := make(map[string]string, len(raw))
	for _, item := range raw {
		def, _ := item.(map[string]any)
		id, valid := componentGUID(def["id"])
		name, _ := def["name"].(string)
		if !valid || name == "" {
			continue
		}
		var kind string
		switch def["type"] {
		case "TEXT", "INSTANCE_SWAP", "SLOT":
			kind, _ = def["type"].(string)
		case "BOOL", "BOOLEAN":
			kind = "BOOLEAN"
		default:
			kind = "VARIANT"
		}
		text, _ := figcodec.ReadComponentPropertyValue(def, "initialValue").Literal()
		entry := map[string]any{"id": id.String(), "name": name, "type": kind, "defaultValue": text}
		preferred, _ := def["preferredValues"].(map[string]any)
		if values, ok := preferred["stringValues"].([]any); ok && kind == "VARIANT" {
			entry["variantOptions"] = values
		}
		if values, ok := preferred["instanceSwapValues"].([]any); ok && (kind == "INSTANCE_SWAP" || kind == "SLOT") {
			keys := make([]string, 0, len(values))
			for _, value := range values {
				item, _ := value.(map[string]any)
				if key, ok := item["key"].(string); ok {
					keys = append(keys, key)
				}
			}
			entry["preferredValues"] = keys
		}
		if description, ok := def["description"].(string); ok && description != "" {
			entry["description"] = description
		}
		if config, ok := def["slotPropConfig"].(map[string]any); ok && kind == "SLOT" {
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
		names[id.String()] = name
		definitions = append(definitions, entry)
	}
	return definitions, names
}

func variantSpecs(value any) []map[string]string {
	raw, _ := value.([]any)
	specs := make([]map[string]string, 0, len(raw))
	for _, item := range raw {
		spec, _ := item.(map[string]any)
		if id, ok := componentGUID(spec["propDefId"]); ok {
			value, _ := spec["value"].(string)
			specs = append(specs, map[string]string{"propDefId": id.String(), "value": value})
		}
	}
	return specs
}

func componentVariantValues(name any, specs []map[string]string, names map[string]string) map[string]string {
	if len(specs) != 0 && len(names) != 0 {
		return variantValuesByDefinition(specs, names)
	}
	values := make(map[string]string)
	text, _ := name.(string)
	if strings.Contains(text, "=") {
		for part := range strings.SplitSeq(text, ",") {
			if key, value, found := strings.Cut(part, "="); found {
				values[strings.TrimSpace(key)] = strings.TrimSpace(value)
			}
		}
	}
	return values
}

func variantValuesByDefinition(specs []map[string]string, names map[string]string) map[string]string {
	values := make(map[string]string, len(specs))
	for _, spec := range specs {
		id := spec["propDefId"]
		key := names[id]
		if key == "" {
			key = id
		}
		values[key] = spec["value"]
	}
	return values
}

func componentReferences(value any) []map[string]string {
	raw, _ := value.([]any)
	refs := make([]map[string]string, 0, len(raw))
	for _, item := range raw {
		ref, _ := item.(map[string]any)
		id, ok := componentGUID(ref["defID"])
		if !ok || ref["isDeleted"] == true {
			continue
		}
		var field string
		switch ref["componentPropNodeField"] {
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
		refs = append(refs, map[string]string{"propertyId": id.String(), "field": field})
	}
	return refs
}

func componentAssignments(value any) map[string]string {
	raw, _ := value.([]any)
	assignments := make(map[string]string, len(raw))
	for id, value := range figcodec.ComponentPropertyAssignments(raw) {
		text, _ := value.Literal()
		assignments[id.String()] = text
	}
	return assignments
}
