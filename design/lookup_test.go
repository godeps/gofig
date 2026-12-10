package design

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestLookupRecordMatchesFullRead(t *testing.T) {
	ctx := t.Context()
	d := packedFixture(t, 10000)
	ids := d.Nodes()
	target := ids[len(ids)/2]
	var legacy, packed bytes.Buffer
	if e := d.WriteLegacyArchive(ctx, &legacy); e != nil {
		t.Fatal(e)
	}
	if e := d.WriteArchive(ctx, &packed); e != nil {
		t.Fatal(e)
	}
	for name, raw := range map[string][]byte{"legacy": legacy.Bytes(), "packed": packed.Bytes()} {
		t.Run(name, func(t *testing.T) {
			got, ok, e := LookupArchiveRecord(ctx, bytes.NewReader(raw), int64(len(raw)), target.ID)
			if e != nil || !ok || !reflect.DeepEqual(got, target) {
				t.Fatalf("lookup mismatch %+v %v", got, e)
			}
		})
	}
	dir := filepath.Join(t.TempDir(), "native.gofig")
	if e := d.SaveDirectory(ctx, dir); e != nil {
		t.Fatal(e)
	}
	got, ok, e := LookupRecord(ctx, dir, target.ID)
	if e != nil || !ok || !reflect.DeepEqual(got, target) {
		t.Fatalf("directory lookup mismatch %v", e)
	}
	if e = os.Mkdir(filepath.Join(dir, txnDir), 0700); e != nil {
		t.Fatal(e)
	}
	if _, _, e = LookupRecord(ctx, dir, target.ID); e != ErrBusy {
		t.Fatalf("active transaction accepted: %v", e)
	}
	if e = os.Remove(filepath.Join(dir, txnDir)); e != nil {
		t.Fatal(e)
	}
	if _, _, e = LookupRecord(ctx, dir, "../../manifest.json"); e == nil {
		t.Fatal("invalid ID accepted")
	}
	if _, _, e = LookupRecord(ctx, dir, "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"); e != nil {
		t.Fatal(e)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, _, e = LookupRecord(cancelled, dir, target.ID); e == nil {
		t.Fatal("cancelled lookup accepted")
	}
}
func TestLookupScopeDoesNotClaimWholeValidation(t *testing.T) {
	ctx := t.Context()
	d, id := fixture(t)
	dir := filepath.Join(t.TempDir(), "project.gofig")
	if e := d.SaveDirectory(ctx, dir); e != nil {
		t.Fatal(e)
	}
	for key := range d.assets {
		// Unrelated asset corruption is outside the explicitly scoped lookup.
		if e := os.WriteFile(filepath.Join(dir, filepath.FromSlash(assetPath(key))), []byte("invalid"), 0600); e != nil {
			t.Fatal(e)
		}
	}
	if _, ok, e := LookupRecord(ctx, dir, id); e != nil || !ok {
		t.Fatalf("selected read failed: %v", e)
	}
	if _, e := OpenDirectory(ctx, dir); e == nil {
		t.Fatal("full open accepted corrupt asset")
	}
}
func nestedFixture(tb testing.TB, chains, depth int) *Document {
	tb.Helper()
	d, e := New("Deep")
	if e != nil {
		tb.Fatal(e)
	}
	page := d.Pages()[0].ID
	for i := 0; i < chains; i++ {
		parent := page
		for j := 0; j < depth; j++ {
			parent, e = d.Add(Node{Type: "FRAME", Parent: parent, Name: fmt.Sprintf("%d/%d", i, j), Width: 20, Height: 20})
			if e != nil {
				tb.Fatal(e)
			}
		}
	}
	return d
}
func TestValidationDepthMemo(t *testing.T) {
	d := nestedFixture(t, 2, MaxDepth)
	if e := d.Validate(t.Context()); e != nil {
		t.Fatal(e)
	}
	var leaf Node
	for _, n := range d.nodes {
		if n.Name == fmt.Sprintf("0/%d", MaxDepth-1) {
			leaf = n
		}
	}
	if leaf.ID == "" {
		t.Fatal("missing leaf")
	}
	extra, e := newID()
	if e != nil {
		t.Fatal(e)
	}
	d.nodes[extra] = Node{ID: extra, Type: "FRAME", Parent: leaf.ID, Name: "Too deep"}
	if e = d.Validate(t.Context()); e == nil {
		t.Fatal("depth overflow accepted")
	}
	delete(d.nodes, extra)
	leaf.Parent = leaf.ID
	d.nodes[leaf.ID] = leaf
	if e = d.Validate(t.Context()); e == nil {
		t.Fatal("cycle accepted")
	}
}
func BenchmarkNativeLookup(b *testing.B) {
	d := packedFixture(b, 10000)
	target := d.Nodes()[5000].ID
	ctx := context.Background()
	var packed bytes.Buffer
	if e := d.WriteArchive(ctx, &packed); e != nil {
		b.Fatal(e)
	}
	dir := filepath.Join(b.TempDir(), "project.gofig")
	if e := d.SaveDirectory(ctx, dir); e != nil {
		b.Fatal(e)
	}
	for _, mode := range []string{"directory/full", "directory/lookup", "archive/full", "archive/lookup"} {
		b.Run(mode, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				var e error
				switch mode {
				case "directory/full":
					_, e = OpenDirectory(ctx, dir)
				case "directory/lookup":
					_, _, e = LookupRecord(ctx, dir, target)
				case "archive/full":
					_, e = OpenArchive(ctx, bytes.NewReader(packed.Bytes()), int64(packed.Len()))
				case "archive/lookup":
					_, _, e = LookupArchiveRecord(ctx, bytes.NewReader(packed.Bytes()), int64(packed.Len()), target)
				}
				if e != nil {
					b.Fatal(e)
				}
			}
		})
	}
}
func BenchmarkNativeValidateDeep(b *testing.B) {
	d := nestedFixture(b, 100, 100)
	ctx := context.Background()
	b.ReportAllocs()
	for b.Loop() {
		if e := d.Validate(ctx); e != nil {
			b.Fatal(e)
		}
	}
}
