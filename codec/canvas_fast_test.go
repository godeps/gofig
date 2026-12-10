package codec

import (
	"bytes"
	"context"
	"io"
	"testing"

	"github.com/klauspost/compress/zstd"
)

func TestSmallCanvasDecodeAndMultiFrameFallback(t *testing.T) {
	encoder, e := zstd.NewWriter(nil, zstd.WithEncoderConcurrency(1), zstd.WithSingleSegment(true))
	if e != nil {
		t.Fatal(e)
	}
	defer encoder.Close()
	a := bytes.Repeat([]byte("small FIG record"), 1000)
	b := bytes.Repeat([]byte("second"), 100)
	first := encoder.EncodeAll(a, nil)
	second := encoder.EncodeAll(b, nil)
	for _, test := range []struct {
		name                 string
		compressed, expected []byte
	}{
		{"single", first, a}, {"multi", append(bytes.Clone(first), second...), append(bytes.Clone(a), b...)},
	} {
		t.Run(test.name, func(t *testing.T) {
			reader := &io.LimitedReader{R: bytes.NewReader(test.compressed), N: int64(len(test.compressed))}
			decoded, e := decompressData(t.Context(), reader)
			if e != nil || !bytes.Equal(decoded, test.expected) || reader.N != 0 {
				t.Fatalf("decode: %v", e)
			}
		})
	}
	truncated := first[:len(first)-1]
	if _, e := decompressData(t.Context(), &io.LimitedReader{R: bytes.NewReader(truncated), N: int64(len(truncated))}); e == nil {
		t.Fatal("truncated compressed input accepted")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, e := decompressData(ctx, &io.LimitedReader{R: bytes.NewReader(first), N: int64(len(first))}); e == nil {
		t.Fatal("cancelled decode accepted")
	}
}
