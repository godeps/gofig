package prepare

import (
	"context"
	"fmt"

	figcodec "github.com/godeps/gofig/codec"
	"github.com/godeps/gofig/codec/kiwi"
)

func (p *sceneProjection) componentDefaultName(ctx context.Context, component figcodec.Node) (string, error) {
	name := component.Name
	if parent, found := p.document.Node(component.Parent); component.HasParent && found {
		err := p.document.VisitFields(ctx, parent.ID, func(field *kiwi.Field, data []byte) error {
			if field.Name != "isStateGroup" {
				return nil
			}
			value, err := field.Scalar(ctx, data)
			if value == true {
				name = parent.Name
			}
			return err
		})
		return name, err
	}
	return name, nil
}

// Plugins are separate source arrays. An explicitly empty override on an enclosing
// placement still wins over the replacement component's data.
type instancePluginClaims struct{ Data, Relaunch bool }

func (claims instancePluginClaims) with(edit figcodec.InstanceEdit) instancePluginClaims {
	return instancePluginClaims{
		Data:     claims.Data || edit.PluginData != nil,
		Relaunch: claims.Relaunch || edit.PluginRelaunch != nil,
	}
}

// 从源放置重建根属性，以免带上旧组件的派生子层和外观。位置和外层覆盖仍属于原放置。
func (p *sceneProjection) projectReplacement(ctx context.Context, node figcodec.Node, prior map[string]any, next, placement figcodec.ID, factor float32, plugins instancePluginClaims) (map[string]any, figcodec.Node, error) {
	definition, found := p.document.Node(next)
	if !found || definition.Kind != "SYMBOL" || node.Kind != "INSTANCE" {
		return nil, figcodec.Node{}, fmt.Errorf("%w: 图层 %s 无法替换为组件 %s", ErrUnsupported, node.ID, next)
	}
	physical := node.ID.String()
	if source, exists := p.document.Node(node.ID); exists {
		// The materialized node may carry the old component's inherited constraints.
		node.HorizontalConstraint, node.VerticalConstraint = source.HorizontalConstraint, source.VerticalConstraint
		if p.nativeOnly {
			node.SizeLimits = source.SizeLimits
		}
	}
	originalEffects := p.effectBindings[physical]
	defer p.rememberEffectBindings(map[string]any{"id": physical}, originalEffects)
	layer, err := p.projectNode(ctx, node, false)
	if err != nil {
		return nil, figcodec.Node{}, err
	}
	if err := p.inheritComponentEdits(ctx, layer, &node, definition, true, factor); err != nil {
		return nil, figcodec.Node{}, err
	}
	effectRows := p.effectBindings[physical]
	name, err := p.componentDefaultName(ctx, definition)
	if err != nil {
		return nil, figcodec.Node{}, err
	}
	layer["name"] = name
	claims, _ := prior["instanceOverrides"].(map[string]any)
	self, _ := claims["self"].(map[string]any)
	entries, _ := self["entries"].([]preparedEntry)
	for _, entry := range entries {
		key, _ := entry[0].(string)
		if value, found := prior[key]; found {
			layer[key] = value
		}
		if key == "effects" {
			if prior["effectStyleId"] == nil {
				delete(layer, "effectStyleId")
			}
			old, _ := prior["id"].(string)
			effectRows = p.effectBindings[old]
			if old == physical {
				effectRows = originalEffects
			}
		}
	}
	if plugins.Data {
		layer["pluginData"] = prior["pluginData"]
	}
	if plugins.Relaunch {
		layer["pluginRelaunchData"] = prior["pluginRelaunchData"]
	}
	layer["id"] = placement.String()
	p.rememberEffectBindings(layer, effectRows)
	layer["componentId"] = next.String()
	layer["instanceOverrides"] = map[string]any{
		"self": preparedMap(append([]preparedEntry{}, entries...)), "descendants": preparedMap([]preparedEntry{}),
	}
	return layer, definition, nil
}
