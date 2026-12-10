package design

import (
	"archive/zip"
	"bytes"
	"encoding/json/v2"
	"io"
	"reflect"
	"slices"
	"testing"
)

func TestIndexedArchiveRoundTripAndScopedLookup(t *testing.T) {
	ctx := t.Context()
	d := packedFixture(t, 12000)
	var buf, again bytes.Buffer
	if e := d.WriteIndexedArchive(ctx, &buf); e != nil {
		t.Fatal(e)
	}
	if e := d.WriteIndexedArchive(ctx, &again); e != nil || !bytes.Equal(buf.Bytes(), again.Bytes()) {
		t.Fatal("indexed output not deterministic", e)
	}
	z, e := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if e != nil {
		t.Fatal(e)
	}
	index, e := readArchiveIndex(ctx, z.File)
	if e != nil || index.ArchiveVersion != 3 || index.BlockCount < 2 {
		t.Fatalf("invalid index %+v %v", index, e)
	}
	reopened, e := OpenArchive(ctx, bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if e != nil {
		t.Fatal(e)
	}
	a, e := d.Revision(ctx)
	if e != nil {
		t.Fatal(e)
	}
	b, e := reopened.Revision(ctx)
	if e != nil || a != b {
		t.Fatal("logical revision differs", e)
	}
	ids := keys(d.nodes)
	slices.Sort(ids)
	for _, id := range []string{ids[0], ids[len(ids)/2], ids[len(ids)-1]} {
		n, ok, e := LookupArchiveRecord(ctx, bytes.NewReader(buf.Bytes()), int64(buf.Len()), id)
		if e != nil || !ok || !reflect.DeepEqual(n, d.nodes[id]) {
			t.Fatal("indexed node differs", id, e)
		}
	}
	if _, ok, e := LookupArchiveRecord(ctx, bytes.NewReader(buf.Bytes()), int64(buf.Len()), "ffffffffffffffffffffffffffffffff"); e != nil || ok {
		t.Fatal("absent lookup differs", e)
	}
	// Index digest is verified against the selected block and full open.
	target := index.Ranges[0].First
	index.Ranges[0].SHA256 = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	badIndex, e := json.Marshal(index)
	if e != nil {
		t.Fatal(e)
	}
	var bad bytes.Buffer
	zw := zip.NewWriter(&bad)
	for _, f := range z.File {
		w, e := zw.CreateHeader(&zip.FileHeader{Name: f.Name, Method: zip.Store})
		if e != nil {
			t.Fatal(e)
		}
		if f.Name == packedIndexName {
			_, e = w.Write(badIndex)
		} else {
			r, err := f.Open()
			if err != nil {
				t.Fatal(err)
			}
			_, e = io.Copy(w, r)
			r.Close()
		}
		if e != nil {
			t.Fatal(e)
		}
	}
	if e = zw.Close(); e != nil {
		t.Fatal(e)
	}
	if _, _, e = LookupArchiveRecord(ctx, bytes.NewReader(bad.Bytes()), int64(bad.Len()), target); e == nil {
		t.Fatal("bad digest accepted")
	}
	if _, e = OpenArchive(ctx, bytes.NewReader(bad.Bytes()), int64(bad.Len())); e == nil {
		t.Fatal("bad digest accepted by full open")
	}
	t.Logf("nodes=%d blocks=%d index bytes=%d archive bytes=%d", index.NodeCount, index.BlockCount, len(badIndex), buf.Len())
}
func BenchmarkIndexedLookup(b *testing.B) {
	ctx := b.Context()
	d := packedFixture(b, 40000)
	ids := keys(d.nodes)
	slices.Sort(ids)
	id := ids[len(ids)/2]
	var v2, v3 bytes.Buffer
	if e := d.WriteArchive(ctx, &v2); e != nil {
		b.Fatal(e)
	}
	if e := d.WriteIndexedArchive(ctx, &v3); e != nil {
		b.Fatal(e)
	}
	for _, c := range []struct {
		name string
		data []byte
	}{{"v2", v2.Bytes()}, {"v3", v3.Bytes()}} {
		b.Run(c.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				n, ok, e := LookupArchiveRecord(ctx, bytes.NewReader(c.data), int64(len(c.data)), id)
				if e != nil || !ok || n.ID != id {
					b.Fatal("lookup", e)
				}
			}
		})
	}
}
