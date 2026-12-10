package fig

import "context"

// AddPage appends a public page.
func (d *Document) AddPage(ctx context.Context, name string) (ID, error) {
	return d.model.AddPage(ctx, name)
}

// SetImageFill embeds a checked bitmap into an existing rectangle.
func (d *Document) SetImageFill(ctx context.Context, id ID, data []byte) error {
	return d.model.SetImageFill(ctx, id, data)
}
