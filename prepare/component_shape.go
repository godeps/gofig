package prepare

import (
	"context"
	"maps"

	figcodec "github.com/godeps/gofig/codec"
	"github.com/godeps/gofig/codec/kiwi"
)

func (p *sceneProjection) recordCornerRadii(id figcodec.ID, authored [4]bool) {
	if authored == [4]bool{} {
		return
	}
	if p.sourceCornerRadii == nil {
		p.sourceCornerRadii = make(map[figcodec.ID][4]bool)
	}
	p.sourceCornerRadii[id] = authored
}

func (p *sceneProjection) projectInstanceCorners(id figcodec.ID, layer map[string]any, override figcodec.InstanceEdit,
	placed *figcodec.Node, factor float64) []preparedEntry {
	// Path overrides are in component space. A scaled instance can also save the
	// final radius directly on its own placement, including an explicit zero.
	var claims []preparedEntry
	authored := p.sourceCornerRadii[id]
	if override.CornerRadius != nil {
		radius := float64(*override.CornerRadius) * factor
		if placed != nil && placed.HasRadius {
			radius = float64(placed.Radius)
		}
		layer["cornerRadius"] = radius
		claims = append(claims, preparedEntry{"cornerRadius", radius})
		for i, corner := range sceneCorners {
			if !authored[i] {
				layer[corner] = radius
			}
		}
	}
	for i, corner := range sceneCorners {
		if radius := override.CornerRadii[i]; radius != nil {
			authored[i] = true
			value := float64(*radius) * factor
			if placed != nil && placed.CornerRadiiSet[i] {
				value = float64(placed.CornerRadii[i])
			}
			layer[corner] = value
			claims = append(claims, preparedEntry{corner, layer[corner]})
		}
	}
	p.recordCornerRadii(id, authored)
	if override.SeparateCorners != nil {
		layer["independentCorners"] = *override.SeparateCorners
		claims = append(claims, preparedEntry{"independentCorners", *override.SeparateCorners})
	}
	if override.CornerSmoothing != nil {
		layer["cornerSmoothing"] = float64(*override.CornerSmoothing)
		claims = append(claims, preparedEntry{"cornerSmoothing", layer["cornerSmoothing"]})
	}
	return claims
}

func (p *sceneProjection) projectInstanceEffects(ctx context.Context, layer map[string]any, node figcodec.Node, edit figcodec.InstanceEdit, scale float32, authored bool) ([]preparedEntry, error) {
	var claims []preparedEntry
	effects := edit.Effects
	if edit.EffectStyle != nil {
		if _, set := componentGUID(edit.EffectStyle["guid"]); !set && edit.EffectStyle["guid"] != nil && effects == nil {
			// 清除中间实例的样式时，恢复组件源层保存的独立效果。
			effects = []any{}
			if err := p.document.VisitFields(ctx, node.ID, func(field *kiwi.Field, raw []byte) error {
				if field.Name != "effects" {
					return nil
				}
				value, err := field.DecodeValue(ctx, raw, 65_536)
				effects, _ = value.([]any)
				return err
			}); err != nil {
				return nil, err
			}
		}
		view, _ := layer["id"].(string)
		if id, err := figcodec.ParseID(view); err == nil {
			node.ID = id
		}
		raw := map[string]any{"styleIdForEffect": maps.Clone(edit.EffectStyle), "effects": effects}
		ids, _, err := p.applyStyleReferences(ctx, &node, raw)
		if err != nil {
			return nil, err
		}
		effects, _ = raw["effects"].([]any)
		if effects == nil && p.nativeBlock == "" {
			p.nativeBlock = "实例缺少引用的共享效果样式"
		}
		layer["effectStyleId"] = nil
		if id, found := ids["effectStyleId"]; found {
			layer["effectStyleId"] = id.String()
		}
		if authored {
			claims = append(claims, preparedEntry{"effectStyleId", layer["effectStyleId"]})
		}
	}
	if effects != nil {
		if scale != 1 {
			effects = scaleComponentEffects(effects, scale)
		}
		layer["effects"] = projectedEffects(effects)
		p.rememberEffectBindings(layer, effects)
		p.resolveEffectColors(ctx, node, layer, effects, true)
		if authored {
			claims = append(claims, preparedEntry{"effects", layer["effects"]})
		}
	}
	return claims, nil
}
