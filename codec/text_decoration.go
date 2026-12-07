package codec

import (
	"fmt"
	"maps"
	"slices"
)

// DecorationAppearance describes the additional FIG attributes shared by a text
// layer, referenced text style and character overrides. Its zero value uses the
// font's metrics, skips descenders and inherits the foreground.
type DecorationAppearance struct {
	Style                string
	Continuous, HasColor bool
	Color                Color
	Thickness, Offset    TextLength
	Unsupported          bool
}

func decorationField(field string) bool {
	switch field {
	case "textDecorationStyle", "textDecorationSkipInk", "textDecorationFillPaints", "textDecorationThickness", "textUnderlineOffset":
		return true
	}
	return false
}

func (a *DecorationAppearance) apply(field string, value any) bool {
	switch field {
	case "textDecorationStyle":
		v, ok := value.(string)
		if !ok || v != "SOLID" && v != "WAVY" && v != "DOTTED" {
			return false
		}
		a.Style = v
	case "textDecorationSkipInk":
		v, ok := value.(bool)
		if !ok {
			return false
		}
		a.Continuous = !v
	case "textDecorationThickness", "textUnderlineOffset":
		v, ok := value.(map[string]any)
		unit, _ := v["units"].(string)
		n, valid := v["value"].(float32)
		if !ok || !valid || !finite(n) || unit != "PIXELS" && !(unit == "RAW" && n == 0) || field == "textDecorationThickness" && n < 0 {
			return false
		}
		l := TextLength{}
		if unit == "PIXELS" {
			l = TextLength{Unit: unit, Value: n}
		}
		if field == "textDecorationThickness" {
			a.Thickness = l
		} else {
			a.Offset = l
		}
	case "textDecorationFillPaints":
		paints, ok := value.([]any)
		if !ok || len(paints) > 64 {
			return false
		}
		a.HasColor = false
		for _, raw := range paints {
			p, ok := raw.(map[string]any)
			if !ok {
				return false
			}
			if p["visible"] == false {
				continue
			}
			if p["type"] != "SOLID" || p["blendMode"] != nil && p["blendMode"] != "NORMAL" || p["colorVar"] != nil || p["opacityVar"] != nil || p["componentPropAssignments"] != nil || p["variableConsumptionMap"] != nil || p["colorSpace"] != nil && p["colorSpace"] != "SRGB" {
				return false
			}
			c, _ := p["color"].(map[string]any)
			r, rOK := c["r"].(float32)
			g, gOK := c["g"].(float32)
			b, bOK := c["b"].(float32)
			alpha, alphaOK := c["a"].(float32)
			if !alphaOK {
				alpha = 1
			}
			col := Color{r, g, b, alpha}
			if !rOK || !gOK || !bOK || !validColor(col) {
				return false
			}
			if opacity, ok := p["opacity"].(float32); ok {
				if !finite(opacity) || opacity < 0 || opacity > 1 {
					return false
				}
				col.A *= opacity
			}
			// The editor uses the first visible solid decoration fill.
			if !a.HasColor {
				a.HasColor, a.Color = true, col
			}
		}
	}
	return true
}

func (a *DecorationAppearance) applyFields(fields map[string]any) {
	for k, v := range fields {
		if decorationField(k) && !a.apply(k, v) {
			a.Unsupported = true
		}
	}
}

// CheckNativeDecorationFields validates the drawing inputs supplied by one FIG record.
func CheckNativeDecorationFields(fields map[string]any) error {
	var a DecorationAppearance
	for _, k := range slices.Sorted(maps.Keys(fields)) {
		if decorationField(k) && !a.apply(k, fields[k]) {
			return fmt.Errorf("unsupported text decoration %s", k)
		}
	}
	return nil
}
