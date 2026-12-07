package codec

import (
	"errors"
	"slices"
)

// LayerEffect 保存新图层的原生效果声明。
type LayerEffect struct {
	Effect
	Visible bool
	Blend   string
}

func createdEffects(effects []LayerEffect, fields map[string]any) error {
	if len(effects) == 0 {
		return nil
	}
	if len(effects) > 256 {
		return errors.New("新图层的效果数量超限")
	}
	values := make([]any, 0, len(effects))
	for _, effect := range effects {
		if !slices.Contains([]string{"DROP_SHADOW", "INNER_SHADOW", "FOREGROUND_BLUR", "LAYER_BLUR", "BACKGROUND_BLUR"}, effect.Kind) ||
			!validColor(effect.Color) || !effectDistance(effect.X) || !effectDistance(effect.Y) || !effectDistance(effect.Spread) ||
			!finite(effect.Radius) || effect.Radius < 0 || effect.Radius > 4096 {
			return errors.New("新图层的效果类型或几何参数无效")
		}
		kind := effect.Kind
		if kind == "LAYER_BLUR" {
			kind = "FOREGROUND_BLUR"
		}
		record := map[string]any{
			"type": kind, "visible": effect.Visible, "radius": effect.Radius, "spread": effect.Spread,
			"color": encodeColor(effect.Color), "offset": map[string]any{"x": effect.X, "y": effect.Y},
		}
		if effect.Kind == "DROP_SHADOW" || effect.Kind == "INNER_SHADOW" {
			record["showShadowBehindNode"] = effect.ShowBehind
		}
		if effect.Blend != "" {
			record["blendMode"] = effect.Blend
		}
		values = append(values, record)
	}
	if _, err := NativeEffects(values); err != nil {
		return err
	}
	fields["effects"] = values
	return nil
}
