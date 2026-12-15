package codec

import (
	"bytes"
	"errors"
	"fmt"
	"reflect"
	"runtime"
	"slices"
	"testing"
)

func TestCompactFullModelEquivalence(t *testing.T) {
	for _, name := range []string{"slots", "gold-preview", "material3", "nuxtui"} {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			a := openFixture(t, name)
			full, e := OpenDocument(ctx, a)
			if e != nil {
				t.Fatal(e)
			}
			compact, e := OpenCompactDocument(ctx, a)
			if e != nil {
				t.Fatal(e)
			}
			if !slices.Equal(full.Nodes(), compact.Nodes()) || !slices.Equal(full.Pages(), compact.Pages()) || full.Root() != compact.Root() || full.nextLocal != compact.nextLocal || !slices.Equal(full.connectorIDs, compact.connectorIDs) || full.hasSlotStorage != compact.hasSlotStorage {
				t.Fatal("document index differs")
			}
			if !reflect.DeepEqual(full.records, compact.records) || !reflect.DeepEqual(full.blobs, compact.blobs) {
				t.Fatal("original source differs")
			}
			for _, id := range full.order {
				a, ok := full.Node(id)
				if !ok {
					t.Fatal(id)
				}
				b, ok := compact.Node(id)
				if !ok || !sameDecodedValue(reflect.ValueOf(a), reflect.ValueOf(b)) {
					t.Fatalf("summary differs: %s", id)
				}
			}
			stats := compact.CompactStats()
			if !stats.Enabled || stats.LiveNodes != full.NodeCount() || stats.MaterializedNodes != 0 {
				t.Fatalf("read-only traversal pinned nodes: %+v", stats)
			}
			t.Logf("nodes=%d materialized=%d compactRowBytes=%d fullNodeBytes=%d", stats.LiveNodes, stats.MaterializedNodes, reflect.TypeOf(compactNode{}).Size(), reflect.TypeOf(Node{}).Size())
			if name == "gold-preview" {
				id := full.Pages()[0]
				if e := full.Rename(ctx, id, "Compact verified"); e != nil {
					t.Fatal(e)
				}
				if e := compact.Rename(ctx, id, "Compact verified"); e != nil {
					t.Fatal(e)
				}
				if !reflect.DeepEqual(full.records, compact.records) {
					t.Fatal("rename produced different source records")
				}
				var a, b bytes.Buffer
				if e := full.Write(ctx, &a); e != nil {
					t.Fatal(e)
				}
				if e := compact.Write(ctx, &b); e != nil {
					t.Fatal(e)
				}
				// Compare reopened semantic data rather than ZIP metadata.
				aa, e := OpenArchive(bytes.NewReader(a.Bytes()), int64(a.Len()))
				if e != nil {
					t.Fatal(e)
				}
				bb, e := OpenArchive(bytes.NewReader(b.Bytes()), int64(b.Len()))
				if e != nil {
					t.Fatal(e)
				}
				da, e := OpenDocument(ctx, aa)
				if e != nil {
					t.Fatal(e)
				}
				db, e := OpenDocument(ctx, bb)
				if e != nil {
					t.Fatal(e)
				}
				if !reflect.DeepEqual(da.records, db.records) || !reflect.DeepEqual(da.blobs, db.blobs) {
					t.Fatal("roundtrip source differs")
				}
			}
		})
	}
}
func TestCompactEditableOverlayAndRollback(t *testing.T) {
	ctx := t.Context()
	d, e := NewDocument(ctx, "original")
	if e != nil {
		t.Fatal(e)
	}
	page := d.Pages()[0]
	frame, e := d.AddLayer(ctx, LayerSpec{Parent: page, Kind: "FRAME", Name: "Frame", Bounds: Bounds{Width: 320, Height: 200}})
	if e != nil {
		t.Fatal(e)
	}
	text, e := d.AddLayer(ctx, LayerSpec{Parent: frame, Kind: "TEXT", Name: "Title", Text: "Original", FontFamily: "DejaVu Sans", FontStyle: "Regular", FontSize: 20, Bounds: Bounds{Width: 140, Height: 40}})
	if e != nil {
		t.Fatal(e)
	}
	shape, e := d.AddLayer(ctx, LayerSpec{Parent: frame, Kind: "RECTANGLE", Name: "Shape", Bounds: Bounds{X: 20, Y: 60, Width: 80, Height: 40}})
	if e != nil {
		t.Fatal(e)
	}
	var raw bytes.Buffer
	if e = d.Write(ctx, &raw); e != nil {
		t.Fatal(e)
	}
	archive, e := OpenArchive(bytes.NewReader(raw.Bytes()), int64(raw.Len()))
	if e != nil {
		t.Fatal(e)
	}
	full, e := OpenDocument(ctx, archive)
	if e != nil {
		t.Fatal(e)
	}
	compact, e := OpenCompactDocument(ctx, archive)
	if e != nil {
		t.Fatal(e)
	}
	initial := compact.CompactStats()
	rollback := errors.New("rollback")
	if e = compact.Edit(func(draft *Document) error {
		if e := draft.Rename(ctx, shape, "temporary"); e != nil {
			return e
		}
		if e := draft.SetText(ctx, text, "temporary"); e != nil {
			return e
		}
		if e := draft.Delete(ctx, shape); e != nil {
			return e
		}
		return rollback
	}); !errors.Is(e, rollback) {
		t.Fatal(e)
	}
	if compact.CompactStats() != initial {
		t.Fatal("failed edit pinned nodes in source")
	}
	n, ok := compact.Node(shape)
	if !ok || n.Name != "Shape" {
		t.Fatal("rollback changed shape")
	}
	n, ok = compact.Node(text)
	if !ok || n.Text != "Original" {
		t.Fatal("rollback changed text")
	}
	var added ID
	for _, doc := range []*Document{full, compact} {
		e = doc.Edit(func(draft *Document) error {
			if e := draft.SetText(ctx, text, "Edited"); e != nil {
				return e
			}
			if e := draft.Rename(ctx, frame, "Renamed"); e != nil {
				return e
			}
			if e := draft.Delete(ctx, shape); e != nil {
				return e
			}
			var err error
			added, err = draft.AddLayer(ctx, LayerSpec{Parent: frame, Kind: "RECTANGLE", Name: "New", Bounds: Bounds{Width: 40, Height: 20}})
			return err
		})
		if e != nil {
			t.Fatal(e)
		}
	}
	if compact.HasNode(shape) || !compact.HasNode(added) || !slices.Equal(full.Nodes(), compact.Nodes()) || !reflect.DeepEqual(full.records, compact.records) {
		t.Fatal("edit overlay differs")
	}
	for _, id := range full.Nodes() {
		a, _ := full.Node(id)
		b, _ := compact.Node(id)
		if !sameDecodedValue(reflect.ValueOf(a), reflect.ValueOf(b)) {
			t.Fatalf("edited node differs %s", id)
		}
	}
	var out bytes.Buffer
	if e = compact.Write(ctx, &out); e != nil {
		t.Fatal(e)
	}
	a, e := OpenArchive(bytes.NewReader(out.Bytes()), int64(out.Len()))
	if e != nil {
		t.Fatal(e)
	}
	reopened, e := OpenDocument(ctx, a)
	if e != nil {
		t.Fatal(e)
	}
	n, _ = reopened.Node(text)
	if n.Text != "Edited" || reopened.HasNode(shape) || !reopened.HasNode(added) {
		t.Fatal("save/reopen lost edit")
	}
	t.Logf("post edit: %+v", compact.CompactStats())
}

