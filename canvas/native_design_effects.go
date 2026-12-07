package canvas

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode"

	figcodec "github.com/godeps/gofig/codec"
	figrender "github.com/godeps/gofig/render"
)

func designEffects(props map[string]any) ([]figcodec.LayerEffect, error) {
	var effects []figcodec.LayerEffect
	if raw, found := props["effects"]; found {
		definitions, ok := raw.([]any)
		if !ok {
			return nil, errors.New("Design JSX effects requires an array.")
		}
		for _, definition := range definitions {
			object, ok := definition.(map[string]any)
			if !ok {
				return nil, errors.New("Design JSX effects requires effect objects.")
			}
			effect, err := readDesignEffect(object)
			if err != nil {
				return nil, err
			}
			effects = append(effects, effect)
		}
	}
	if shadow, found, err := optionalString(props, "shadow"); err != nil {
		return nil, err
	} else if found {
		for _, effect := range designShadows(shadow) {
			effects = append(effects, effect)
		}
	}
	if blur, found, err := optionalNumber(props, "blur"); err != nil {
		return nil, err
	} else if found {
		effects = append(effects, figcodec.LayerEffect{Effect: figcodec.Effect{Kind: "LAYER_BLUR", Radius: blur}, Visible: true})
	}
	return effects, nil
}

func readDesignEffect(object map[string]any) (figcodec.LayerEffect, error) {
	effect := figcodec.LayerEffect{Effect: figcodec.Effect{Color: figcodec.Color{A: 1}, ShowBehind: true}, Visible: true}
	for key := range object {
		if !slices.Contains([]string{"type", "color", "visible", "radius", "spread", "offset", "showShadowBehindNode", "blendMode"}, key) {
			return effect, fmt.Errorf("Unsupported Design JSX effect property %q.", key)
		}
	}
	var err error
	effect.Kind, err = designEnum(object, "type", "DROP_SHADOW", "INNER_SHADOW", "FOREGROUND_BLUR", "LAYER_BLUR", "BACKGROUND_BLUR")
	if err != nil || effect.Kind == "" {
		return effect, errors.New("A native effect requires a recognized type.")
	}
	if raw, found := object["color"]; found {
		if effect.Color, err = designColor(raw); err != nil {
			return effect, err
		}
	}
	for key, target := range map[string]*float32{"radius": &effect.Radius, "spread": &effect.Spread} {
		if *target, _, err = optionalNumber(object, key); err != nil {
			return effect, err
		}
	}
	for key, target := range map[string]*bool{"visible": &effect.Visible, "showShadowBehindNode": &effect.ShowBehind} {
		if value, err := designBool(object, key); err != nil {
			return effect, err
		} else if value != nil {
			*target = *value
		}
	}
	if raw, found := object["offset"]; found {
		offset, ok := raw.(map[string]any)
		if !ok || len(offset) != 2 {
			return effect, errors.New("An effect offset requires x and y.")
		}
		effect.X, _, err = optionalNumber(offset, "x")
		if err != nil {
			return effect, err
		}
		effect.Y, _, err = optionalNumber(offset, "y")
		if err != nil {
			return effect, err
		}
		if offset["x"] == nil || offset["y"] == nil {
			return effect, errors.New("An effect offset requires x and y.")
		}
	}
	effect.Blend, _, err = optionalString(object, "blendMode")
	effect.Blend = strings.ToUpper(effect.Blend)
	if _, ok := figrender.ParseBlendMode(effect.Blend); !ok {
		return effect, errors.New("Invalid shadow blend mode.")
	}
	return effect, err
}

// 在 CSS 函数外分隔阴影项与参数，函数内部的逗号和空格属于颜色。
func designShadows(source string) []figcodec.LayerEffect {
	var effects []figcodec.LayerEffect
	var fields []string
	start, depth := 0, 0
	for i, char := range source {
		switch char {
		case '(':
			depth++
		case ')':
			depth--
		}
		if depth == 0 && (char == ',' || unicode.IsSpace(char)) {
			if i > start {
				fields = append(fields, source[start:i])
			}
			if char == ',' {
				if effect, ok := designShadow(fields); ok {
					effects = append(effects, effect)
				}
				fields = fields[:0]
			}
			start = i + len(string(char))
		}
	}
	if depth == 0 {
		if start < len(source) {
			fields = append(fields, source[start:])
		}
		if effect, ok := designShadow(fields); ok {
			effects = append(effects, effect)
		}
	}
	return effects
}

func designShadow(fields []string) (figcodec.LayerEffect, bool) {
	effect := figcodec.LayerEffect{
		Effect:  figcodec.Effect{Kind: "DROP_SHADOW", Color: figcodec.Color{A: 1}, ShowBehind: true},
		Visible: true,
	}
	var lengths [4]float32
	count, hasColor := 0, false
	for _, field := range fields {
		if strings.EqualFold(field, "inset") {
			effect.Kind = "INNER_SHADOW"
			continue
		}
		length, err := designCSSLength(field)
		if err == nil {
			if count >= len(lengths) {
				return effect, false
			}
			lengths[count] = float32(length)
			count++
			continue
		}
		color, err := parseColor(field)
		if err != nil || hasColor {
			return effect, false
		}
		effect.Color, hasColor = color, true
	}
	effect.X, effect.Y, effect.Radius, effect.Spread = lengths[0], lengths[1], lengths[2], lengths[3]
	return effect, count >= 2 && effect.Color.A != 0
}

func designCSSLength(raw string) (float64, error) {
	raw = strings.TrimSpace(strings.ToLower(raw))
	if value, rem := strings.CutSuffix(raw, "rem"); rem {
		number, err := strconv.ParseFloat(value, 64)
		return number * 16, err
	}
	return strconv.ParseFloat(strings.TrimSuffix(raw, "px"), 64)
}
