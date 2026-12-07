package codec

import (
	"context"
	"fmt"
	"math"

	"github.com/godeps/gofig/codec/kiwi"
	figrender "github.com/godeps/gofig/render"
)

// Effect 是已解析且可以交给原生预览的 FIG 效果。
type Effect struct {
	Kind                 string
	BlendMode            string
	Color                Color
	X, Y, Radius, Spread float32
	ShowBehind           bool
	Noise                *figrender.NoiseParameters
}

// NativeEffects 验证原始效果并按 FIG 顺序返回可见效果。
func NativeEffects(value any) ([]Effect, error) {
	return nativeEffects(value, nil)
}

func nativeEffects(value any, resolve func(ResourceRef) (Color, bool, error)) ([]Effect, error) {
	items, _ := value.([]any)
	if len(items) > 256 {
		return nil, fmt.Errorf("图层效果数量超限")
	}
	var effects []Effect
	for _, item := range items {
		raw, _ := item.(map[string]any)
		if raw["visible"] == false {
			continue
		}
		kind, _ := raw["type"].(string)
		// These source effects survive FIG saves and prepared projection. Only
		// NOISE has a drawing pass in the published CanvasKit renderer.
		switch kind {
		case "NOISE", "REPEAT", "SYMMETRY", "GRAIN", "GLASS", "CUSTOM":
			effect, err := archivedEffect(kind, raw)
			if err != nil {
				return nil, err
			}
			effects = append(effects, effect)
			continue
		}
		progressive := raw["blurOpType"] == "PROGRESSIVE" && (kind == "BACKGROUND_BLUR" || kind == "FOREGROUND_BLUR" || kind == "LAYER_BLUR")
		switch kind {
		case "DROP_SHADOW", "INNER_SHADOW", "FOREGROUND_BLUR", "LAYER_BLUR", "BACKGROUND_BLUR":
		default:
			return nil, fmt.Errorf("未支持的图层效果 %q", kind)
		}
		for key := range raw {
			switch key {
			case "authoredColor":
				// Color is the resolved sRGB cache. The original authored color stays in the FIG.
				if _, ok := raw["color"].(map[string]any); !ok {
					return nil, fmt.Errorf("图层效果 %s 缺少有效颜色", kind)
				}
			case "startRadius", "startOffset", "endOffset":
				if !progressive || !validProgressiveValue(key, raw[key]) {
					return nil, fmt.Errorf("图层效果 %s 的 %s 无效", kind, key)
				}
			case "type", "visible", "color", "colorVar", "offset", "radius", "spread", "showShadowBehindNode", "blendMode", "blurOpType", "id":
			default:
				return nil, fmt.Errorf("图层效果 %s 含未支持的字段 %s", kind, key)
			}
		}
		blend, _ := raw["blendMode"].(string)
		if mode, ok := figrender.ParseBlendMode(blend); !ok || mode != 0 && kind != "DROP_SHADOW" && kind != "INNER_SHADOW" {
			return nil, fmt.Errorf("图层效果 %s 的混合模式 %v 未支持", kind, blend)
		}
		if mode := raw["blurOpType"]; mode != nil && mode != "NORMAL" && !progressive {
			return nil, fmt.Errorf("图层效果 %s 的模糊模式 %v 未支持", kind, mode)
		}
		if kind == "BACKGROUND_BLUR" && !validBackdropFields(raw) {
			return nil, fmt.Errorf("图层效果 %s 的普通模糊参数无效或未支持", kind)
		}
		color, _ := raw["color"].(map[string]any)
		offset, _ := raw["offset"].(map[string]any)
		effect := Effect{
			Kind: kind, BlendMode: blend, ShowBehind: raw["showShadowBehindNode"] != false,
			Color: Color{R: effectScalar(color, "r", 0), G: effectScalar(color, "g", 0), B: effectScalar(color, "b", 0), A: effectScalar(color, "a", 1)},
			X:     effectScalar(offset, "x", 0), Y: effectScalar(offset, "y", 0),
			Radius: effectScalar(raw, "radius", 0), Spread: effectScalar(raw, "spread", 0),
		}
		if declaration, bound := raw["colorVar"]; bound {
			data, _ := declaration.(map[string]any)
			value, _ := data["value"].(map[string]any)
			ref, ok := variableReference(value["alias"])
			if resolve == nil || kind != "DROP_SHADOW" && kind != "INNER_SHADOW" || !ok ||
				data["dataType"] != "ALIAS" || len(value) != 1 ||
				data["resolvedDataType"] != nil && data["resolvedDataType"] != "COLOR" {
				return nil, fmt.Errorf("图层效果 %s 的颜色变量声明不支持", kind)
			}
			resolved, found, err := resolve(ref)
			switch {
			case err != nil:
				return nil, fmt.Errorf("图层效果 %s 的颜色变量: %w", kind, err)
			case found:
				// 效果的透明度直接存放在颜色中，随变量的 RGB 一起更新。
				effect.Color = resolved
			default:
				// 外部变量未随稿保存时，仅接受完整的缓存颜色。
				for _, channel := range [...]string{"r", "g", "b", "a"} {
					if _, ok := color[channel].(float32); !ok {
						return nil, fmt.Errorf("图层效果 %s 的颜色变量缺少定义或缓存色", kind)
					}
				}
			}
		}
		if !validColor(effect.Color) || !effectDistance(effect.X) || !effectDistance(effect.Y) ||
			!effectDistance(effect.Spread) || !finite(effect.Radius) || effect.Radius < 0 || effect.Radius > 4096 {
			return nil, fmt.Errorf("图层效果 %s 参数无效或超限", kind)
		}
		effects = append(effects, effect)
	}
	return effects, nil
}

