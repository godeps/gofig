package codec

import (
	"bytes"
	"context"
	"errors"
	"io"
	"math"
	"reflect"
	"runtime"
	"testing"

	"github.com/klauspost/compress/zstd"
)

func TestParallelDecodeMatchesSerial(t *testing.T) {
	old := runtime.GOMAXPROCS(1)
	defer runtime.GOMAXPROCS(old)
	for _, name := range []string{"slots", "gold-preview", "material3"} {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			a := openFixture(t, name)
			serial, e := OpenDocument(ctx, a)
			if e != nil {
				t.Fatal(e)
			}
			runtime.GOMAXPROCS(4)
			parallel, e := OpenDocument(ctx, a)
			runtime.GOMAXPROCS(1)
			if e != nil {
				t.Fatal(e)
			}
			if !reflect.DeepEqual(serial.order, parallel.order) || !reflect.DeepEqual(serial.pages, parallel.pages) || serial.root != parallel.root || serial.nextLocal != parallel.nextLocal || !reflect.DeepEqual(serial.connectorIDs, parallel.connectorIDs) {
				t.Fatal("document index mismatch")
			}
			for _, id := range serial.order {
				if !sameDecodedValue(reflect.ValueOf(serial.nodes[id]), reflect.ValueOf(parallel.nodes[id])) {
					t.Fatalf("node differs: %s", id)
				}
			}
			if !reflect.DeepEqual(serial.records, parallel.records) || !reflect.DeepEqual(serial.blobs, parallel.blobs) {
				t.Fatal("original record bytes differ")
			}
		})
	}
}
func TestLargeDeclaredSizeAndChecksum(t *testing.T) {
	ctx := t.Context()
	encoder, e := zstd.NewWriter(nil, zstd.WithEncoderConcurrency(1), zstd.WithSingleSegment(true), zstd.WithEncoderCRC(true))
	if e != nil {
		t.Fatal(e)
	}
	defer encoder.Close()
	// Deterministic moderately compressible content exercises the declared
	// output allocation path without an implausible compression ratio.
	raw := make([]byte, 17<<20)
	var seed uint32 = 123
	for i := range raw {
		seed = 1664525*seed + 1013904223
		raw[i] = byte(seed >> 24)
	}
	first := encoder.EncodeAll(raw, nil)
	second := encoder.EncodeAll([]byte("second frame"), nil)
	for _, tc := range []struct {
		name     string
		in, want []byte
	}{
		{"single", first, raw},
		{"concatenated", append(bytes.Clone(first), second...), append(bytes.Clone(raw), []byte("second frame")...)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := &io.LimitedReader{R: bytes.NewReader(tc.in), N: int64(len(tc.in))}
			data, e := decompressData(ctx, r)
			if e != nil || !bytes.Equal(data, tc.want) || r.N != 0 {
				t.Fatalf("decode: %v", e)
			}
		})
	}
	corrupted := bytes.Clone(first)
	corrupted[len(corrupted)-1] ^= 0x80
	if _, e = decompressData(ctx, &io.LimitedReader{R: bytes.NewReader(corrupted), N: int64(len(corrupted))}); e == nil {
		t.Fatal("corrupted frame checksum accepted")
	}
}

type dataAndErrorReader struct {
	data []byte
	err  error
}

func (r *dataAndErrorReader) Read(b []byte) (int, error) {
	n := copy(b, r.data)
	r.data = r.data[n:]
	if len(r.data) == 0 {
		return n, r.err
	}
	return n, nil
}
func TestDeclaredSizePreservesReadError(t *testing.T) {
	expected := errors.New("checksum failure")
	if _, e := readDeclaredSize(context.Background(), &dataAndErrorReader{[]byte("exact"), expected}, 5, 10); !errors.Is(e, expected) {
		t.Fatalf("read error lost: %v", e)
	}
	if _, e := readDeclaredSize(context.Background(), bytes.NewReader([]byte("123456")), 5, 5); e == nil {
		t.Fatal("excess data accepted")
	}
}

// FIG may contain NaN sentinels in stored layout fields. Compare floating
// point bits rather than declaring two identical NaN sentinels unequal.
func sameDecodedValue(a, b reflect.Value) bool {
	if !a.IsValid() || !b.IsValid() {
		return a.IsValid() == b.IsValid()
	}
	if a.Type() != b.Type() {
		return false
	}
	switch a.Kind() {
	case reflect.Float32:
		return math.Float32bits(float32(a.Float())) == math.Float32bits(float32(b.Float()))
	case reflect.Float64:
		return math.Float64bits(a.Float()) == math.Float64bits(b.Float())
	case reflect.Pointer, reflect.Interface:
		if a.IsNil() || b.IsNil() {
			return a.IsNil() == b.IsNil()
		}
		return sameDecodedValue(a.Elem(), b.Elem())
	case reflect.Struct:
		for i := 0; i < a.NumField(); i++ {
			if !sameDecodedValue(a.Field(i), b.Field(i)) {
				return false
			}
		}
		return true
	case reflect.Array, reflect.Slice:
		if a.Kind() == reflect.Slice && a.IsNil() != b.IsNil() {
			return false
		}
		if a.Len() != b.Len() {
			return false
		}
		for i := 0; i < a.Len(); i++ {
			if !sameDecodedValue(a.Index(i), b.Index(i)) {
				return false
			}
		}
		return true
	case reflect.Map:
		if a.IsNil() != b.IsNil() || a.Len() != b.Len() {
			return false
		}
		for it := a.MapRange(); it.Next(); {
			if !sameDecodedValue(it.Value(), b.MapIndex(it.Key())) {
				return false
			}
		}
		return true
	case reflect.String:
		return a.String() == b.String()
	case reflect.Bool:
		return a.Bool() == b.Bool()
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return a.Int() == b.Int()
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return a.Uint() == b.Uint()
	default:
		panic("unsupported comparison kind " + a.Kind().String())
	}
}
