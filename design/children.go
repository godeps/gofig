package design

import (
	"slices"
	"sync"
)

// childCache is derived from node placement; it never contributes to the
// serialized document or its revision. Concurrent read-only callers can build
// it once. As with the document's node map, writes must be serialized.
type childCache struct {
	once     sync.Once
	byParent map[string][]string
}

func (d *Document) childMap() map[string][]string {
	build := func() map[string][]string {
		index := make(map[string][]string)
		for id, n := range d.nodes {
			index[n.Parent] = append(index[n.Parent], id)
		}
		return index
	}
	if d.children == nil {
		return build()
	}
	d.children.once.Do(func() { d.children.byParent = build() })
	return d.children.byParent
}

func (d *Document) childIDs(parent string) []string {
	return d.childMap()[parent]
}

func (d *Document) addChild(parent, id string) {
	if d.children != nil && d.children.byParent != nil {
		d.children.byParent[parent] = append(d.children.byParent[parent], id)
	}
}

func (d *Document) removeChild(parent, id string) {
	if d.children == nil || d.children.byParent == nil {
		return
	}
	list := d.children.byParent[parent]
	if i := slices.Index(list, id); i >= 0 {
		list = slices.Delete(list, i, i+1)
	}
	if len(list) == 0 {
		delete(d.children.byParent, parent)
	} else {
		d.children.byParent[parent] = list
	}
}
