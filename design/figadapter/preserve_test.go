package figadapter

import (
	"bytes"
	"encoding/json/v2"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/godeps/gofig/codec"
	"github.com/godeps/gofig/design"
)

func openSource(t *testing.T, name string) *codec.Document {
	t.Helper()
	f, e := os.Open(filepath.Join("..", "..", "testdata", "fixtures", name+".fig"))
	if os.IsNotExist(e) {
		t.Skip("optional fixture missing")
	}
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { f.Close() })
	s, e := f.Stat()
	if e != nil {
		t.Fatal(e)
	}
	a, e := codec.OpenArchive(f, s.Size())
	if e != nil {
		t.Fatal(e)
	}
	d, e := codec.OpenDocument(t.Context(), a)
	if e != nil {
		t.Fatal(e)
	}
	return d
}
func reopenFIG(t *testing.T, d *codec.Document) *codec.Document {
	t.Helper()
	var b bytes.Buffer
	if e := d.Write(t.Context(), &b); e != nil {
		t.Fatal(e)
	}
	a, e := codec.OpenArchive(bytes.NewReader(b.Bytes()), int64(b.Len()))
	if e != nil {
		t.Fatal(e)
	}
	r, e := codec.OpenDocument(t.Context(), a)
	if e != nil {
		t.Fatal(e)
	}
	return r
}
func TestPreservingComplexRoundTrip(t *testing.T) {
	for _, name := range []string{"slots", "gold-preview", "material3", "nuxtui"} {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			source := openSource(t, name)
			original, e := source.CaptureSourceParts(ctx)
			if e != nil {
				t.Fatal(e)
			}
			fingerprint := "a5a5a5a5a5a5a5a5a5a5a5a5a5a5a5a5a5a5a5a5a5a5a5a5a5a5a5a5a5a5a5a5"
			native, report, e := ImportPreserving(ctx, source, fingerprint)
			if e != nil {
				t.Fatal(e)
			}
			if !native.HasCompatibility() || !report.SourcePreserved || report.SourceRecordCount != len(original.Records) {
				t.Fatal("source capture not reported")
			}
			var encoded bytes.Buffer
			if e = native.WriteArchive(ctx, &encoded); e != nil {
				t.Fatal(e)
			}
			native, e = design.OpenArchive(ctx, bytes.NewReader(encoded.Bytes()), int64(encoded.Len()))
			if e != nil {
				t.Fatal(e)
			}
			rebuilt, _, e := Project(ctx, native, false)
			if e != nil {
				t.Fatal(e)
			}
			roundTrip, e := reopenFIG(t, rebuilt).CaptureSourceParts(ctx)
			if e != nil {
				t.Fatal(e)
			}
			if !reflect.DeepEqual(original, roundTrip) {
				t.Fatal("source records, skeleton, schema or resources changed")
			}
			t.Logf("%d records, %d native nodes, %d native archive bytes", len(original.Records), native.NodeCount(), encoded.Len())
			if name != "gold-preview" {
				return
			}
			// Rename only one actual FIG record. Its other encoded fields and all
			// other records must survive the native save and export unchanged.
			id := codec.ID{Session: 1, Local: 36}
			target := identity(fingerprint + ":" + id.String())
			node, ok := native.Node(target)
			if !ok {
				t.Fatal("target missing")
			}
			node.Name = "Renamed by GoFig"
			if e = native.Update(node); e != nil {
				t.Fatal(e)
			}
			invalid := node
			invalid.Width++
			if e = native.Update(invalid); e == nil {
				t.Fatal("unsupported geometry edit accepted")
			}
			rebuilt, _, e = Project(ctx, native, false)
			if e != nil {
				t.Fatal(e)
			}
			actual := reopenFIG(t, rebuilt)
			updated, ok := actual.Node(id)
			if !ok || updated.Name != node.Name {
				t.Fatal("rename was not applied")
			}
			next, e := actual.CaptureSourceParts(ctx)
			if e != nil {
				t.Fatal(e)
			}
			count := 0
			for i, v := range original.Records {
				if !bytes.Equal(v, next.Records[i]) {
					count++
				}
			}
			if count != 1 {
				t.Fatalf("expected exactly one changed raw record, got %d", count)
			}
			if !bytes.Equal(original.Skeleton, next.Skeleton) || !reflect.DeepEqual(original.Members, next.Members) {
				t.Fatal("source metadata or assets changed")
			}
			var meta map[string]any
			if e = json.Unmarshal(node.Extensions["figOrigin"], &meta); e != nil || meta["id"] != id.String() {
				t.Fatal("lost original identity")
			}
		})
	}
}

