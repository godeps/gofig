package codec

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"maps"
	"slices"
)

// TextDecorationDetails 保存新图层或字符覆盖的原生文字装饰。
type TextDecorationDetails struct {
	DecorationStyle                      string
	SkipInk                              *bool
	DecorationThickness, UnderlineOffset *TextLength
	DecorationFills                      []LayerPaint
}

func (d *Document) createdTextDecorations(ctx context.Context, details TextDecorationDetails, fields map[string]any, character bool) error {
	if details.DecorationStyle != "" && (character || details.DecorationStyle != "SOLID") {
		fields["textDecorationStyle"] = details.DecorationStyle
	}
	if details.SkipInk != nil {
		fields["textDecorationSkipInk"] = *details.SkipInk
	}
	for _, field := range []struct {
		name   string
		length *TextLength
	}{
		{name: "textDecorationThickness", length: details.DecorationThickness},
		{name: "textUnderlineOffset", length: details.UnderlineOffset},
	} {
		length := field.length
		if length == nil || !character && length.Unit == "" {
			continue
		}
		if !finite(length.Value) || length.Unit != "" && length.Unit != "PIXELS" {
			return fmt.Errorf("无效的 FIG 文字装饰度量 %q", field.name)
		}
		fields[field.name] = inlineLength(field.name, *length)
	}
	// 整层空数组使用原生默认颜色，字符空数组覆盖继承的装饰颜色。
	if len(details.DecorationFills) > 0 || character && details.DecorationFills != nil {
		paints, err := d.createdInlinePaints(ctx, details.DecorationFills, "textDecorationFillPaints", nil)
		if err != nil {
			return err
		}
		fields["textDecorationFillPaints"] = paints
	}
	return nil
}

func createdFontVariations(variations map[string]float32, fields map[string]any) error {
	if len(variations) == 0 {
		return nil
	}
	values := make([]any, 0, len(variations))
	for _, axis := range slices.Sorted(maps.Keys(variations)) {
		value := variations[axis]
		if !validInlineFontTag(axis) || !finite(value) {
			return errors.New("FIG 文字的字体轴无效")
		}
		values = append(values, map[string]any{
			"axisTag": binary.BigEndian.Uint32([]byte(axis)), "axisName": axis, "value": value,
		})
	}
	fields["fontVariations"] = values
	return nil
}
