package codec

import (
	"math/rand"
	"reflect"
	"testing"
)

func cloneHierarchySource(d *Document) *Document {
	out := &Document{nodes: make(map[ID]*Node, len(d.nodes)), order: d.order, records: d.records}
	for id, n := range d.nodes {
		copy := *n
		copy.Children = nil
		out.nodes[id] = &copy
	}
	return out
}
func checkHierarchyEqual(t *testing.T, source *Document) {
	t.Helper()
	a, b := cloneHierarchySource(source), cloneHierarchySource(source)
	ae, be := a.linkHierarchySerial(t.Context()), b.linkIndexedHierarchy(t.Context())
	if (ae == nil) != (be == nil) {
		t.Fatal("hierarchy admission differs", ae, be)
	}
	if ae != nil {
		return
	}
	if a.root != b.root || !reflect.DeepEqual(a.pages, b.pages) || a.hasSlotStorage != b.hasSlotStorage {
		t.Fatal("root/page/slot mismatch")
	}
	for id, n := range a.nodes {
		if !reflect.DeepEqual(n.Children, b.nodes[id].Children) {
			t.Fatal("sibling order differs", id, n.Children, b.nodes[id].Children)
		}
	}
}
func TestIndexedHierarchyMatchesSerial(t *testing.T) {
	rng := rand.New(rand.NewSource(12345))
	for n := 0; n < 500; n++ {
		d := &Document{nodes: map[ID]*Node{}}
		for i := 0; i < 200; i++ {
			if i > 1 && rng.Intn(9) == 0 {
				d.records = append(d.records, nil)
				continue
			}
			id := ID{Local: uint32(i + 1)}
			kind := "RECTANGLE"
			if i == 0 {
				kind = "DOCUMENT"
			} else if i == 1 {
				kind = "CANVAS"
			}
			node := &Node{ID: id, Kind: kind, recordIndex: len(d.records), HasParent: i > 0, Position: string(rune('a' + rng.Intn(10))), IsSlotContent: i > 1 && rng.Intn(10) == 0}
			if i == 1 {
				node.Parent = ID{Local: 1}
			} else if i > 1 {
				node.Parent = ID{Local: uint32(1 + rng.Intn(i))}
			}
			if n%7 == 0 && i == 199 {
				node.Parent = id
			}
			d.nodes[id] = node
			d.records = append(d.records, nil)
			d.order = append(d.order, id)
		}
		checkHierarchyEqual(t, d)
	}
	for _, name := range []string{"material3", "nuxtui"} {
		t.Run(name, func(t *testing.T) {
			d, e := OpenDocument(t.Context(), openFixture(t, name))
			if e != nil {
				t.Fatal(e)
			}
			checkHierarchyEqual(t, d)
		})
	}
}
