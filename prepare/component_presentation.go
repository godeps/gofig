package prepare

import (
	"maps"
	"math"
	"slices"

	figcodec "github.com/godeps/gofig/codec"
)

func checkDerivedPresentation(layer map[string]any, node figcodec.Node, override, derived figcodec.InstanceEdit) error {
	if len(derived.CachedPresentation) == 0 && len(derived.Presentation) == 0 {
		return nil
	}
	readNumber := func(key string, current float32) float32 {
		switch value := layer[key].(type) {
		case float32:
			return value
		case float64:
			return float32(value)
		default:
			return current
		}
	}
	node.StrokeWeight = readNumber("strokeWeight", node.StrokeWeight)
	node.Radius = readNumber("cornerRadius", node.Radius)
	node.CornerSmoothing = readNumber("cornerSmoothing", node.CornerSmoothing)
	if independent, ok := layer["independentCorners"].(bool); ok {
		node.IndependentCorners = independent
	}
	for i, field := range sceneCorners {
		if layer[field] != nil {
			node.CornerRadii[i], node.CornerRadiiSet[i] = readNumber(field, node.Radius), true
		}
	}
	if mode, ok := layer["layoutMode"].(string); ok {
		node.Stack.Direction = mode
	}
	node.Stack.Gap = readNumber("itemSpacing", node.Stack.Gap)
	node.Stack.CrossGap = readNumber("counterAxisSpacing", node.Stack.CrossGap)
	node.LayoutGrow = readNumber("layoutGrow", node.LayoutGrow)
	for i, field := range [...]string{"paddingTop", "paddingRight", "paddingBottom", "paddingLeft"} {
		node.Stack.Padding[i] = readNumber(field, node.Stack.Padding[i])
	}
	var stroke figcodec.StrokeShape
	if layer["strokeGeometry"] != nil {
		stroke.Outlines = derived.StrokeGeometry
	}
	if independent, ok := layer["independentStrokeWeights"].(bool); ok {
		node.IndependentStrokeWeights = independent
	}
	if node.IndependentStrokeWeights {
		stroke.Sides = new([4]float32)
		for i, field := range [...]string{"borderTopWeight", "borderRightWeight", "borderBottomWeight", "borderLeftWeight"} {
			stroke.Sides[i] = readNumber(field, 0)
		}
	}
	if layer["strokeMiterLimit"] != nil {
		value := readNumber("strokeMiterLimit", 0)
		stroke.MiterLimit = &value
	}
	if pattern, ok := layer["dashPattern"].([]any); ok {
		for _, value := range pattern {
			if size, ok := value.(float32); ok {
				stroke.Dashes = append(stroke.Dashes, size)
			}
		}
	}
	return derived.CheckDerivedPresentation(node, override, 1, occurrenceHasPaint(layer["strokes"]), &stroke)
}

