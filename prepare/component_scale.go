package prepare

import (
	"maps"

	figcodec "github.com/godeps/gofig/codec"
)

func scaleComponentLayer(layer map[string]any, factor float32, sceneFactor float64) {
	scaleLayoutBindingUnits(layer, factor, false)
	scaleSceneDimensions(layer, sceneFactor, "cornerRadius", "topLeftRadius", "topRightRadius", "bottomLeftRadius", "bottomRightRadius", "strokeWeight")
	scaleDimensions(layer, factor, "width", "height", "itemSpacing", "counterAxisSpacing", "paddingTop", "paddingRight", "paddingBottom", "paddingLeft")
	if pattern, ok := layer["dashPattern"].([]any); ok {
		layer["dashPattern"] = scaleDashPattern(pattern, factor)
	}
	if strokes, ok := layer["strokes"].([]map[string]any); ok {
		scaled := make([]map[string]any, len(strokes))
		for i, stroke := range strokes {
			copy := maps.Clone(stroke)
			scaleSceneDimensions(copy, sceneFactor, "weight")
			if pattern, ok := copy["dashPattern"].([]any); ok {
				copy["dashPattern"] = scaleDashPattern(pattern, factor)
			}
			scaled[i] = copy
		}
		layer["strokes"] = scaled
	}
}

// Text metrics, shadows, and independent stroke widths are scaled in scene space.
func scalePlacedMetrics(layer map[string]any, factor float64) {
	scaleSceneDimensions(layer, factor, "borderTopWeight", "borderRightWeight", "borderBottomWeight", "borderLeftWeight", "derivedTextHeight")
	if lines, ok := layer["derivedTextHeight"].(savedBaselineExtents); ok {
		layer["derivedTextHeight"] = lines.scaled(factor)
	}
	if glyphs, ok := layer["derivedTextGlyphs"].([]map[string]any); ok {
		scaled := make([]map[string]any, len(glyphs))
		for i, glyph := range glyphs {
			scaled[i] = maps.Clone(glyph)
			scaleSceneDimensions(scaled[i], factor, "x", "y", "fontSize", "advance")
		}
		layer["derivedTextGlyphs"] = scaled
	}
	if layout, ok := layer["derivedLayout"].(map[string]any); ok {
		copy := maps.Clone(layout)
		scaleSceneDimensions(copy, factor, "x", "y", "width", "height")
		layer["derivedLayout"] = copy
	}
	scalePlacedTypography(layer, factor)
	if effects, ok := layer["effects"].([]map[string]any); ok {
		scaled := make([]map[string]any, len(effects))
		for i, effect := range effects {
			scaled[i] = scaleComponentEffect(effect, factor)
		}
		layer["effects"] = scaled
	}
	if runs, ok := layer["styleRuns"].([]map[string]any); ok {
		scaled := make([]map[string]any, len(runs))
		for i, run := range runs {
			copy := maps.Clone(run)
			style, _ := copy["style"].(map[string]any)
			style = maps.Clone(style)
			scalePlacedTypography(style, factor)
			copy["style"], scaled[i] = style, copy
		}
		layer["styleRuns"] = scaled
	}
}

// Component placement in the scene graph uses the unrounded product of the
// archived float32 values. Keep that product when this placement becomes a template.
func scaleSceneDimensions(fields map[string]any, factor float64, keys ...string) {
	for _, key := range keys {
		switch value := fields[key].(type) {
		case float32:
			fields[key] = float64(value) * factor
		case float64:
			fields[key] = value * factor
		}
	}
}

func scalePlacedTypography(style map[string]any, factor float64) {
	scaleSceneDimensions(style, factor, "fontSize")
	for _, key := range []string{"lineHeight", "letterSpacing"} {
		switch length := style[key].(type) {
		case map[string]any:
			if length["unit"] == "PIXELS" {
				copy := maps.Clone(length)
				scaleSceneDimensions(copy, factor, "value")
				style[key] = copy
			}
		case savedLineHeight:
			length.Declared *= factor
			length.Value *= factor
			style[key] = length
		case figcodec.TextLength:
			if length.Unit == "PIXELS" {
				style[key] = map[string]any{"unit": length.Unit, "value": float64(length.Value) * factor}
			}
		}
	}
}

