package codec

import (
	"bytes"
	"testing"
)

func TestSourcePartsRoundTrip(t *testing.T) {
	for _, name := range []string{"slots", "gold-preview", "material3"} {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			archive := openFixture(t, name)
			source, e := OpenDocument(ctx, archive)
			if e != nil {
				t.Fatal(e)
			}
			parts, e := source.CaptureSourceParts(ctx)
			if e != nil {
				t.Fatal(e)
			}
			var rebuilt bytes.Buffer
			if e = WriteSourceParts(ctx, parts, &rebuilt); e != nil {
				t.Fatal(e)
			}
			a, e := OpenArchive(bytes.NewReader(rebuilt.Bytes()), int64(rebuilt.Len()))
			if e != nil {
				t.Fatal(e)
			}
			c, e := a.ReadCanvas(ctx)
			if e != nil {
				t.Fatal(e)
			}
			original, e := archive.ReadCanvas(ctx)
			if e != nil {
				t.Fatal(e)
			}
			if c.Kind != original.Kind || c.Version != original.Version || !bytes.Equal(c.Schema, original.Schema) || !bytes.Equal(c.Data, original.Data) {
				t.Fatal("source canvas content differs")
			}
			if len(c.extraChunks) != len(original.extraChunks) {
				t.Fatal("extra chunk count differs")
			}
			for i, b := range c.extraChunks {
				if !bytes.Equal(b, original.extraChunks[i]) {
					t.Fatal("extra chunk content differs")
				}
			}
			for _, member := range parts.Members {
				data, e := a.ReadMember(ctx, member.Name)
				if e != nil || !bytes.Equal(data, member.Data) {
					t.Fatalf("archive member mismatch: %s, %v", member.Name, e)
				}
			}
			reopened, e := OpenDocument(ctx, a)
			if e != nil {
				t.Fatal(e)
			}
			if reopened.NodeCount() != source.NodeCount() {
				t.Fatal("node count differs")
			}
			t.Logf("%s: %d original records, %d archive members, %d live nodes", name, len(parts.Records), len(parts.Members), reopened.NodeCount())
		})
	}
}