func validProgressiveValue(field string, value any) bool {
	if field == "startRadius" {
		r, ok := value.(float32)
		return ok && finite(r) && r >= 0 && r <= 4096
	}
	point, ok := value.(map[string]any)
	if !ok {
		return false
	}
	x, xOK := point["x"].(float32)
	y, yOK := point["y"].(float32)
	return xOK && yOK && finite(x) && finite(y)
}

func archivedEffect(kind string, raw map[string]any) (Effect, error) {
	color, _ := raw["color"].(map[string]any)
	e := Effect{Kind: kind, Color: Color{effectScalar(color, "r", 0), effectScalar(color, "g", 0), effectScalar(color, "b", 0), effectScalar(color, "a", 1)}}
	if !validColor(e.Color) {
		return Effect{}, fmt.Errorf("图层效果 %s 的颜色无效", kind)
	}
	if kind != "NOISE" {
		return e, nil
	}
	size, _ := raw["noiseSize"].(map[string]any)
	x, density, opacity := effectScalar(size, "x", .5), effectScalar(raw, "density", .3), effectScalar(raw, "opacity", e.Color.A)
	if !finite(x) || !finite(density) || !finite(opacity) {
		return Effect{}, fmt.Errorf("图层效果 NOISE 的尺寸、密度或透明度无效")
	}
	e.Noise = &figrender.NoiseParameters{Color: [4]float32{e.Color.R, e.Color.G, e.Color.B, opacity}, Density: min(max(density, 0), 1), Size: x}
	return e, nil
}

func validBackdropFields(raw map[string]any) bool {
	if _, ok := raw["radius"].(float32); !ok {
		return false
	}
	// FIG 也为背景模糊保存阴影的颜色、偏移和显示标记。CanvasKit 只读取半径。
	for _, key := range [...]string{"visible", "showShadowBehindNode"} {
		if value, present := raw[key]; present {
			if _, ok := value.(bool); !ok {
				return false
			}
		}
	}
	for key, fields := range map[string][]string{"color": {"r", "g", "b", "a"}, "offset": {"x", "y"}} {
		if value, present := raw[key]; present {
			record, ok := value.(map[string]any)
			if !ok || len(record) != len(fields) {
				return false
			}
			for _, field := range fields {
				if _, ok := record[field].(float32); !ok {
					return false
				}
			}
		}
	}
	spread, present := raw["spread"]
	return !present || spread == float32(0)
}

