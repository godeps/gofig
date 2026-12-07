package codec

import (
	"crypto/sha256"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestNuxtMasterBooleanCannotLeaveArchivedOccurrenceOutlines(t *testing.T) {
	ctx := t.Context()
	archive := openFixture(t, "nuxtui")
	doc, err := OpenDocument(ctx, archive)
	if err != nil {
		t.Fatal(err)
	}
	parent, operand := ID{3766, 259029}, ID{3766, 259030}
	if !slices.Contains(doc.nodes[parent].Children, operand) {
		t.Fatal("missing Nuxt boolean operand")
	}
	// 不同主组件可以有相同的历史 GUID；只有实际指向本源图层的放置才依赖它。
	unusedSymbol := &Node{ID: ID{999999, 1}, Kind: "SYMBOL"}
	unplaced := *doc.nodes[parent]
	unplaced.ID, unplaced.Parent = ID{999999, 2}, unusedSymbol.ID
	if unplaced.OverrideKey == nil {
		t.Fatal("expected a component-level GUID alias")
	}
	doc.nodes[unusedSymbol.ID], doc.nodes[unplaced.ID] = unusedSymbol, &unplaced
	if err := doc.checkPlacedBooleanEdits(ctx, &unplaced); err != nil {
		t.Fatalf("an unrelated component with the same override key blocked the edit: %v", err)
	}
	delete(doc.nodes, unusedSymbol.ID)
	delete(doc.nodes, unplaced.ID)
	before := *doc.nodes[operand]
	indices := []int{before.recordIndex, doc.nodes[parent].recordIndex, doc.nodes[ID{3766, 258980}].recordIndex, doc.nodes[ID{3766, 259133}].recordIndex}
	var bytesBefore [][32]byte
	for _, i := range indices {
		bytesBefore = append(bytesBefore, sha256.Sum256(doc.records[i]))
	}
	check := func(err error) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), parent.String()) || !strings.Contains(err.Error(), "放置轮廓") {
			t.Fatalf("source edit did not identify the dependent placement of %s: %v", parent, err)
		}
		if doc.edited || len(doc.dirtyBooleans) != 0 || doc.nodes[operand].Transform != before.Transform {
			t.Fatal("rejected source edit changed the document")
		}
		for j, i := range indices {
			if sha256.Sum256(doc.records[i]) != bytesBefore[j] {
				t.Fatal("rejected source edit changed an archive record")
			}
		}
	}
	x := before.Transform[2] + 1
	check(doc.SetGeometry(ctx, operand, GeometryChange{X: &x}))
	operation := "XOR"
	if doc.nodes[parent].BooleanOperation == operation {
		operation = "UNION"
	}
	check(doc.SetBooleanOperation(ctx, parent, operation))
	check(doc.Delete(ctx, operand))
	// 导出、预览及保存共享的快照入口也必须拒绝尚未核验的过期结果。
	doc.invalidateBoolean(parent)
	if _, err := doc.ResolvedBooleanEdits(ctx); err == nil || !strings.Contains(err.Error(), parent.String()) {
		t.Fatalf("snapshot accepted stale source boolean %s: %v", parent, err)
	}
	delete(doc.dirtyBooleans, parent)
	out := sha256.New()
	if err := doc.Write(ctx, out); err != nil {
		t.Fatal(err)
	}
	original := sha256.New()
	if _, err := io.Copy(original, io.NewSectionReader(archive.source, 0, archive.size)); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(out.Sum(nil), original.Sum(nil)) {
		t.Fatal("rejected source edits changed the saved FIG")
	}
	// 改名和调整透明度保留操作数的几何。
	if err := doc.Rename(ctx, operand, "Renamed operand"); err != nil {
		t.Fatal(err)
	}
	opacity := float32(.65)
	if err := doc.SetGeometry(ctx, operand, GeometryChange{Opacity: &opacity}); err != nil {
		t.Fatal(err)
	}
	if len(doc.dirtyBooleans) != 0 {
		t.Fatal("presentation-only edit invalidated a placed outline")
	}
	f, err := os.Create(filepath.Join(t.TempDir(), "renamed.fig"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := doc.Write(ctx, f); err != nil {
		t.Fatal(err)
	}
	info, err := f.Stat()
	if err != nil {
		t.Fatal(err)
	}
	saved, err := OpenArchive(f, info.Size())
	if err != nil {
		t.Fatal(err)
	}
	doc = nil
	doc, err = OpenDocument(ctx, saved)
	if err != nil {
		t.Fatal(err)
	}
	if n := doc.nodes[operand]; n.Name != "Renamed operand" || n.Opacity != opacity {
		t.Fatal("valid edit did not survive reopening")
	}
	for _, id := range []ID{parent, {3766, 258980}, {3766, 259133}} {
		i := doc.nodes[id].recordIndex
		if n := slices.Index(indices, i); n < 0 || sha256.Sum256(doc.records[i]) != bytesBefore[n] {
			t.Fatal("valid edit rewrote independent placement geometry", id)
		}
	}
}
