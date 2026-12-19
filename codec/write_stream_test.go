package codec

import (
	"bytes"
	"context"
	"errors"
	"io"
	"slices"
	"testing"
)

func TestStreamedEditMatchesBufferedCanvasAndPreservesResources(t *testing.T) {
	ctx := t.Context()
	doc, err := OpenDocument(ctx, openFixture(t, "gold-preview"))
	if err != nil {
		t.Fatal(err)
	}
	if err := doc.Rename(ctx, doc.Pages()[0], "streamed source"); err != nil {
		t.Fatal(err)
	}
	doc.blobs = append(doc.blobs, []byte{1, 3, 5, 7})
	doc.assets = map[string][]byte{"images/new-test": {9, 7, 5}}
	var expected, streamed bytes.Buffer
	if err := doc.writeEdited(ctx, &expected); err != nil {
		t.Fatal(err)
	}
	if err := doc.writeEditedStream(ctx, &streamed); err != nil {
		t.Fatal(err)
	}
	decode := func(b *bytes.Buffer) (*Archive, *Canvas) {
		t.Helper()
		a, err := OpenArchive(bytes.NewReader(b.Bytes()), int64(b.Len()))
		if err != nil {
			t.Fatal(err)
		}
		c, err := a.ReadCanvas(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return a, c
	}
	ref, before := decode(&expected)
	got, after := decode(&streamed)
	if !bytes.Equal(before.Data, after.Data) || before.Kind != after.Kind || before.Version != after.Version ||
		!bytes.Equal(before.schemaDeflated, after.schemaDeflated) || !slices.EqualFunc(before.extraChunks, after.extraChunks, bytes.Equal) ||
		len(ref.members) != len(got.members) || ref.zip.Comment != got.zip.Comment {
		t.Fatal("streamed canvas or archive layout differs from normal encoding")
	}
	for name, original := range ref.members {
		if original == ref.canvas {
			continue
		}
		member := got.members[name]
		if member == nil || original.FileHeader.CRC32 != member.FileHeader.CRC32 || original.Method != member.Method {
			t.Fatalf("source member changed: %s", name)
		}
		x, err := original.OpenRaw()
		if err != nil {
			t.Fatal(err)
		}
		y, err := member.OpenRaw()
		if err != nil {
			t.Fatal(err)
		}
		a, e := io.ReadAll(x)
		b, f := io.ReadAll(y)
		if e != nil || f != nil || !bytes.Equal(a, b) {
			t.Fatalf("source compressed bytes changed: %s", name)
		}
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if err := doc.writeEditedStream(canceled, io.Discard); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation lost: %v", err)
	}
	for _, bad := range [][]byte{{255}, append(bytes.Clone(doc.records[0]), 0)} {
		if _, _, err := doc.message.RewriteRecordArrays(ctx, doc.canvas.Data, map[string][][]byte{"nodeChanges": {bad}}); err == nil {
			t.Fatal("invalid replacement record accepted")
		}
	}
}

func TestRepackSourcePreservesEditedWire(t *testing.T) {
	ctx := t.Context()
	d, e := OpenCompactDocument(ctx, openFixture(t, "gold-preview"))
	if e != nil {
		t.Fatal(e)
	}
	if ok, e := d.RepackSource(ctx); e != nil || ok {
		t.Fatal(ok, e)
	}
	id := d.Pages()[0]
	if e = d.Rename(ctx, id, "first"); e != nil {
		t.Fatal(e)
	}
	d.blobs = append(d.blobs, []byte{3, 5, 7})
	original := d.canvas
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, e = d.RepackSource(cancelled); !errors.Is(e, context.Canceled) || d.canvas != original {
		t.Fatal("cancelled repack published")
	}
	var before, after bytes.Buffer
	if e = d.Write(ctx, &before); e != nil {
		t.Fatal(e)
	}
	for range 2 {
		if ok, e := d.RepackSource(ctx); e != nil || !ok {
			t.Fatal(ok, e)
		}
	}
	if e = d.Write(ctx, &after); e != nil {
		t.Fatal(e)
	}
	decode := func(b *bytes.Buffer) []byte {
		a, e := OpenArchive(bytes.NewReader(b.Bytes()), int64(b.Len()))
		if e != nil {
			t.Fatal(e)
		}
		c, e := a.ReadCanvas(ctx)
		if e != nil {
			t.Fatal(e)
		}
		return c.Data
	}
	if !bytes.Equal(decode(&before), decode(&after)) {
		t.Fatal("repacking changed wire data")
	}
	if e = d.Rename(ctx, id, "second"); e != nil {
		t.Fatal(e)
	}
	if e = d.Write(ctx, io.Discard); e != nil {
		t.Fatal(e)
	}
}
