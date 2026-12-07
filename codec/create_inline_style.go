package codec

import (
	"context"
	"errors"
	"math"
	"slices"
	"strings"

	"github.com/godeps/gofig/codec/kiwi"
)

func (d *Document) createdInlineBase(ctx context.Context, id ID, node Node) (map[string]any, error) {
	base := map[string]any{
		"fontSize": node.FontSize, "fontName": inlineFont(node, InlineTextStyle{}),
		"lineHeight":     inlineLength("lineHeight", node.LineHeight),
		"letterSpacing":  inlineLength("letterSpacing", node.LetterSpacing),
		"textDecoration": "NONE", "textCase": "ORIGINAL", "textDecorationStyle": "SOLID",
		"textDecorationSkipInk": true, "textDecorationFillPaints": []any{},
		"textDecorationThickness": inlineLength("textDecorationThickness", TextLength{}),
		"textUnderlineOffset":     inlineLength("textUnderlineOffset", TextLength{}),
	}
	err := d.VisitFields(ctx, id, func(field *kiwi.Field, raw []byte) error {
		switch field.Name {
		case "textDecoration", "textCase", "textDecorationStyle", "textDecorationSkipInk",
			"textDecorationThickness", "textUnderlineOffset", "textDecorationFillPaints", "fillPaints", "strokePaints",
			"fontVariations":
		default:
			if !IsFontFeatureField(field.Name) {
				return nil
			}
		}
		value, err := field.DecodeValue(ctx, raw, 1<<20)
		if err == nil {
			base[field.Name] = value
		}
		return err
	})
	return base, err
}

func inlineFont(node Node, style InlineTextStyle) map[string]any {
	weight, italic := RecordedFontFace(node.FontFamily, node.FontStyle, nil)
	family, name, postscript := node.FontFamily, node.FontStyle, node.FontPostScript
	sameWeight := style.Weight == nil || *style.Weight == float32(weight)
	sameSlant := style.Italic == nil || *style.Italic == italic
	sameFamily := style.Family == "" || style.Family == family
	if !sameFamily || !sameWeight || !sameSlant {
		if style.Family != "" {
			family = style.Family
		}
		if style.Weight != nil {
			weight = int(math.Round(float64(*style.Weight)/100)) * 100
		}
		if style.Italic != nil {
			italic = *style.Italic
		}
		face := Node{FontStyle: "Regular"}
		if applyFontWeight(&face, float32(weight)) {
			name = face.FontStyle
		} else {
			name = "Regular"
		}
		if italic {
			if name == "Regular" {
				name = "Italic"
			} else {
				name += " Italic"
			}
		}
		if family == "Inter" {
			name = strings.NewReplacer("ExtraLight", "Extra Light", "SemiBold", "Semi Bold", "ExtraBold", "Extra Bold").Replace(name)
		}
		postscript = ""
	}
	return map[string]any{"family": family, "style": name, "postscript": postscript}
}

func inlineLength(key string, length TextLength) map[string]any {
	units, value := length.Unit, length.Value
	switch key {
	case "lineHeight":
		if units == "" {
			units, value = "PERCENT", 100
		} else if units == "PERCENT" {
			units, value = "RAW", value/100
		}
	case "letterSpacing":
		if units == "" {
			units = "PIXELS"
		}
	default:
		if units == "" {
			units = "RAW"
		}
	}
	return map[string]any{"units": units, "value": value}
}

func (d *Document) createdInlinePaints(ctx context.Context, paints []LayerPaint, key string, assets map[string][]byte) ([]any, error) {
	if len(paints) > 64 {
		return nil, errors.New("FIG 字符样式的颜料数量超限")
	}
	if len(paints) == 0 && key == "fillPaints" {
		// 显式清除不能使用空数组，读取器会把空数组当作继承。
		return []any{solidPaint(Color{})}, nil
	}
	values := make([]any, 0, len(paints))
	for _, paint := range paints {
		if paint.Kind == "IMAGE" && assets == nil {
			return nil, errors.New("FIG 字符样式暂不支持图片填充")
		}
		record, err := d.createdPaintRecord(ctx, paint, assets)
		if err != nil {
			return nil, err
		}
		values = append(values, record)
	}
	return values, nil
}

func inlineSolidFills(value any) bool {
	items, _ := value.([]any)
	var visible int
	for _, item := range items {
		paint, _ := item.(map[string]any)
		if paint["visible"] == false || paint["opacity"] == float32(0) {
			continue
		}
		visible++
		if visible > 1 || paint["type"] != "SOLID" || paint["blendMode"] != nil && paint["blendMode"] != "NORMAL" {
			return false
		}
	}
	return true
}

func inlineVisiblePaint(value any) bool {
	items, _ := value.([]any)
	return slices.ContainsFunc(items, func(item any) bool {
		paint, _ := item.(map[string]any)
		return paint["visible"] != false && paint["opacity"] != float32(0)
	})
}

func validInlineFontTag(tag string) bool {
	if len(tag) != 4 {
		return false
	}
	for i := range len(tag) {
		if tag[i] < ' ' || tag[i] > '~' {
			return false
		}
	}
	return true
}

func (d *Document) createdInlineFeatures(ctx context.Context, features []FontFeature, fields map[string]any) error {
	var typed []FontFeature
	generic := make(map[string][]any)
	seen := make(map[string]bool, len(features))
	for _, feature := range features {
		tag := strings.ToUpper(feature.Tag)
		if !validInlineFontTag(tag) || seen[tag] {
			return errors.New("FIG 字符样式的 OpenType 特性无效或重复")
		}
		seen[tag] = true
		feature.Tag = tag
		if slices.ContainsFunc(fontBooleans[:], func(option struct{ field, tag string }) bool { return option.tag == tag }) {
			typed = append(typed, feature)
			continue
		}
		index := slices.IndexFunc(fontChoices[:], func(option struct {
			field string
			tags  map[string][]string
		}) bool {
			return slices.Contains(fontFeatureTags(option.field), tag)
		})
		if index != -1 {
			typed = append(typed, feature)
			fields[fontChoices[index].field] = "NORMAL"
			continue
		}
		key := "toggledOffOTFeatures"
		if feature.Enabled {
			key = "toggledOnOTFeatures"
		}
		field := d.node.Field(key)
		if field == nil {
			continue
		}
		// FIG 的 OpenTypeFeature 枚举只包含一部分四字符标签。
		if _, err := field.EncodeValue(ctx, []any{tag}); err == nil {
			generic[key] = append(generic[key], tag)
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := createdFontFeatures(typed, fields); err != nil {
		return err
	}
	for key, value := range generic {
		fields[key] = value
	}
	return nil
}