// Saved appearance edits are in component coordinates. The SceneGraph consumes
// the original values even when the native layout copy has been rounded to float32.
type placedInstanceLengths struct {
	radius, stroke *float32
	radii          [4]*float32
	factor         float64
}

func instanceLengths(edit figcodec.InstanceEdit, factor float64) placedInstanceLengths {
	return placedInstanceLengths{radius: edit.CornerRadius, stroke: edit.StrokeWeight, radii: edit.CornerRadii, factor: factor}
}

func scaleComponentEdit(edit figcodec.InstanceEdit, factor float32) figcodec.InstanceEdit {
	scale := func(value *float32) *float32 {
		if value == nil {
			return nil
		}
		v := *value * factor
		return &v
	}
	edit.CornerRadius, edit.StrokeWeight = scale(edit.CornerRadius), scale(edit.StrokeWeight)
	for side, value := range edit.CornerRadii {
		edit.CornerRadii[side] = scale(value)
	}
	if edit.Size != nil {
		edit.Size = &[2]float32{edit.Size[0] * factor, edit.Size[1] * factor}
	}
	if edit.Transform != nil {
		value := *edit.Transform
		value[2] *= factor
		value[5] *= factor
		edit.Transform = &value
	}
	for side, value := range edit.BorderWidths {
		edit.BorderWidths[side] = scale(value)
	}
	if len(edit.StackDistances) != 0 {
		edit.StackDistances = maps.Clone(edit.StackDistances)
		for key, value := range edit.StackDistances {
			if key != "stackChildPrimaryGrow" {
				edit.StackDistances[key] = value * factor
			}
		}
	}
	if edit.DashPattern != nil {
		edit.DashPattern = scaleDashPattern(edit.DashPattern, factor)
	}
	if len(edit.Typography) != 0 {
		edit.Typography = maps.Clone(edit.Typography)
		scaleTextStyle(edit.Typography, factor, "units")
	}
	if table, ok := edit.TextData["styleOverrideTable"].([]any); ok {
		scaled := make([]any, len(table))
		for i, value := range table {
			style, _ := value.(map[string]any)
			copy := maps.Clone(style)
			scaleTextStyle(copy, factor, "units")
			scaled[i] = copy
		}
		edit.TextData = maps.Clone(edit.TextData)
		edit.TextData["styleOverrideTable"] = scaled
	}
	return edit
}

func scaleTextStyle(style map[string]any, factor float32, unitKey string) {
	scaleDimensions(style, factor, "fontSize")
	for _, key := range []string{"lineHeight", "letterSpacing"} {
		switch length := style[key].(type) {
		case map[string]any:
			if length[unitKey] == "PIXELS" {
				copy := maps.Clone(length)
				scaleDimensions(copy, factor, "value")
				style[key] = copy
			}
		case savedLineHeight:
			length.Declared *= float64(factor)
			length.Value *= float64(factor)
			style[key] = length
		case figcodec.TextLength:
			if length.Unit == "PIXELS" {
				length.Value *= factor
				style[key] = length
			}
		}
	}
}

func scaleComponentEffect(effect map[string]any, factor float64) map[string]any {
	copy := maps.Clone(effect)
	scaleSceneDimensions(copy, factor, "radius", "spread")
	if offset, ok := copy["offset"].(map[string]any); ok {
		shift := maps.Clone(offset)
		scaleSceneDimensions(shift, factor, "x", "y")
		copy["offset"] = shift
	}
	return copy
}

func scaleComponentEffects(effects []any, factor float32) []any {
	scaled := make([]any, len(effects))
	for i, item := range effects {
		effect, _ := item.(map[string]any)
		scaled[i] = scaleComponentEffect(effect, float64(factor))
	}
	return scaled
}

func scaleDashPattern(pattern []any, factor float32) []any {
	scaled := make([]any, len(pattern))
	for i, value := range pattern {
		if size, ok := value.(float32); ok {
			scaled[i] = size * factor
		} else {
			scaled[i] = value
		}
	}
	return scaled
}

func scaleDimensions(fields map[string]any, factor float32, keys ...string) {
	for _, key := range keys {
		switch value := fields[key].(type) {
		case float32:
			fields[key] = value * factor
		case float64:
			fields[key] = value * float64(factor)
		}
	}
}
