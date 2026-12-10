package design

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

func fixture(t *testing.T) (*Document, string) {
	t.Helper()
	d, e := New("Page")
	if e != nil {
		t.Fatal(e)
	}
	p := d.Pages()[0].ID
	id, e := d.Add(Node{Type: "TEXT", Parent: p, Name: "Title", Text: "First", Font: "Noto Sans SC", FontStyle: "Regular", FontSize: 20, Width: 100, Height: 40})
	if e != nil {
		t.Fatal(e)
	}
	var imageBytes bytes.Buffer
	if e = png.Encode(&imageBytes, image.NewRGBA(image.Rect(0, 0, 8, 8))); e != nil {
		t.Fatal(e)
	}
	key, e := d.AddAsset(imageBytes.Bytes())
	if e != nil {
		t.Fatal(e)
	}
	key2, e := d.AddAsset(imageBytes.Bytes())
	if e != nil || key2 != key {
		t.Fatal("asset dedup", e)
	}
	if _, e = d.Add(Node{Type: "RECTANGLE", Parent: p, Name: "Image", Width: 100, Height: 100, Image: key}); e != nil {
		t.Fatal(e)
	}
	return d, id
}
func cloneFixture(t *testing.T, d *Document) *Document {
	t.Helper()
	var b bytes.Buffer
	if e := d.WriteArchive(t.Context(), &b); e != nil {
		t.Fatal(e)
	}
	c, e := OpenArchive(t.Context(), bytes.NewReader(b.Bytes()), int64(b.Len()))
	if e != nil {
		t.Fatal(e)
	}
	return c
}
func TestNativeStorageAndTransactions(t *testing.T) {
	ctx := t.Context()
	d, id := fixture(t)
	var a, b bytes.Buffer
	if e := d.WriteArchive(ctx, &a); e != nil {
		t.Fatal(e)
	}
	if e := d.WriteArchive(ctx, &b); e != nil || !bytes.Equal(a.Bytes(), b.Bytes()) {
		t.Fatal("nondeterministic archive", e)
	}
	dest := filepath.Join(t.TempDir(), "example.gofig")
	if e := d.SaveDirectory(ctx, dest); e != nil {
		t.Fatal(e)
	}
	if e := d.SaveDirectory(ctx, dest); e == nil {
		t.Fatal("overwrote existing directory")
	}
	reopened, e := OpenDirectory(ctx, dest)
	if e != nil {
		t.Fatal(e)
	}
	x, e := d.Revision(ctx)
	if e != nil {
		t.Fatal(e)
	}
	y, e := reopened.Revision(ctx)
	if e != nil || x != y {
		t.Fatal("directory revision differs", e)
	}
	rollback := errors.New("rollback")
	e = d.Edit(ctx, func(d *Document) error {
		n, _ := d.Node(id)
		n.Text = "Failed"
		if e := d.Update(n); e != nil {
			return e
		}
		return rollback
	})
	if !errors.Is(e, rollback) {
		t.Fatal(e)
	}
	n, _ := d.Node(id)
	if n.Text != "First" {
		t.Fatal("failed transaction changed source")
	}
	if e = d.Edit(ctx, func(d *Document) error { n, _ := d.Node(id); n.Text = "Second"; return d.Update(n) }); e != nil {
		t.Fatal(e)
	}
	n, _ = d.Node(id)
	if n.Text != "Second" {
		t.Fatal("edit failed")
	}
	// Tampering with a content-addressed asset must be detected.
	for k := range d.assets {
		if e = os.WriteFile(filepath.Join(dest, filepath.FromSlash(assetPath(k))), []byte("tampered"), 0600); e != nil {
			t.Fatal(e)
		}
	}
	if _, e = OpenDirectory(ctx, dest); e == nil {
		t.Fatal("accepted corrupt asset")
	}
}
func TestSemanticMerge(t *testing.T) {
	ctx := t.Context()
	base, id := fixture(t)
	ours := cloneFixture(t, base)
	theirs := cloneFixture(t, base)
	n, _ := ours.Node(id)
	n.Name = "Renamed"
	if e := ours.Update(n); e != nil {
		t.Fatal(e)
	}
	n, _ = theirs.Node(id)
	n.Text = "Their text"
	if e := theirs.Update(n); e != nil {
		t.Fatal(e)
	}
	for _, d := range []*Document{ours, theirs} {
		if _, e := d.Add(Node{Type: "FRAME", Parent: d.Pages()[0].ID, Width: 20, Height: 30}); e != nil {
			t.Fatal(e)
		}
	}
	merged, conflicts, e := Merge(ctx, base, ours, theirs, nil)
	if e != nil || len(conflicts) != 0 || merged == nil {
		t.Fatalf("independent merge: %v %+v", e, conflicts)
	}
	n, _ = merged.Node(id)
	if n.Name != "Renamed" || n.Text != "Their text" || merged.NodeCount() != base.NodeCount()+2 {
		t.Fatal("lost independent edits")
	}
	diff, e := Diff(ctx, base, merged)
	if e != nil || len(diff.Changes) != 3 {
		t.Fatalf("diff: %+v %v", diff, e)
	}
	n, _ = ours.Node(id)
	n.Text = "Our text"
	if e = ours.Update(n); e != nil {
		t.Fatal(e)
	}
	merged, conflicts, e = Merge(ctx, base, ours, theirs, nil)
	if e != nil || merged != nil || len(conflicts) != 1 || conflicts[0].Field != "text" {
		t.Fatalf("conflict: %+v %v", conflicts, e)
	}
	merged, conflicts, e = Merge(ctx, base, ours, theirs, map[string]string{id + ".text": "ours"})
	if e != nil || len(conflicts) != 0 {
		t.Fatal("resolution", e)
	}
	n, _ = merged.Node(id)
	if n.Text != "Our text" {
		t.Fatal("resolution ignored")
	}
}
func BenchmarkNativeSmall(b *testing.B) {
	ctx := context.Background()
	d, e := New("Page")
	if e != nil {
		b.Fatal(e)
	}
	page := d.Pages()[0].ID
	for i := 0; i < 100; i++ {
		if _, e = d.Add(Node{Type: "RECTANGLE", Parent: page, Width: 20, Height: 20}); e != nil {
			b.Fatal(e)
		}
	}
	var raw bytes.Buffer
	if e = d.WriteArchive(ctx, &raw); e != nil {
		b.Fatal(e)
	}
	b.ReportAllocs()
	for b.Loop() {
		if _, e = OpenArchive(ctx, bytes.NewReader(raw.Bytes()), int64(raw.Len())); e != nil {
			b.Fatal(e)
		}
	}
}
