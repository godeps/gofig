package codec

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"math/rand"
	"reflect"
	"runtime"
	"testing"

	"github.com/klauspost/compress/zstd"
)

func TestProgressiveCanvasIntegrity(t *testing.T) {
	prior := runtime.GOMAXPROCS(4)
	defer runtime.GOMAXPROCS(prior)
	ctx := t.Context()
	original, e := openFixture(t, "slots").ReadCanvas(ctx)
	if e != nil {
		t.Fatal(e)
	}
	schema, e := decodeCanvasSchema(ctx, original)
	if e != nil {
		t.Fatal(e)
	}
	message, e := schema.Message("Message")
	if e != nil {
		t.Fatal(e)
	}
	// Put a large deterministic binary value across notification boundaries.
	payload := make([]byte, 17<<20)
	if _, e = rand.New(rand.NewSource(102)).Read(payload); e != nil {
		t.Fatal(e)
	}
	blobs, e := message.Field("blobs").EncodeValue(ctx, []any{map[string]any{"bytes": payload}})
	if e != nil {
		t.Fatal(e)
	}
	data, e := message.Rewrite(ctx, original.Data, map[string][]byte{"blobs": blobs})
	if e != nil {
		t.Fatal(e)
	}
	original.extraChunks = [][]byte{[]byte("opaque")}
	encoder, e := zstd.NewWriter(nil, zstd.WithEncoderConcurrency(1), zstd.WithSingleSegment(true), zstd.WithEncoderCRC(true), zstd.WithEncoderLevel(zstd.SpeedFastest))
	if e != nil {
		t.Fatal(e)
	}
	defer encoder.Close()
	frame := encoder.EncodeAll(data, nil)
	open := func(compressed []byte, badZip bool) (*Document, error) {
		var raw bytes.Buffer
		if e := writeCompressedCanvas(&raw, original, bytes.NewReader(compressed), int64(len(compressed))); e != nil {
			t.Fatal(e)
		}
		if badZip {
			var buf bytes.Buffer
			z := zip.NewWriter(&buf)
			w, e := z.CreateHeader(&zip.FileHeader{Name: "canvas.fig", Method: zip.Store})
			if e != nil {
				t.Fatal(e)
			}
			if _, e = w.Write(raw.Bytes()); e != nil {
				t.Fatal(e)
			}
			if e = z.Close(); e != nil {
				t.Fatal(e)
			}
			at := bytes.Index(buf.Bytes(), raw.Bytes())
			if at < 0 {
				t.Fatal("missing stored canvas")
			}
			buf.Bytes()[at+raw.Len()-1] ^= 1 // only corrupt an opaque extra chunk
			raw = buf
		}
		a, e := OpenArchive(bytes.NewReader(raw.Bytes()), int64(raw.Len()))
		if e != nil {
			t.Fatal(e)
		}
		return OpenAdaptiveDocument(ctx, a)
	}
	check := func(b []byte) {
		doc, e := open(b, false)
		if e != nil {
			t.Fatal(e)
		}
		got, ok := doc.Blob(0)
		if !ok || !bytes.Equal(got, payload) || !bytes.Equal(doc.canvas.Data, data) || !reflect.DeepEqual(doc.canvas.extraChunks, original.extraChunks) || doc.canvas.Version != original.Version || doc.canvas.Kind != original.Kind || doc.compact != nil {
			t.Fatal("source changed")
		}
	}
	check(frame)
	split := len(data) - 11
	check(append(encoder.EncodeAll(data[:split], nil), encoder.EncodeAll(data[split:], nil)...))
	if doc, e := open(frame, true); doc != nil || !errors.Is(e, zip.ErrChecksum) {
		t.Fatalf("zip CRC: %v", e)
	}
	frame[len(frame)-1] ^= 1
	if doc, e := open(frame, false); doc != nil || e == nil {
		t.Fatal("accepted corrupt frame")
	}
	if doc, e := open(frame[:len(frame)-11], false); doc != nil || e == nil {
		t.Fatal("accepted partial frame")
	}
}

