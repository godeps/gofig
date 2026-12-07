package canvas

import (
	"strconv"
	"strings"

	figcodec "github.com/godeps/gofig/codec"
)

func (e *nativeJSXExport) spanProps(text nativeJSXText, fields map[string]any, shared figcodec.TextRunStyle) map[string]any {
	props := make(map[string]any)
	base := text.node
	baseWeight, baseItalic := figcodec.RecordedFontFace(base.FontFamily, base.FontStyle, text.derived)
	family, weight, italic := base.FontFamily, baseWeight, baseItalic
	if shared.Weight != 0 {
		family, weight, italic = shared.Node.FontFamily, shared.Weight, shared.Italic
		if fields["styleIdForText"] != nil {
			props["size"] = shared.Node.FontSize
			e.addSpanLength(props, "lineHeight", shared.Node.LineHeight)
			e.addSpanLength(props, "letterSpacing", shared.Node.LetterSpacing)
			props["textCase"] = strings.ToLower(shared.Node.TextFormat.Case)
			props["textDecoration"] = strings.ToLower(shared.Node.TextFormat.Decoration)
		}
	} else if font, ok := fields["fontName"].(map[string]any); ok {
		family, _ = font["family"].(string)
		name, _ := font["style"].(string)
		weight, italic = figcodec.RecordedFontFace(family, name, text.derived)
	}
	if fields["semanticWeight"] == "BOLD" {
		weight = 700
	} else if fields["semanticWeight"] == "NORMAL" {
		weight = 400
	}
	if value, ok := fields["semanticItalic"].(string); ok {
		italic = value == "ITALIC"
	}
	if family != "" && family != base.FontFamily {
		props["font"] = family
	}
	if weight != baseWeight {
		props["weight"] = weight
	}
	if italic != baseItalic {
		props["italic"] = italic
	}
	if size, ok := fields["fontSize"].(float32); ok {
		props["size"] = size * text.scale
	}
	for _, name := range [...]string{"textCase", "textDecoration", "textDecorationStyle"} {
		if value, ok := fields[name].(string); ok && value != "" {
			props[name] = strings.ToLower(value)
		}
	}
	if skipInk, ok := fields["textDecorationSkipInk"].(bool); ok {
		props["textDecorationSkipInk"] = skipInk
	}
	for _, name := range [...]string{"lineHeight", "letterSpacing", "textDecorationThickness", "textUnderlineOffset"} {
		if value, ok := fields[name].(map[string]any); ok {
			length := nativeJSXTextLength(value, name == "lineHeight", text.scale)
			if name == "textDecorationThickness" || name == "textUnderlineOffset" {
				if length.Unit != "PIXELS" {
					props[name] = "auto"
					continue
				}
			}
			e.addSpanLength(props, name, length)
		}
	}
	features := figcodec.FontFeaturesFromFields(fields)
	if len(features) == 0 && fields["styleIdForText"] != nil {
		features = shared.Node.FontFeatures
	}
	if len(features) != 0 {
		values := make(map[string]bool, len(features))
		for _, feature := range features {
			values[strings.ToLower(feature.Tag)] = feature.Enabled
		}
		props["fontFeatures"] = values
	}
	if raw, ok := fields["fontVariations"].([]any); ok {
		if axes := figcodec.ReadFontAxes(raw); len(axes) != 0 {
			props["fontVariations"] = jsxFontAxes(axes)
		}
	} else if fields["styleIdForText"] != nil && len(shared.Node.FontAxes) != 0 {
		props["fontVariations"] = jsxFontAxes(shared.Node.FontAxes)
	}
	return props
}

func (e *nativeJSXExport) addSpanLength(props map[string]any, name string, length figcodec.TextLength) {
	switch length.Unit {
	case "PIXELS":
		props[name] = length.Value
	case "PERCENT":
		props[name] = strconv.FormatFloat(float64(length.Value), 'g', -1, 32) + "%"
	default:
		if name == "lineHeight" {
			props[name] = "auto"
		}
	}
}

func (e *nativeJSXExport) spanPaints(props map[string]any, property string, paints []figcodec.Paint, id figcodec.ID, placed *nativeJSXOccurrence) error {
	paints, err := e.resolvePaintValues(id, paints, placed)
	if err != nil {
		return err
	}
	values := make([]map[string]any, 0, len(paints))
	for _, paint := range paints {
		value, err := nativeJSXFill(paint)
		if err != nil {
			return err
		}
		values = append(values, value)
	}
	switch {
	case property == "fills":
		props[property] = values
	case len(values) == 0:
		props[property] = "currentColor"
	default:
		props[property] = values[0]
		if len(values) > 1 {
			e.warn("Rich text JSX can reapply one decoration paint per span.")
		}
	}
	return nil
}