// ResolveEffects 在使用效果的图层作用域中解析颜色，原始声明和缓存色保持原样。
// scope 为空时使用真实图层的继承模式。
func (r *StyleResolver) ResolveEffects(ctx context.Context, id ID, value any, scope *VariableScope) ([]Effect, error) {
	return nativeEffects(value, func(ref ResourceRef) (Color, bool, error) {
		if scope == nil {
			resolver, err := r.Variables(ctx, nil)
			if err != nil {
				return Color{}, false, err
			}
			scope, err = resolver.Scope(ctx, id)
			if err != nil {
				return Color{}, false, err
			}
		}
		index := scope.resolver.index
		if _, found := index.Resolve(ref); !found {
			return Color{}, false, nil
		}
		color, _, err := index.boundColor(ref, scope.Value)
		return color, err == nil, err
	})
}

func effectDistance(value float32) bool { return finite(value) && value >= -4096 && value <= 4096 }

func effectScalar(fields map[string]any, key string, fallback float32) float32 {
	if value, ok := fields[key].(float32); ok {
		return value
	}
	return fallback
}

// Effects 返回考虑共享样式后的可见效果，缺失定义时使用源记录中的效果。
func (r *StyleResolver) Effects(ctx context.Context, id ID) ([]Effect, error) {
	return r.layerEffects(ctx, id, nil)
}

// layerEffects 读取效果的源记录。实例调用时使用放置位置传入的变量作用域。
func (r *StyleResolver) layerEffects(ctx context.Context, id ID, scope *VariableScope) ([]Effect, error) {
	var ref map[string]any
	var field *kiwi.Field
	var encoded []byte
	err := r.document.VisitFields(ctx, id, func(f *kiwi.Field, raw []byte) error {
		switch f.Name {
		case "styleIdForEffect":
			value, err := f.DecodeValue(ctx, raw, 1024)
			ref, _ = value.(map[string]any)
			return err
		case "effects":
			field, encoded = f, raw
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if ref != nil {
		style, err := r.resolveStyle(ctx, ref, "EFFECT")
		if err != nil {
			return nil, err
		}
		if effects, ok := style.Fields["effects"]; ok {
			return r.ResolveEffects(ctx, id, effects, scope)
		}
	}
	if field == nil {
		return nil, nil
	}
	value, err := field.DecodeValue(ctx, encoded, 65_536)
	if err != nil {
		return nil, err
	}
	return r.ResolveEffects(ctx, id, value, scope)
}

// OccurrenceEffects 返回当前组件放置空间中的有效效果，覆盖和派生记录的长度按各自来源缩放。
func (r *StyleResolver) OccurrenceEffects(ctx context.Context, layer InstanceOccurrence, scope *VariableScope) ([]Effect, error) {
	rows := layer.effectRows
	if ref := layer.effectRef; ref != nil {
		style, err := r.resolveStyle(ctx, ref, "EFFECT")
		if err != nil {
			return nil, err
		}
		if effective, found := style.Fields["effects"]; found {
			rows, _ = effective.([]any)
		} else if rows == nil {
			id, _ := styleGUID(ref["guid"])
			if id != (ID{Session: math.MaxUint32, Local: math.MaxUint32}) {
				return nil, fmt.Errorf("实例 %s 缺少引用的共享效果样式", layer.Path)
			}
			// 显式解除样式后，恢复源层自身的效果。
			rows = []any{}
			if err := r.document.VisitFields(ctx, layer.effectSource, func(field *kiwi.Field, raw []byte) error {
				if field.Name != "effects" {
					return nil
				}
				value, err := field.DecodeValue(ctx, raw, 65_536)
				rows, _ = value.([]any)
				return err
			}); err != nil {
				return nil, err
			}
		}
	}
	var effects []Effect
	var err error
	if rows == nil {
		effects, err = r.layerEffects(ctx, layer.effectSource, scope)
	} else {
		effects, err = r.ResolveEffects(ctx, layer.Layer.ID, rows, scope)
	}
	if err != nil {
		return nil, err
	}
	for i := range effects {
		e := &effects[i]
		e.X *= layer.effectFactor
		e.Y *= layer.effectFactor
		e.Radius *= layer.effectFactor
		e.Spread *= layer.effectFactor
		if !effectDistance(e.X) || !effectDistance(e.Y) || !effectDistance(e.Spread) || !finite(e.Radius) || e.Radius > 4096 {
			return nil, fmt.Errorf("实例 %s 的缩放效果超限", layer.Path)
		}
	}
	return effects, nil
}