func TestOrderedDecoderStopsAtFirstFailure(t *testing.T) {
	prior := runtime.GOMAXPROCS(4)
	defer runtime.GOMAXPROCS(prior)
	want := errors.New("first failure")
	committed := 0
	d := newNodeDecoder(t.Context(), parallelNodeThreshold, true, func(raw []byte, _ *Node, _ *compactNode, _ bool, err error) error {
		if err != nil {
			return err
		}
		if int(raw[0]) != committed%251 {
			return errors.New("commit reordered")
		}
		committed++
		if committed == decodeBatchSize+3 {
			return want
		}
		return nil
	})
	var err error
	for i := range 20 * decodeBatchSize {
		if err = d.enqueue([]byte{byte(i % 251)}, nil); err != nil {
			break
		}
	}
	if err == nil {
		err = d.finish()
	}
	d.close()
	if !errors.Is(err, want) || committed != decodeBatchSize+3 {
		t.Fatal(committed, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	d = newNodeDecoder(ctx, parallelNodeThreshold, false, func(_ []byte, _ *Node, _ *compactNode, _ bool, err error) error { return err })
	for range decodeBatchSize * (d.maxPending - 1) {
		if err = d.enqueue(nil, nil); err != nil {
			t.Fatal(err)
		}
	}
	cancel()
	if err = d.enqueue(nil, nil); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	d.close() // abandoned scan with pending work must join
}

func TestAdaptiveStorageAndVariableViews(t *testing.T) {
	for _, n := range []uint32{0, 1, parallelNodeThreshold - 1, parallelNodeThreshold, parallelNodeThreshold + 1} {
		if storeAdaptive.compact(n) != (n >= parallelNodeThreshold) || !storeCompact.compact(n) || storeExpanded.compact(n) {
			t.Fatal(n)
		}
	}
	ctx := t.Context()
	d, e := NewDocument(ctx, "Tokens")
	if e != nil {
		t.Fatal(e)
	}
	page := d.Pages()[0]
	_, e = d.AuthorVariableCollections(ctx, []AuthoredVariableCollection{{Page: page, Name: "Tokens", Modes: []string{"Base", "Dark"}, Active: "Dark", Variables: []AuthoredVariable{{Name: "gap", Type: "FLOAT", Values: map[string]AuthoredVariableValue{"Base": {Literal: float32(3)}, "Dark": {Literal: float32(9)}}}}}})
	if e != nil {
		t.Fatal(e)
	}
	var buf bytes.Buffer
	if e = d.Write(ctx, &buf); e != nil {
		t.Fatal(e)
	}
	a, e := OpenArchive(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if e != nil {
		t.Fatal(e)
	}
	full, e := OpenDocument(ctx, a)
	if e != nil {
		t.Fatal(e)
	}
	compact, e := OpenCompactDocument(ctx, a)
	if e != nil {
		t.Fatal(e)
	}
	expected, e := full.VariableResources(ctx)
	if e != nil {
		t.Fatal(e)
	}
	got, e := compact.VariableResources(ctx)
	if e != nil || !reflect.DeepEqual(expected, got) || len(got) != 2 {
		t.Fatal(got, e)
	}
	index, e := IndexVariables(got)
	if e != nil {
		t.Fatal(e)
	}
	scope, e := NewVariableResolver(compact, index).Scope(ctx, page)
	if e != nil {
		t.Fatal(e)
	}
	v, e := scope.Value(got[1])
	if e != nil || v.Value != float32(9) {
		t.Fatal(v, e)
	}
	selected, e := compact.EffectiveVariableModes(ctx, page, index)
	if e != nil || selected[got[0].ID] != got[0].Modes[1].ID {
		t.Fatal(selected, e)
	}
	if s := compact.CompactStats(); s.OverlayEntries != 0 {
		t.Fatal(s)
	}
	if e = compact.SetVariableMode(ctx, page, got[0].ID, got[0].Modes[0].ID, index); e != nil {
		t.Fatal(e)
	}
	selected, e = compact.EffectiveVariableModes(ctx, page, index)
	if e != nil || selected[got[0].ID] != got[0].Modes[0].ID || compact.CompactStats().OverlayEntries != 1 {
		t.Fatal(selected, e, compact.CompactStats())
	}
	compact.removeNode(page)
	if _, ok := compact.variableNode(page); ok {
		t.Fatal("resurrected a deleted node")
	}
}
