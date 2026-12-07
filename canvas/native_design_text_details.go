package canvas

import (
	"errors"
	"maps"
	"slices"
	"strings"

	figcodec "github.com/godeps/gofig/codec"
)

func (s *nativeSession) designLayerTextDetails(style *figcodec.LayerTypography, props map[string]any) error {
	hanging, err := designBool(props, "hangingList")
	if err != nil {
		return err
	}
	style.HangingList = hanging != nil && *hanging
	return s.designTextDetails(&style.TextDecorationDetails, &style.Variations, props)
}

func (s *nativeSession) designTextDetails(details *figcodec.TextDecorationDetails, axes *map[string]float32, props map[string]any) error {
	if props["lang"] != nil {
		value, _, err := optionalString(props, "lang")
		if err != nil || strings.TrimSpace(value) == "" {
			return errors.New("lang requires a nonempty language tag")
		}
		// TS 只将语言交给实时排版，Fig 的 NodeChange 不保存这一设置。
	}
	if style, err := designEnum(props, "textDecorationStyle", "SOLID", "DOTTED", "WAVY"); err != nil {
		return err
	} else if style != "" {
		details.DecorationStyle = style
	}
	if skip, err := designBool(props, "textDecorationSkipInk"); err != nil {
		return err
	} else if skip != nil {
		details.SkipInk = skip
	}
	if raw := props["textDecorationColor"]; raw != nil {
		if color, ok := raw.(string); ok && strings.EqualFold(color, "currentColor") {
			details.DecorationFills = []figcodec.LayerPaint{}
		} else {
			paint, _, err := s.designPaint(raw)
			if err != nil {
				return err
			}
			details.DecorationFills = []figcodec.LayerPaint{paint}
		}
	}
	for _, field := range []struct {
		name   string
		target **figcodec.TextLength
	}{
		{name: "textDecorationThickness", target: &details.DecorationThickness},
		{name: "textUnderlineOffset", target: &details.UnderlineOffset},
	} {
		switch props[field.name] {
		case nil:
		case "auto":
			*field.target = new(figcodec.TextLength{})
		default:
			value, _, err := optionalNumber(props, field.name)
			if err != nil {
				return err
			}
			*field.target = new(figcodec.TextLength{Value: value, Unit: "PIXELS"})
		}
	}
	if raw := props["fontVariations"]; raw != nil {
		record, ok := raw.(map[string]any)
		if !ok {
			return errors.New("fontVariations requires an object of OpenType axes")
		}
		*axes = make(map[string]float32, len(record))
		for _, key := range slices.Sorted(maps.Keys(record)) {
			value, found, err := optionalNumber(record, key)
			if err != nil || !found {
				return errors.New("fontVariations requires numeric OpenType axes")
			}
			(*axes)[key] = value
		}
	}
	return nil
}
