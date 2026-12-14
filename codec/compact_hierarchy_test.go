package codec

import (
	"math/rand"
	"reflect"
	"testing"
)

func cloneCompactHierarchySource(d *Document) *Document {
	s := d.compact
	result := &Document{records: d.records, order: d.order, compact: &compactStore{rows: append([]compactNode(nil), s.rows...), byID: s.byID}, nodes: map[ID]*Node{}}
	for i := range result.compact.rows {
		result.compact.rows[i].Children = nil
	}
	return result
}
func checkCompactHierarchy(t *testing.T, d *Document) {
	t.Helper()
	a, b := cloneCompactHierarchySource(d), cloneCompactHierarchySource(d)
	ae, be := a.linkCompactHierarchySerial(t.Context()), b.linkCompactIndexedHierarchy(t.Context())
	if (ae == nil) != (be == nil) {
		t.Fatal(ae, be)
	}
	if ae != nil {
		return
	}
	if a.root != b.root || !reflect.DeepEqual(a.pages, b.pages) || a.hasSlotStorage != b.hasSlotStorage {
		t.Fatal("index differs")
	}
	for i, x := range a.compact.rows {
		if !reflect.DeepEqual(x.Children, b.compact.rows[i].Children) {
			t.Fatal("children differ", x.ID)
		}
	}
}
func TestCompactIndexedHierarchyMatchesSerial(t *testing.T) {
	rng := rand.New(rand.NewSource(20261214))
	for k := 0; k < 500; k++ {
		d := &Document{nodes: map[ID]*Node{}, compact: newCompactStore(250)}
		stacks := map[stackBits]*StackLayout{}
		for i := 0; i < 250; i++ {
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
			n := Node{ID: id, Kind: kind, recordIndex: len(d.records), HasParent: i > 0, Position: string(rune('a' + rng.Intn(9))), IsSlotContent: i > 1 && rng.Intn(10) == 0}
			if i == 1 {
				n.Parent = ID{Local: 1}
			} else if i > 1 {
				n.Parent = ID{Local: uint32(1 + rng.Intn(i))}
			}
			if k%7 == 0 && i == 249 {
				n.Parent = id
			}
			d.compact.add(&n, stacks)
			d.order = append(d.order, id)
			d.records = append(d.records, nil)
		}
		checkCompactHierarchy(t, d)
	}
	for _, name := range []string{"material3", "nuxtui"} {
		t.Run(name, func(t *testing.T) {
			d, e := OpenCompactDocument(t.Context(), openFixture(t, name))
			if e != nil {
				t.Fatal(e)
			}
			checkCompactHierarchy(t, d)
		})
	}
}
