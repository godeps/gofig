package codec

import (
	"bytes"
	"context"
	"errors"
	"reflect"
	"testing"
)

func TestRecompactPreservesEditsAndRollback(t *testing.T) {
	ctx := t.Context()
	full, e := NewDocument(ctx, "Page")
	if e != nil {
		t.Fatal(e)
	}
	page := full.Pages()[0]
	ids := make([]ID, 0, 120)
	for i := 0; i < 120; i++ {
		id, e := full.AddLayer(ctx, LayerSpec{Parent: page, Kind: "RECTANGLE", Name: "Original", Bounds: Bounds{Width: 20, Height: 30}})
		if e != nil {
			t.Fatal(e)
		}
		ids = append(ids, id)
	}
	var src bytes.Buffer
	if e = full.Write(ctx, &src); e != nil {
		t.Fatal(e)
	}
	a, e := OpenArchive(bytes.NewReader(src.Bytes()), int64(src.Len()))
	if e != nil {
		t.Fatal(e)
	}
	full, e = OpenDocument(ctx, a)
	if e != nil {
		t.Fatal(e)
	}
	compact, e := OpenCompactDocument(ctx, a)
	if e != nil {
		t.Fatal(e)
	}
	for step := 0; step < 10; step++ {
		for _, d := range []*Document{full, compact} {
			if e = d.Edit(func(draft *Document) error {
				if e := draft.Rename(ctx, ids[step], "Edited"); e != nil {
					return e
				}
				if e := draft.Delete(ctx, ids[step+30]); e != nil {
					return e
				}
				_, e := draft.AddLayer(ctx, LayerSpec{Parent: page, Kind: "RECTANGLE", Name: "New", Bounds: Bounds{Width: 11, Height: 12}})
				return e
			}); e != nil {
				t.Fatal(e)
			}
		}
		if _, e = compact.RecompactIfNeeded(ctx, 4); e != nil {
			t.Fatal(e)
		}
		if !reflect.DeepEqual(full.order, compact.order) || !reflect.DeepEqual(full.records, compact.records) {
			t.Fatal("source changed during compaction")
		}
		for _, id := range full.order {
			n, _ := full.Node(id)
			m, ok := compact.Node(id)
			if !ok || !sameDecodedValue(reflect.ValueOf(n), reflect.ValueOf(m)) {
				t.Fatalf("node mismatch %s", id)
			}
		}
	}
	if _, e = compact.Recompact(ctx); e != nil {
		t.Fatal(e)
	}
	if s := compact.CompactStats(); s.MaterializedNodes != 0 || s.ColdRows != s.LiveNodes || s.OverlayEntries != 0 {
		t.Fatalf("overlay not reclaimed: %+v", s)
	}
	// Explicit recompact cannot invalidate an active transaction.
	rollback := errors.New("rollback")
	if e = compact.Edit(func(d *Document) error {
		if e := d.Rename(ctx, ids[0], "Temporary"); e != nil {
			return e
		}
		if _, e := d.Recompact(ctx); e == nil {
			t.Fatal("transaction recompact accepted")
		}
		return rollback
	}); !errors.Is(e, rollback) {
		t.Fatal(e)
	}
	n, _ := compact.Node(ids[0])
	if n.Name != "Edited" {
		t.Fatal("rollback lost edit")
	}
	if e = compact.Rename(ctx, ids[0], "Final"); e != nil {
		t.Fatal(e)
	}
	before := compact.CompactStats()
	cancelCtx, cancel := context.WithCancel(ctx)
	cancel()
	if _, e = compact.Recompact(cancelCtx); !errors.Is(e, context.Canceled) || compact.CompactStats() != before {
		t.Fatal("cancelled compaction published")
	}
	if _, e = compact.Recompact(ctx); e != nil {
		t.Fatal(e)
	}
	var raw bytes.Buffer
	if e = compact.Write(ctx, &raw); e != nil {
		t.Fatal(e)
	}
	aa, e := OpenArchive(bytes.NewReader(raw.Bytes()), int64(raw.Len()))
	if e != nil {
		t.Fatal(e)
	}
	reopened, e := OpenDocument(ctx, aa)
	if e != nil {
		t.Fatal(e)
	}
	n, _ = reopened.Node(ids[0])
	if n.Name != "Final" || reopened.HasNode(ids[30]) {
		t.Fatal("save/reopen changed state")
	}
}
