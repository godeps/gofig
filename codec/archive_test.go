package codec

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/godeps/gofig/codec/kiwi"
	"github.com/godeps/gofig/internal/testfixture"
)

func openFixture(t testing.TB, name string) *Archive {
	t.Helper()
	file, err := os.Open(testfixture.Require(t, filepath.Join("..", "testdata", "fixtures", name+".fig")))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { file.Close() })
	stat, err := file.Stat()
	if err != nil {
		t.Fatal(err)
	}
	archive, err := OpenArchive(file, stat.Size())
	if err != nil {
		t.Fatal(err)
	}
	return archive
}

func TestReadCanvasFixtures(t *testing.T) {
	for _, fixture := range []string{"circle-text", "gold-preview", "slots", "variable-override-precedence", "material3"} {
		t.Run(fixture, func(t *testing.T) {
			readFixtureNodes(t, openFixture(t, fixture))
		})
	}
}

func readFixtureNodes(t testing.TB, archive *Archive) {
	t.Helper()
	var records, documents, pages int
	ctx := context.Background()
	err := visitRecords(ctx, archive, func(record *kiwi.Definition, raw []byte) error {
		records++
		return record.Visit(ctx, raw, func(field *kiwi.Field, raw []byte) error {
			if field.Name != "type" {
				return nil
			}
			value, err := field.Scalar(ctx, raw)
			if err != nil {
				return err
			}
			kind, ok := value.(kiwi.EnumValue)
			if !ok {
				t.Fatalf("图层类型不是枚举: %T", value)
			}
			switch kind.Name {
			case "DOCUMENT":
				documents++
			case "CANVAS":
				pages++
			}
			return nil
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	if records < 3 || documents != 1 || pages == 0 {
		t.Fatalf("记录数 %d，文档根 %d，页面 %d", records, documents, pages)
	}
}

func visitRecords(ctx context.Context, archive *Archive, visit func(*kiwi.Definition, []byte) error) error {
	canvas, err := archive.ReadCanvas(ctx)
	if err != nil {
		return err
	}
	schema, err := kiwi.DecodeSchema(ctx, canvas.Schema)
	if err != nil {
		return err
	}
	message, err := schema.Message("Message")
	if err != nil {
		return err
	}
	return message.Visit(ctx, canvas.Data, func(field *kiwi.Field, raw []byte) error {
		if field.Name != "nodeChanges" {
			return nil
		}
		return field.VisitRecords(ctx, raw, visit)
	})
}

func TestReadCanvasRejectsRecordCountBeforeDecoding(t *testing.T) {
	doc, err := NewDocument(t.Context(), "记录预算")
	if err != nil {
		t.Fatal(err)
	}
	count := binary.AppendUvarint(nil, kiwi.MaxNodeRecords+1)
	err = doc.message.Field("nodeChanges").VisitRecords(t.Context(), count, func(*kiwi.Definition, []byte) error {
		t.Fatal("超限数组开始访问记录")
		return nil
	})
	if !errors.Is(err, kiwi.ErrLimit) {
		t.Fatalf("超限文件返回错误 %v", err)
	}
}

func TestWriteCanvasPreservesZIPResources(t *testing.T) {
	ctx := context.Background()
	source := openFixture(t, "gold-preview")
	canvas, err := source.ReadCanvas(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := source.WriteCanvas(ctx, &out, canvas); err != nil {
		t.Fatal(err)
	}
	resaved, err := OpenArchive(bytes.NewReader(out.Bytes()), int64(out.Len()))
	if err != nil {
		t.Fatal(err)
	}
	if len(source.members) != len(resaved.members) || resaved.zip.Comment != source.zip.Comment {
		t.Fatal("归档成员数或注释发生变化")
	}
	for name, member := range source.members {
		if member == source.canvas {
			continue
		}
		result := resaved.members[name]
		if result == nil || member.CRC32 != result.CRC32 || member.Method != result.Method ||
			!slices.Equal(readRaw(t, member), readRaw(t, result)) {
			t.Fatalf("归档成员 %q 发生变化", name)
		}
	}
	reread, err := resaved.ReadCanvas(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if canvas.Kind != reread.Kind || canvas.Version != reread.Version ||
		!bytes.Equal(canvas.schemaDeflated, reread.schemaDeflated) || !bytes.Equal(canvas.Data, reread.Data) ||
		!slices.EqualFunc(canvas.extraChunks, reread.extraChunks, bytes.Equal) {
		t.Fatal("重打包改变了画布数据")
	}
}

func readRaw(t *testing.T, member *zip.File) []byte {
	t.Helper()
	reader, err := member.OpenRaw()
	if err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(reader)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestReadBareDeflateAndRejectTruncation(t *testing.T) {
	ctx := context.Background()
	var out bytes.Buffer
	out.WriteString(string(Board))
	if err := writeUint32(&out, 101); err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{"schema", "records"} {
		var compressed bytes.Buffer
		writer, err := flate.NewWriter(&compressed, flate.BestSpeed)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := writer.Write([]byte(value)); err != nil {
			t.Fatal(err)
		}
		if err := writer.Close(); err != nil {
			t.Fatal(err)
		}
		if err := writeChunk(&out, compressed.Bytes()); err != nil {
			t.Fatal(err)
		}
	}
	if err := writeChunk(&out, []byte("extra")); err != nil {
		t.Fatal(err)
	}
	got, err := readCanvas(ctx, bytes.NewReader(out.Bytes()), int64(out.Len()))
	if err != nil {
		t.Fatal(err)
	}
	if got.Kind != Board || got.Version != 101 || string(got.Schema) != "schema" || string(got.Data) != "records" {
		t.Fatal("裸画布读取结果不符")
	}
	_, err = readCanvas(ctx, bytes.NewReader(out.Bytes()[:out.Len()-1]), int64(out.Len()))
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("截断区块的错误不符: %v", err)
	}
}

func TestOpenArchiveRejectsAmbiguousOrInvalidDirectory(t *testing.T) {
	for _, names := range [][]string{
		{"canvas.fig", "canvas"},
		{"canvas.fig", "canvas.fig"},
		{"canvas.fig", "x/../../meta.json"},
	} {
		var out bytes.Buffer
		writer := zip.NewWriter(&out)
		for _, name := range names {
			if _, err := writer.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Store}); err != nil {
				t.Fatal(err)
			}
		}
		if err := writer.Close(); err != nil {
			t.Fatal(err)
		}
		if _, err := OpenArchive(bytes.NewReader(out.Bytes()), int64(out.Len())); err == nil {
			t.Fatalf("接受了非法成员 %v", names)
		}
	}
}

func BenchmarkReadCanvas(b *testing.B) {
	for _, name := range []string{"gold-preview", "material3"} {
		b.Run(name, func(b *testing.B) {
			archive := openFixture(b, name)
			b.ReportAllocs()
			for b.Loop() {
				readFixtureNodes(b, archive)
			}
		})
	}
}
