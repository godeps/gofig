package prepare

import (
	"context"
	"fmt"
	"maps"
	"slices"

	figcodec "github.com/godeps/gofig/codec"
)

func textStyleTable(data map[string]any) map[uint32]map[string]any {
	return figcodec.TextStyleTable(data)
}

func (p *sceneProjection) projectTextRuns(ctx context.Context, node figcodec.Node, fields, data, derived map[string]any,
	table map[uint32]map[string]any) ([]map[string]any, error) {
	ids, _ := data["characterStyleIDs"].([]any)
	link := textHyperlink(fields["hyperlink"])
	if len(ids) == 0 && link == nil {
		return nil, nil
	}
	styles := make(map[uint32]map[string]any, len(table)+1)
	for _, id := range slices.Sorted(maps.Keys(table)) {
		style, err := p.textRunStyle(ctx, node.ID, table[id], derived)
		if err != nil {
			return nil, err
		}
		if len(style) != 0 {
			if _, hasLink := style["hyperlink"]; !hasLink && link != nil {
				style["hyperlink"] = link
			}
			styles[id] = style
		}
	}
	if link != nil {
		styles[0] = map[string]any{"hyperlink": link}
	}
	var runs []map[string]any
	for _, span := range figcodec.TextStyleRanges(node.Text, data) {
		if style := styles[span.StyleID]; style != nil {
			runs = append(runs, map[string]any{"start": span.Start, "length": span.End - span.Start, "style": style})
		}
	}
	return runs, nil
}

func (p *sceneProjection) textRunStyle(ctx context.Context, node figcodec.ID, record, derived map[string]any) (map[string]any, error) {
	style := make(map[string]any)
	if features := figcodec.FontFeaturesFromFields(record); len(features) != 0 {
		style["fontFeatures"] = features
	}
	bindings, err := p.textRunBindings(record)
	if err != nil {
		return nil, err
	}
	if len(bindings) != 0 {
		style["boundVariables"] = bindings
	}
	for _, field := range slices.Sorted(maps.Keys(record)) {
		value := record[field]
		switch field {
		case "styleID", "fontVersion", "textTracking", "paragraphSpacing", "paragraphIndent", "listSpacing", "isOverrideOverTextStyle", "semanticWeight", "semanticItalic",
			"parameterConsumptionMap", "variableConsumptionMap":
		case "fontName":
			font, _ := value.(map[string]any)
			family, _ := font["family"].(string)
			name, _ := font["style"].(string)
			style["fontFamily"] = family
			style["fontWeight"], style["italic"] = recordedFontFace(family, name, derived)
			style["fontStyle"] = nil
			if name != "" {
				style["fontStyle"] = name
			}
		case "fontSize", "textDecorationSkipInk", "textDecorationStyle":
			style[field] = value
		case "textDecoration":
			style[field] = "NONE"
			if value == "UNDERLINE" || value == "STRIKETHROUGH" {
				style[field] = value
			}
		case "textDecorationThickness", "textUnderlineOffset":
			length, _ := value.(map[string]any)
			style[field] = length["value"]
		case "fillPaints", "textDecorationFillPaints":
			fills, err := p.textRunFills(ctx, value)
			if err != nil {
				return nil, err
			}
			if len(fills) != 0 {
				target := "fills"
				if field == "textDecorationFillPaints" {
					target = "textDecorationFills"
				}
				style[target] = fills
			}
		case "textCase":
			switch value {
			case "ORIGINAL", "UPPER", "LOWER", "TITLE":
				style[field] = value
			}
		case "fontVariations":
			if axes := textFontVariations(value); len(axes) != 0 {
				style[field] = axes
			}
		case "detachOpticalSizeFromFontSize":
			style["opticalSizeFromFontSize"] = value != true
		case "hyperlink":
			if link := textHyperlink(value); link != nil {
				style["hyperlink"] = link
			}
		case "styleIdForFill", "styleIdForText":
			ref, _ := value.(map[string]any)
			id, _, hasGUID, err := p.styleReference(ctx, ref)
			if err != nil {
				return nil, err
			}
			var formatted any
			if hasGUID {
				formatted = id.String()
				if p.styleDeps == nil {
					p.styleDeps = make(map[figcodec.ID][]figcodec.ID)
				}
				p.styleDeps[node] = append(p.styleDeps[node], id)
			}
			property := "textStyleId"
			if field == "styleIdForFill" {
				property = "fillStyleId"
			}
			style[property] = formatted
		case "letterSpacing", "lineHeight":
			length, _ := value.(map[string]any)
			amount, _ := length["value"].(float32)
			unit, _ := length["units"].(string)
			if field == "letterSpacing" && unit != "PIXELS" {
				unit = "PERCENT"
			}
			if field == "lineHeight" && (unit == "PERCENT" && amount == 100 || unit != "PIXELS" && unit != "PERCENT" && unit != "RAW") {
				style[field] = nil
			} else if unit == "RAW" {
				style[field] = rawLineHeight(amount)
			} else {
				style[field] = map[string]any{"unit": unit, "value": amount}
			}
		default:
			if figcodec.IsFontFeatureField(field) {
				continue
			}
			return nil, fmt.Errorf("%w: 分段文字样式字段 %q", ErrUnsupported, field)
		}
	}
	return style, nil
}

