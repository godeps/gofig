package codec

import (
	"bytes"
	"context"
	"errors"

	"github.com/godeps/gofig/codec/kiwi"
)

// RepackSource drops obsolete wire storage after extensive editing. Preserve
// the complete message envelope separately, including unknown fields. The
// writer always replaces nodeChanges from records. Snapshots keep their old
// pages until released by the caller.
func (d *Document) RepackSource(ctx context.Context) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if !d.edited || d.archive == nil || d.archive.sourceCanvas != nil {
		return false, nil
	}
	if d.sharedNodes != nil {
		return false, errors.New("cannot repack inside an edit transaction")
	}
	parts, _, err := d.message.RewriteRecordArrays(ctx, d.canvas.Data, map[string][][]byte{"nodeChanges": nil})
	if err != nil {
		return false, err
	}
	canvas := *d.canvas
	canvas.Data = bytes.Join(parts, nil)
	var next Document
	if err := d.message.Visit(ctx, canvas.Data, func(f *kiwi.Field, raw []byte) error { return next.readBlobs(ctx, f, raw) }); err != nil {
		return false, err
	}
	if len(next.blobs) != d.sourceBlobCount || len(d.blobs) < d.sourceBlobCount {
		return false, errors.New("source blob count mismatch")
	}
	next.blobs = append(next.blobs, d.blobs[d.sourceBlobCount:]...)
	records := make([][]byte, len(d.records))
	for i := 0; i < len(records); {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		end, size := i, 0
		for end < len(records) && (end == i || size+len(d.records[end]) <= 64<<10) {
			size += len(d.records[end])
			end++
		}
		buf := make([]byte, 0, size)
		for ; i < end; i++ {
			start := len(buf)
			buf = append(buf, d.records[i]...)
			records[i] = buf[start:len(buf):len(buf)]
		}
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	d.canvas, d.records, d.blobs, d.pagedSource = &canvas, records, next.blobs, true
	return true, nil
}
