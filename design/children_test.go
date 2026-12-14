package design

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
)

func TestChildCacheEdits(t *testing.T) {
	ctx := context.Background()
	d, err := New("page")
	if err != nil {
		t.Fatal(err)
	}
	page := d.Pages()[0].ID
	add := func(parent, kind string) string {
		t.Helper()
		id, err := d.Add(Node{Parent: parent, Type: kind, Name: kind})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	a, b := add(page, "FRAME"), add(page, "FRAME")
	x := add(a, "RECTANGLE")
	assert := func(d *Document, parent string, want ...string) {
		t.Helper()
		var got []string
		for _, n := range d.Children(parent) {
			got = append(got, n.ID)
		}
		if !slices.Equal(got, want) {
			t.Fatalf("children %s: %v != %v", parent, got, want)
		}
	}
	assert(d, page, a, b)
	assert(d, a, x)
	if err := d.Reparent(x, b); err != nil {
		t.Fatal(err)
	}
	assert(d, a)
	assert(d, b, x)
	before, err := d.Revision(ctx)
	if err != nil {
		t.Fatal(err)
	}
	stop := errors.New("rollback")
	if err := d.Edit(ctx, func(draft *Document) error {
		assert(draft, b, x)
		if err := draft.Delete(b); err != nil {
			return err
		}
		assert(draft, page, a)
		return stop
	}); !errors.Is(err, stop) {
		t.Fatal(err)
	}
	assert(d, b, x)
	after, err := d.Revision(ctx)
	if err != nil || before != after {
		t.Fatal("rollback changed revision", err)
	}
	if err := d.Edit(ctx, func(draft *Document) error {
		assert(draft, b, x)
		return draft.Delete(b)
	}); err != nil {
		t.Fatal(err)
	}
	assert(d, page, a)
	assert(d, b)
	if _, ok := d.Node(x); ok {
		t.Fatal("deleted child survived")
	}
	// Archive round trip and revision stability, including fresh lazy index.
	dir := t.TempDir() + "/doc.gofig"
	if err := d.SaveDirectory(ctx, dir); err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenDirectory(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	assert(reopened, page, a)
	r1, err := d.Revision(ctx)
	if err != nil {
		t.Fatal(err)
	}
	r2, err := reopened.Revision(ctx)
	if err != nil || r1 != r2 {
		t.Fatal("index affected revision", err)
	}
	// Concurrent readers must be safe even when the index has not yet
	// been initialized. Writes remain serial.
	fresh, err := OpenDirectory(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			children := fresh.Children(page)
			if len(children) != 1 || children[0].ID != a {
				t.Errorf("unexpected children during lazy index build: %v", children)
			}
		})
	}
	wg.Wait()
}

func benchmarkChildren(b *testing.B, indexed bool) {
	d, err := New("page")
	if err != nil {
		b.Fatal(err)
	}
	page := d.Pages()[0].ID
	var parents []string
	for i := 0; i < 1000; i++ {
		id, err := d.Add(Node{Parent: page, Type: "FRAME", Name: fmt.Sprint(i)})
		if err != nil {
			b.Fatal(err)
		}
		parents = append(parents, id)
		for j := 0; j < 20; j++ {
			if _, err := d.Add(Node{Parent: id, Type: "RECTANGLE", Name: fmt.Sprint(j)}); err != nil {
				b.Fatal(err)
			}
		}
	}
	_ = d.Children(parents[0])
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		parent := parents[i%len(parents)]
		var nodes []Node
		if indexed {
			nodes = d.Children(parent)
		} else {
			nodes = make([]Node, 0)
			for _, n := range d.nodes {
				if n.Parent == parent {
					nodes = append(nodes, cloneNode(n))
				}
			}
			slices.SortFunc(nodes, func(a, b Node) int {
				if a.Order < b.Order {
					return -1
				}
				if a.Order > b.Order {
					return 1
				}
				return strings.Compare(a.ID, b.ID)
			})
		}
		if len(nodes) != 20 {
			b.Fatal("count")
		}
	}
}

func BenchmarkChildrenIndexed(b *testing.B)       { benchmarkChildren(b, true) }
func BenchmarkChildrenScanReference(b *testing.B) { benchmarkChildren(b, false) }
