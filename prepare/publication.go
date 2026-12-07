package prepare

import (
	"cmp"
	"slices"

	figcodec "github.com/godeps/gofig/codec"
)

// 分页阶段只读取投影层及源目录，不持有文档和实例展开的解析缓存。
type publicationPages struct {
	projectionLayers
	catalog        *figcodec.PublicationCatalog
	rootView       string
	large          bool
	styleDeps      map[figcodec.ID][]figcodec.ID
	pageWriteOrder map[string]int
}

func (p *sceneProjection) publicationPages() *publicationPages {
	return &publicationPages{projectionLayers: p.projectionLayers, catalog: p.document.PublicationCatalog(),
		rootView: p.rootView, large: p.large || p.compact, styleDeps: p.styleDeps}
}

func (p *publicationPages) preparedTreeOrder() map[string]int {
	order := make(map[string]int, len(p.nodes)+len(p.staged))
	var rank func(figcodec.ID)
	rank = func(id figcodec.ID) {
		key := id.String()
		if id == p.catalog.Root {
			key = p.rootView
		}
		if _, ranked := order[key]; ranked {
			return
		}
		order[key] = len(order)
		_, placement := p.pageLayer(id)
		for _, child := range placement.children {
			rank(child)
		}
	}
	rank(p.catalog.Root)
	return order
}

func (p *publicationPages) pageNodes(page figcodec.ID) []preparedEntry {
	root := p.catalog.Root
	result := []preparedEntry{{p.rootView, p.nodes[root]}}
	seen := map[figcodec.ID]bool{root: true}
	expanded := make(map[figcodec.ID]bool)
	var dependencies []figcodec.ID
	include := func(id figcodec.ID) layerPlacement {
		node, placement := p.pageLayer(id)
		if seen[id] {
			return placement
		}
		seen[id] = true
		result = append(result, preparedEntry{id.String(), node})
		if placement.instance && placement.hasComponent {
			target := placement.component
			if parentID, hasParent, found := p.catalog.Parent(target); found {
				// v1 保留整个变体集。v2 保留已使用变体和祖先，打开定义所在页时再读其他变体。
				if hasParent && !p.large {
					if _, parent := p.pageLayer(parentID); parent.variantSet {
						target = parentID
					}
				}
				dependencies = append(dependencies, target)
			}
		}
		dependencies = append(dependencies, p.styleDeps[id]...)
		return placement
	}
	var visit func(figcodec.ID)
	visit = func(id figcodec.ID) {
		if expanded[id] {
			return
		}
		expanded[id] = true
		placement := include(id)
		for _, child := range placement.children {
			visit(child)
		}
	}
	visit(page)
	var ancestors func(figcodec.ID)
	ancestors = func(id figcodec.ID) {
		if seen[id] {
			return
		}
		if parent, hasParent, _ := p.catalog.Parent(id); hasParent {
			ancestors(parent)
		}
		// Even when only an ancestor shell is needed, its style or main component is editable.
		include(id)
	}
	for i := 0; i < len(dependencies); i++ {
		id := dependencies[i]
		if parent, hasParent, found := p.catalog.Parent(id); found {
			if hasParent {
				ancestors(parent)
			}
			visit(id)
		}
	}
	if p.pageWriteOrder == nil {
		p.pageWriteOrder = p.preparedTreeOrder()
	}
	// 对象按保存的整树顺序写入。依赖发现次序不改变分片顺序或绘制用的子层列表。
	slices.SortFunc(result, func(a, b preparedEntry) int {
		left, right := a[0].(string), b[0].(string)
		i, leftRanked := p.pageWriteOrder[left]
		j, rightRanked := p.pageWriteOrder[right]
		if leftRanked && rightRanked {
			return cmp.Compare(i, j)
		}
		if leftRanked != rightRanked {
			if leftRanked {
				return -1
			}
			return 1
		}
		return cmp.Compare(left, right)
	})
	return result
}
