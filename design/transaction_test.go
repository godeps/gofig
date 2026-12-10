package design

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestIncrementalDirectoryAndRecovery(t *testing.T) {
	ctx := t.Context()
	base, id := fixture(t)
	dir := filepath.Join(t.TempDir(), "project.gofig")
	if e := base.SaveDirectory(ctx, dir); e != nil {
		t.Fatal(e)
	}
	rev, e := base.Revision(ctx)
	if e != nil {
		t.Fatal(e)
	}
	other := ""
	for _, n := range base.Nodes() {
		if n.ID != id && n.Type == "RECTANGLE" {
			other = n.ID
			break
		}
	}
	otherPath := filepath.Join(dir, filepath.FromSlash(recordPath(other)))
	before, e := os.Stat(otherPath)
	if e != nil {
		t.Fatal(e)
	}
	modified := cloneFixture(t, base)
	n, _ := modified.Node(id)
	n.Text = "In-place"
	if e = modified.Update(n); e != nil {
		t.Fatal(e)
	}
	count, e := UpdateDirectory(ctx, dir, rev, modified)
	if e != nil || count != 1 {
		t.Fatalf("incremental files=%d, error=%v", count, e)
	}
	after, e := os.Stat(otherPath)
	if e != nil || !after.ModTime().Equal(before.ModTime()) {
		t.Fatal("unrelated record rewritten", e)
	}
	actual, e := OpenDirectory(ctx, dir)
	if e != nil {
		t.Fatal(e)
	}
	got, e := actual.Revision(ctx)
	if e != nil {
		t.Fatal(e)
	}
	want, e := modified.Revision(ctx)
	if e != nil || got != want {
		t.Fatal("unexpected revision", e)
	}
	if _, e = UpdateDirectory(ctx, dir, rev, base); !errors.Is(e, ErrRevisionConflict) {
		t.Fatalf("stale update: %v", e)
	}

	// Simulate termination after the prepared journal has been published
	// and the first record replaced, but before commit.
	root, e := os.OpenRoot(dir)
	if e != nil {
		t.Fatal(e)
	}
	defer root.Close()
	if e = root.Mkdir(txnDir, 0700); e != nil {
		t.Fatal(e)
	}
	record := recordPath(id)
	old, e := root.ReadFile(record)
	if e != nil {
		t.Fatal(e)
	}
	n.Text = "Interrupted"
	newBytes, e := canonical(n)
	if e != nil {
		t.Fatal(e)
	}
	if e = rootWrite(root, backupPath(0, "old"), old); e != nil {
		t.Fatal(e)
	}
	if e = rootWrite(root, backupPath(0, "new"), newBytes); e != nil {
		t.Fatal(e)
	}
	j := journal{Version: 1, Phase: "prepared", Entries: []journalEntry{{Name: record, HadOld: true, HasNew: true, OldHash: sha(old), NewHash: sha(newBytes)}}}
	if e = writeJournal(root, j); e != nil {
		t.Fatal(e)
	}
	if e = replay(root, j, false); e != nil {
		t.Fatal(e)
	}
	if _, e = OpenDirectory(ctx, dir); !errors.Is(e, ErrBusy) {
		t.Fatalf("read interrupted state: %v", e)
	}
	if e = RecoverDirectory(ctx, dir); e != nil {
		t.Fatal(e)
	}
	restored, e := root.ReadFile(record)
	if e != nil || !bytes.Equal(restored, old) {
		t.Fatal("rollback did not restore exact bytes", e)
	}
	reopened, e := OpenDirectory(ctx, dir)
	if e != nil {
		t.Fatal(e)
	}
	afterRevision, e := reopened.Revision(ctx)
	if e != nil || afterRevision != want {
		t.Fatal("recovery changed logical revision", e)
	}
}
