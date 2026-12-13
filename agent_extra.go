package fig

import (
	"context"
	"io"

	"github.com/godeps/gofig/codec"
)

// AddPage appends a public page.
func (d *Document) AddPage(ctx context.Context, name string) (ID, error) {
	return d.model.AddPage(ctx, name)
}

// SetImageFill embeds a checked bitmap into an existing rectangle.
func (d *Document) SetImageFill(ctx context.Context, id ID, data []byte) error {
	return d.model.SetImageFill(ctx, id, data)
}

// ImageLayout describes normalized placement of an editable bitmap.
type ImageLayout = codec.ImageLayout

// SetImageLayout applies a checked image fill to an existing rectangle.
func (d *Document) SetImageLayout(ctx context.Context, id ID, data []byte, l ImageLayout) error {
	return d.model.SetImageLayout(ctx, id, data, l)
}

// WritePrunedImages omits only specified unused images from controlled paint-only documents.
func (d *Document) WritePrunedImages(ctx context.Context, out io.Writer, candidates []string) error {
	return d.model.WritePrunedImages(ctx, out, candidates)
}