// A source-backed project keeps stable native IDs while using the checked
// codec to write explicit geometry, text and newly added native layers.
func TestSourceBackedEditingAndMerge(t *testing.T) {
	ctx := t.Context()
	source, e := codec.NewDocument(ctx, "Source")
	if e != nil {
		t.Fatal(e)
	}
	page := source.Pages()[0]
	rectangle, e := source.AddLayer(ctx, codec.LayerSpec{Parent: page, Kind: "RECTANGLE", Name: "Shape", Bounds: codec.Bounds{Width: 80, Height: 40}})
	if e != nil {
		t.Fatal(e)
	}
	text, e := source.AddLayer(ctx, codec.LayerSpec{Parent: page, Kind: "TEXT", Name: "Title", Text: "Original", FontFamily: "DejaVu Sans", FontStyle: "Regular", FontSize: 18, Bounds: codec.Bounds{Width: 100, Height: 30}})
	if e != nil {
		t.Fatal(e)
	}
	source = reopenFIG(t, source)
	fingerprint := "b6b6b6b6b6b6b6b6b6b6b6b6b6b6b6b6b6b6b6b6b6b6b6b6b6b6b6b6b6b6b6b6"
	d, _, e := ImportPreserving(ctx, source, fingerprint)
	if e != nil {
		t.Fatal(e)
	}
	dir := filepath.Join(t.TempDir(), "base.gofig")
	if e = d.SaveDirectory(ctx, dir); e != nil {
		t.Fatal(e)
	}
	ours, e := design.OpenDirectory(ctx, dir)
	if e != nil {
		t.Fatal(e)
	}
	theirs, e := design.OpenDirectory(ctx, dir)
	if e != nil {
		t.Fatal(e)
	}
	rid, tid, pid := identity(fingerprint+":"+rectangle.String()), identity(fingerprint+":"+text.String()), identity(fingerprint+":"+page.String())
	shape, _ := ours.Node(rid)
	shape.X = 12
	shape.Width = 96
	shape.Fill = &design.Color{R: .2, G: .4, B: .6, A: 1}
	if e = ours.Update(shape); e != nil {
		t.Fatal(e)
	}
	title, _ := theirs.Node(tid)
	title.Text = "Updated"
	if e = theirs.Update(title); e != nil {
		t.Fatal(e)
	}
	one, e := ours.Add(design.Node{Type: "RECTANGLE", Parent: pid, Name: "New A", X: 10, Y: 100, Width: 40, Height: 40})
	if e != nil {
		t.Fatal(e)
	}
	two, e := theirs.Add(design.Node{Type: "RECTANGLE", Parent: pid, Name: "New B", X: 60, Y: 100, Width: 40, Height: 40})
	if e != nil {
		t.Fatal(e)
	}
	if one == two {
		t.Fatal("stable IDs collided")
	}
	merged, conflicts, e := design.Merge(ctx, d, ours, theirs, nil)
	if e != nil || len(conflicts) != 0 {
		t.Fatalf("merge %v %+v", e, conflicts)
	}
	projected, report, e := Project(ctx, merged, false)
	if e != nil {
		t.Fatal(e)
	}
	n, _ := projected.Node(rectangle)
	if n.Width != 96 || n.Transform[2] != 12 {
		t.Fatalf("geometry not applied: %+v", n)
	}
	fills, e := projected.Fills(ctx, rectangle)
	if e != nil || len(fills) != 1 || fills[0].Color.G != .4 {
		t.Fatalf("fill not applied: %+v %v", fills, e)
	}
	n, _ = projected.Node(text)
	if n.Text != "Updated" {
		t.Fatal("text not applied")
	}
	for _, id := range []string{one, two} {
		mapped, ok := report.ResolveNativeID(id)
		if !ok {
			t.Fatal("new native ID has no FIG mapping")
		}
		figID, e := codec.ParseID(mapped)
		if e != nil {
			t.Fatal(e)
		}
		if _, ok = projected.Node(figID); !ok {
			t.Fatal("new layer missing")
		}
	}
	// A source-backed in-place transaction leaves all compatibility fragments unchanged.
	rev, e := d.Revision(ctx)
	if e != nil {
		t.Fatal(e)
	}
	count, e := design.UpdateDirectory(ctx, dir, rev, ours)
	if e != nil || count != 2 {
		t.Fatalf("incremental update: %d %v", count, e)
	}
	reopened, e := design.OpenDirectory(ctx, dir)
	if e != nil {
		t.Fatal(e)
	}
	if _, _, e = Project(ctx, reopened, false); e != nil {
		t.Fatal(e)
	}
	if e = ours.Delete(rid); e == nil {
		t.Fatal("unsafe source record removal accepted")
	}
}
