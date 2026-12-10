package codec

import "maps"

// PublicationCatalog 只保留准备包发布时需要的页面顺序、源父子关系和图片入口。
// 已投影的场景可以继续发布，而 FIG 的解压画布、原始节点及编辑索引可被回收。
type PublicationCatalog struct {
	Root    ID
	Pages   []PublicationPage
	parents map[ID]sourceParent
	imageSource
}

// PublicationPage 是按源顺序发布的一页目录项。
type PublicationPage struct {
	ID       ID
	Name     string
	Internal bool
}

type sourceParent struct {
	id      ID
	present bool
}

// PublicationCatalog 为当前文档建立独立的只读目录。底层归档在发布期间须保持可读。
func (d *Document) PublicationCatalog() *PublicationCatalog {
	catalog := &PublicationCatalog{Root: d.root, Pages: make([]PublicationPage, 0, len(d.pages)),
		parents: make(map[ID]sourceParent, d.NodeCount()), imageSource: imageSource{archive: d.archive, assets: maps.Clone(d.assets)}}
	for _, id := range d.order {
		node, _ := d.nodeValue(id)
		catalog.parents[id] = sourceParent{node.Parent, node.HasParent}
	}
	for _, id := range d.pages {
		page, _ := d.nodeValue(id)
		catalog.Pages = append(catalog.Pages, PublicationPage{ID: id, Name: page.Name, Internal: page.Internal})
	}
	return catalog
}

// Parent 区分不存在的图层与没有父节点的源记录。
func (c *PublicationCatalog) Parent(id ID) (parent ID, hasParent, found bool) {
	link, found := c.parents[id]
	return link.id, link.present, found
}