func (p *sceneProjection) projectInstancePresentation(layer map[string]any, node figcodec.Node, fields map[string]any, scale float32) []preparedEntry {
	if len(fields) == 0 {
		return nil
	}
	var claims []preparedEntry
	set := func(key string, value any) {
		layer[key] = value
		claims = append(claims, preparedEntry{key, value})
	}
	setLimit := func(key string, axis *float32) {
		if axis == nil {
			set(key, nil)
			return
		}
		set(key, *axis)
	}
	clearLimitBindings := func(keys ...string) {
		bindings, _ := layer["boundVariables"].(map[string]string)
		scales, _ := layer["variableBindingScales"].(map[string]float64)
		copied := false
		for _, key := range keys {
			if _, inherited := bindings[key]; !inherited {
				continue
			}
			if !copied {
				bindings, scales = maps.Clone(bindings), maps.Clone(scales)
				copied = true
			}
			delete(bindings, key)
			delete(scales, key)
			claims = append(claims, preparedEntry{"boundVariables/" + key, nil})
		}
		if copied {
			layer["boundVariables"], layer["variableBindingScales"] = bindings, scales
			claims = append(claims, preparedEntry{"boundVariables", true})
		}
	}
	var limits figcodec.SizeLimits
	var sizeErr error
	if p.nativeOnly {
		limits, sizeErr = (figcodec.InstanceEdit{Presentation: fields}).ApplySizeLimits(node.SizeLimits, scale)
		if sizeErr != nil && p.nativeBlock == "" {
			p.nativeBlock = sizeErr.Error()
		}
	}
	for _, key := range slices.Sorted(maps.Keys(fields)) {
		value := fields[key]
		switch key {
		case "gridColumnGap", "gridRowGap", "gridColumnsSizing", "gridRowsSizing":
			mode := node.Stack.Direction
			if projected, ok := layer["layoutMode"].(string); ok {
				mode = projected
			}
			if !figcodec.IsInactiveGridSetting(mode, key, value) && p.nativeBlock == "" {
				p.nativeBlock = "实例的网格轨道覆盖 " + key
			}
		case "minSize", "maxSize", "targetAspectRatio":
			// 尺寸限制及宽高比由实例布局语义处理。
		case "maxLines":
			// 活跃的限制在投影前按实际放置验证。
		default:
			if !figcodec.SupportsOccurrenceSourceField(node.Kind, key, value) && p.nativeBlock == "" {
				p.nativeBlock = "实例的布局和展示属性覆盖 " + key
			}
		}
		switch key {
		case "autoRename", "layoutGrids":
			// The placed value and its claim belong here. The original declaration
			// is archived on its owner's symbolData, including an empty guide list.
			set(key, value)
		case "stackReverseZIndex":
			set("itemReverseZIndex", value == true)
		case "minSize", "maxSize":
			maximum := key == "maxSize"
			if !p.nativeOnly {
				// 审阅器保留原稿单位。原生布局按放置比例应用限制。
				set(key[:3]+"Width", optionalSizeAxis(value, "x", maximum))
				set(key[:3]+"Height", optionalSizeAxis(value, "y", maximum))
			} else if sizeErr == nil {
				if maximum {
					setLimit("maxWidth", limits.MaxWidth)
					setLimit("maxHeight", limits.MaxHeight)
				} else {
					setLimit("minWidth", limits.MinWidth)
					setLimit("minHeight", limits.MinHeight)
				}
				clearLimitBindings(key[:3]+"Width", key[:3]+"Height")
			}
		case "targetAspectRatio":
			if ratio := projectedSize(value); ratio != nil {
				set(key, ratio)
			} else {
				set(key, nil)
			}
		case "maxLines", "listSpacing", "paragraphSpacing", "paragraphIndent":
			if node.Kind == "TEXT" {
				set(key, value)
			}
		}
	}
	return claims
}

func optionalSizeAxis(raw any, name string, allowZero bool) any {
	optional, _ := raw.(map[string]any)
	size, _ := optional["value"].(map[string]any)
	if value, exists := size[name].(float32); exists && !math.IsInf(float64(value), 0) && (value > 0 || allowZero && value == 0) {
		return value
	}
	return nil
}

func projectedSizeLimits(layer map[string]any) figcodec.SizeLimits {
	axis := func(key string) *float32 {
		switch value := layer[key].(type) {
		case float32:
			return &value
		case float64:
			return new(float32(value))
		default:
			return nil
		}
	}
	return figcodec.SizeLimits{
		MinWidth: axis("minWidth"), MinHeight: axis("minHeight"), MaxWidth: axis("maxWidth"), MaxHeight: axis("maxHeight"),
	}
}

func projectSizeLimits(layer map[string]any, limits figcodec.SizeLimits) {
	for key, axis := range map[string]*float32{
		"minWidth": limits.MinWidth, "minHeight": limits.MinHeight,
		"maxWidth": limits.MaxWidth, "maxHeight": limits.MaxHeight,
	} {
		if axis == nil {
			delete(layer, key)
		} else {
			layer[key] = *axis
		}
	}
}
