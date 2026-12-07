package prepare

import figcodec "github.com/godeps/gofig/codec"

// removeSlotContentSources 移除内部画布上的存储树；其实例化副本已由拥有它的实例接管。
func (p *sceneProjection) removeSlotContentSources(pending []figcodec.ID) {
	for len(pending) != 0 {
		id := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		node, found := p.document.Node(id)
		if found {
			pending = append(pending, node.Children...)
		}
		delete(p.nodes, id)
		delete(p.staged, id)
		delete(p.sourceCornerRadii, id)
		delete(p.styleDeps, id)
		delete(p.componentCache.entries, id)
		delete(p.effectBindings, id.String())
	}
}
