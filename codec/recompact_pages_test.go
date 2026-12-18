package codec

import (
	"context"
	"errors"
	"fmt"
	"testing"
)

func TestSparseRecompactPages(t *testing.T) {
	d := &Document{compact: newCompactStore(400), nodes: map[ID]*Node{}}
	interner := newCompactInterner()
	for i := 0; i < 400; i++ {
		id := ID{Local: uint32(i + 1)}
		d.order = append(d.order, id)
		d.compact.add(&Node{ID: id, Name: fmt.Sprint(i)}, interner)
	}
	update := func(i int, name string) { d.mutableNode(d.order[i]).Name = name }
	update(0, "one")
	if ok, e := d.Recompact(t.Context()); !ok || e != nil {
		t.Fatal(ok, e)
	}
	saved := d.compact
	update(128, "two")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, e := d.Recompact(ctx); !errors.Is(e, context.Canceled) || saved != d.compact {
		t.Fatal("cancellation", e)
	}
	if ok, e := d.Recompact(t.Context()); !ok || e != nil {
		t.Fatal(ok, e)
	}
	if saved.get(d.order[128]).Name != "128" || d.compact.get(d.order[128]).Name != "two" || saved.get(d.order[0]) != d.compact.get(d.order[0]) {
		t.Fatal("snapshot changed or cold page copied")
	}
	if s := d.CompactStats(); s.ColdRows != 400 || s.OverlayEntries != 0 {
		t.Fatal(s)
	}
	d.removeNode(d.order[399])
	d.order = d.order[:399]
	if ok, e := d.Recompact(t.Context()); !ok || e != nil || d.CompactStats().ColdRows != 399 || d.compact.get(d.order[128]).Name != "two" {
		t.Fatal("structural fallback", ok, e)
	}
}
