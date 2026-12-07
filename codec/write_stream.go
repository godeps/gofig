package codec

import (
	"context"
	"io"
	"os"

	"github.com/klauspost/compress/zstd"
)

// The FIG chunk header precedes its compressed length. Spool that one chunk
// privately while the original message and each edited source record stay shared.
func (d *Document) writeEditedStream(ctx context.Context, output io.Writer) error {
	arrays := map[string][][]byte{"nodeChanges": d.records}
	if len(d.blobs) > d.sourceBlobCount {
		var err error
		arrays["blobs"], err = d.appendedBlobRecords(ctx)
		if err != nil {
			return err
		}
	}
	parts, size, err := d.message.RewriteRecordArrays(ctx, d.canvas.Data, arrays)
	if err != nil {
		return err
	}
	spool, err := os.CreateTemp("", "peek-fig-canvas-*.zst")
	if err != nil {
		return err
	}
	defer os.Remove(spool.Name())
	defer spool.Close()
	encoder, err := zstd.NewWriter(nil, zstd.WithEncoderConcurrency(1), zstd.WithSingleSegment(true))
	if err != nil {
		return err
	}
	encoder.ResetContentSize(contextWriter{ctx, spool}, size)
	for _, part := range parts {
		if _, err := encoder.Write(part); err != nil {
			encoder.Close()
			return err
		}
	}
	if err := encoder.Close(); err != nil {
		return err
	}
	compressedSize, err := spool.Seek(0, io.SeekCurrent)
	if err != nil {
		return err
	}
	if _, err := spool.Seek(0, io.SeekStart); err != nil {
		return err
	}
	return d.archive.writeArchiveWithCanvas(ctx, output, d.assets, func(target io.Writer) error {
		return writeCompressedCanvas(target, d.canvas, spool, compressedSize)
	})
}
