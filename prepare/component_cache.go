package prepare

import (
	"context"
	"fmt"

	figcodec "github.com/godeps/gofig/codec"
)

const (
	maxCachedComponentLayers = 512
	maxCachedTemplateBytes   = 32 << 10
)

// 组件定义的最终表示已经落盘。有限缓存只为实例展开保留可修改前复制的源属性。
type componentLayerCache struct {
	entries map[figcodec.ID]occurrenceTemplate
	order   [maxCachedComponentLayers]figcodec.ID
	next    int
}

func (p *sceneProjection) componentLayer(ctx context.Context, id figcodec.ID) (map[string]any, error) {
	if layer := p.nodes[id]; layer != nil {
		return layer, nil
	}
	stored, staged := p.staged[id]
	if !staged {
		return nil, nil
	}
	cache := &p.componentCache
	if stored.template {
		template, err := p.readComponentTemplate(ctx, id, stored)
		return template.Layer, err
	}
	if cached := cache.entries[id]; cached.Layer != nil {
		return cached.Layer, nil
	}
	node, found := p.document.Node(id)
	if !found || node.Kind == "INSTANCE" {
		// 展开的实例依赖其实际覆盖和派生 ID，不能从原记录生成另一份。
		return nil, nil
	}
	// 补回临时源视图时，保留顺序投影阶段已经登记的精确样式依赖。
	deps := p.styleDeps[id]
	layer, err := p.projectNode(ctx, node, true)
	if len(deps) == 0 {
		delete(p.styleDeps, id)
	} else {
		p.styleDeps[id] = deps
	}
	if err != nil {
		return nil, err
	}
	layer["componentId"] = nil
	cache.remember(id, occurrenceTemplate{Layer: layer})
	return layer, nil
}

func (p *sceneProjection) readComponentTemplate(ctx context.Context, id figcodec.ID, stored stagedLayer) (occurrenceTemplate, error) {
	if err := ctx.Err(); err != nil {
		return occurrenceTemplate{}, err
	}
	if cached := p.componentCache.entries[id]; cached.Layer != nil {
		return cached, nil
	}
	template, err := p.stage.readTemplate(stored.stageRecord)
	if err != nil {
		return occurrenceTemplate{}, fmt.Errorf("读取组件模板 %s: %w", id, err)
	}
	// 大模板仍可按需读取，避免少量重型路径耗尽 512 项缓存的内存。
	if stored.size <= maxCachedTemplateBytes {
		p.componentCache.remember(id, template)
	}
	return template, nil
}

func (cache *componentLayerCache) remember(id figcodec.ID, template occurrenceTemplate) {
	if cache.entries == nil {
		cache.entries = make(map[figcodec.ID]occurrenceTemplate, maxCachedComponentLayers)
	}
	if len(cache.entries) == len(cache.order) {
		delete(cache.entries, cache.order[cache.next])
	}
	cache.entries[id], cache.order[cache.next] = template, id
	cache.next = (cache.next + 1) % len(cache.order)
}
