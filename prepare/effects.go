package prepare

import (
	"context"
	"maps"
	"slices"

	figcodec "github.com/godeps/gofig/codec"
)

func (p *sceneProjection) rememberEffectBindings(layer map[string]any, rows []any) {
	id, _ := layer["id"].(string)
	if !hasEffectColorBinding(rows) {
		delete(p.effectBindings, id)
		return
	}
	if p.effectBindings == nil {
		p.effectBindings = make(map[string][]any)
	}
	p.effectBindings[id] = rows
}

func hasEffectColorBinding(rows []any) bool {
	return slices.ContainsFunc(rows, func(item any) bool {
		row, _ := item.(map[string]any)
		return row["colorVar"] != nil
	})
}

func (p *sceneProjection) inheritEffectBindings(layer, source map[string]any) {
	id, _ := source["id"].(string)
	p.rememberEffectBindings(layer, p.effectBindings[id])
}

func (p *sceneProjection) resolveEffectRows(ctx context.Context, id figcodec.ID, layer map[string]any, rows []any, occurrence bool) ([]figcodec.Effect, error) {
	var scope *figcodec.VariableScope
	if hasEffectColorBinding(rows) {
		var err error
		scope, err = p.effectVariableScope(ctx, id, layer, occurrence)
		if err != nil {
			return nil, err
		}
	}
	return p.styles.ResolveEffects(ctx, id, rows, scope)
}

func (p *sceneProjection) resolveEffectColors(ctx context.Context, node figcodec.Node, layer map[string]any, rows []any, occurrence bool) {
	effects, err := p.resolveEffectRows(ctx, node.ID, layer, rows, occurrence)
	if err != nil {
		if p.nativeBlock == "" {
			p.nativeBlock = err.Error()
		}
		return
	}
	if p.nativeBlock == "" && (node.Kind == "DOCUMENT" || node.Kind == "CANVAS") {
		p.nativeBlock = "文档或页面的效果"
	}
	if !hasEffectColorBinding(rows) {
		return
	}
	view, _ := layer["effects"].([]map[string]any)
	if len(view) != len(rows) {
		if p.nativeBlock == "" {
			p.nativeBlock = "效果变量声明与放置效果不匹配"
		}
		return
	}
	// 视图可能与组件定义共享，修改时只更新当前放置的颜色。
	view = slices.Clone(view)
	i := 0
	for j, row := range view {
		if row["visible"] == false {
			continue
		}
		color := effects[i].Color
		view[j] = maps.Clone(row)
		view[j]["color"] = map[string]any{"r": color.R, "g": color.G, "b": color.B, "a": color.A}
		i++
	}
	layer["effects"] = view
}

func (p *sceneProjection) effectVariableScope(ctx context.Context, source figcodec.ID, layer map[string]any, occurrence bool) (*figcodec.VariableScope, error) {
	resolver, err := p.styles.Variables(ctx, p.values.index)
	if err != nil {
		return nil, err
	}
	if !occurrence {
		return resolver.Scope(ctx, source)
	}
	modes, err := p.layoutBindingModes(ctx, source, layer, true)
	if err != nil {
		return nil, err
	}
	base, err := resolver.Scope(ctx, p.document.Root())
	if err != nil {
		return nil, err
	}
	selections := make([]figcodec.VariableModeSelection, 0, len(modes))
	for set, mode := range modes {
		selections = append(selections, figcodec.VariableModeSelection{Set: figcodec.ResourceRef{GUID: &set}, Mode: mode})
	}
	return base.WithModes(selections), nil
}

func (p *sceneProjection) refreshOccurrenceEffects(ctx context.Context, node figcodec.Node, layer map[string]any) {
	id, _ := layer["id"].(string)
	if rows := p.effectBindings[id]; rows != nil {
		p.resolveEffectColors(ctx, node, layer, rows, true)
	}
}