func TestCompactParallelPackingMatchesSerial(t *testing.T) {
	prior := runtime.GOMAXPROCS(1)
	defer runtime.GOMAXPROCS(prior)
	for _, name := range []string{"material3", "nuxtui"} {
		t.Run(name, func(t *testing.T) {
			a := openFixture(t, name)
			runtime.GOMAXPROCS(1)
			serial, err := OpenCompactDocument(t.Context(), a)
			if err != nil {
				t.Fatal(err)
			}
			runtime.GOMAXPROCS(4)
			parallel, err := OpenCompactDocument(t.Context(), a)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(serial.order, parallel.order) || !slices.Equal(serial.pages, parallel.pages) || serial.root != parallel.root || serial.nextLocal != parallel.nextLocal {
				t.Fatal("index differs")
			}
			for _, id := range serial.order {
				a, ok := serial.Node(id)
				if !ok {
					t.Fatal(id)
				}
				b, ok := parallel.Node(id)
				if !ok || !sameDecodedValue(reflect.ValueOf(a), reflect.ValueOf(b)) {
					t.Fatal("node differs", id)
				}
			}
			if !reflect.DeepEqual(serial.records, parallel.records) || !reflect.DeepEqual(serial.blobs, parallel.blobs) {
				t.Fatal("record bytes differ")
			}
			if serial.CompactStats().MaterializedNodes != 0 || parallel.CompactStats().MaterializedNodes != 0 {
				t.Fatal("read materialized node")
			}
		})
	}
}

func TestCompactEnumInterningPreservesValues(t *testing.T) {
	i := newCompactInterner()
	a := Node{ID: ID{Local: 1}, Kind: "RECTANGLE", StrokeAlign: "CENTER", StrokeJoin: "MITER", BlendMode: "UNKNOWN_BLEND", LayoutAlign: "STRETCH"}
	b := a
	b.ID.Local = 2
	b.Name = "second"
	first, second := packCompactNode(&a, i), packCompactNode(&b, i)
	if first.enums != second.enums || first.enums == nil {
		t.Fatal("identical enum groups not shared")
	}
	for n, row := range map[*Node]compactNode{&a: first, &b: second} {
		if !sameDecodedValue(reflect.ValueOf(*n), reflect.ValueOf(row.unpack())) {
			t.Fatal("unpack changed value")
		}
	}
	// Bound the interning map even if every row contains a distinct
	// unknown string. Uninterned groups still retain their values.
	for j := 0; j < 5000; j++ {
		n := Node{BooleanOperation: fmt.Sprintf("unknown-%d", j)}
		r := packCompactNode(&n, i)
		if r.unpack().BooleanOperation != n.BooleanOperation {
			t.Fatal(j)
		}
	}
	if len(i.enums) > 4096 {
		t.Fatal("intern table exceeded budget")
	}
}