var textRangeVariableFields = map[string]string{
	"FONT_FAMILY": "fontFamily", "FONT_STYLE": "fontStyle", "FONT_SIZE": "fontSize", "LETTER_SPACING": "letterSpacing",
	"LINE_HEIGHT": "lineHeight", "PARAGRAPH_SPACING": "paragraphSpacing", "PARAGRAPH_INDENT": "paragraphIndent",
}

func (p *sceneProjection) textRunBindings(record map[string]any) (map[string]string, error) {
	entries := variableBindingEntriesForFields(record, textRangeVariableFields)
	if len(entries) == 0 {
		return nil, nil
	}
	// FONT_STYLE 原生复合值可同时保存多个候选，保留源记录和已经写入区间的字体。
	// 普通变量引用使用同一套解析规则。画布按节点的模式选择区间数值。
	bindings, _, err := p.projectVariableBindingEntries(entries)
	return bindings, err
}

func (p *sceneProjection) textRunFills(ctx context.Context, value any) ([]map[string]any, error) {
	payload, _ := value.([]any)
	if len(payload) == 0 {
		return nil, nil
	}
	paints, err := p.document.DecodePaintPayload(ctx, payload)
	if err != nil {
		return nil, err
	}
	// 文字区间的颜色预览采用 FIG 保存的填充值，绑定继续保存在原文字记录中。
	for i := range paints {
		paints[i].Bound = false
	}
	return p.projectPaints(paints)
}

func recordedFontFace(family, name string, derived map[string]any) (int, bool) {
	return figcodec.RecordedFontFace(family, name, derived)
}

// A reusable layer keeps the styles its characters actually named. An enclosing placement
// can change the layer style after binding its text. Only the final range is relative to it.
func placedTextRuns(layer map[string]any, runs []map[string]any) []map[string]any {
	var result []map[string]any
	for i, run := range runs {
		style, _ := run["style"].(map[string]any)
		text, hasText := style["textStyleId"]
		fill, hasFill := style["fillStyleId"]
		sameText := hasText && text == layer["textStyleId"]
		sameFill := hasFill && fill == layer["fillStyleId"]
		if !sameText && !sameFill {
			if result != nil {
				result = append(result, run)
			}
			continue
		}
		if result == nil {
			result = make([]map[string]any, 0, len(runs))
			result = append(result, runs[:i]...)
		}
		style = maps.Clone(style)
		if sameText {
			delete(style, "textStyleId")
		}
		if sameFill {
			delete(style, "fillStyleId")
		}
		if len(style) != 0 {
			updated := maps.Clone(run)
			updated["style"] = style
			result = append(result, updated)
		}
	}
	if result != nil {
		return result
	}
	return runs
}

// The file stores RAW line height as a binary32 ratio. The editor converts
// that exact ratio to percent in its binary64 scene representation.
func rawLineHeight(ratio float32) map[string]any {
	return map[string]any{"unit": "PERCENT", "value": float64(ratio) * 100}
}
