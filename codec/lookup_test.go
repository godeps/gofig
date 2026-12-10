package codec

import (
	"reflect"
	"testing"
)

func TestLookupLayerMatchesFullOpen(t *testing.T) {
	for _, name := range []string{"slots", "gold-preview", "material3", "nuxtui"} {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			a := openFixture(t, name)
			d, e := OpenDocument(ctx, a)
			if e != nil {
				t.Fatal(e)
			}
			ids := d.Nodes()
			if len(ids) < 3 {
				t.Fatal("missing nodes")
			}
			targets := []ID{d.Root(), d.Pages()[0], ids[len(ids)/2], ids[len(ids)-1]}
			// A large document still needs a complete wire scan for every lookup.
			// Use fewer repeated large scans in the correctness suite.
			if len(ids) > 10000 {
				targets = targets[1:2]
			}
			for _, id := range targets {
				n, count, ok, e := LookupLayer(ctx, a, id)
				if e != nil || !ok {
					t.Fatalf("lookup %s: %v", id, e)
				}
				want, ok := d.Node(id)
				if !ok || count != d.NodeCount() {
					t.Fatal("node count mismatch")
				}
				if !sameDecodedValue(reflect.ValueOf(n), reflect.ValueOf(want)) {
					t.Fatalf("node summary differs: %s", id)
				}
			}
			if name == "slots" {
				_, count, ok, e := LookupLayer(ctx, a, ID{Session: 0xffffffff, Local: 0xffffffff})
				if e != nil || ok || count != d.NodeCount() {
					t.Fatalf("not found result %d %v %v", count, ok, e)
				}
			}
		})
	}
}
