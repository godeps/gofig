package fig

import (
	"context"
	"errors"

	figcodec "github.com/godeps/gofig/codec"
	"github.com/godeps/gofig/prepare"
)

// Edit applies an atomic in-memory transaction. Do not retain the draft after
// the callback; the original document remains unchanged on failure.
func (d *Document) Edit(apply func(*Document) error) error {
	return d.model.Edit(func(draft *figcodec.Document) error {
		return apply(&Document{model: draft})
	})
}

// Root returns the document root identifier.
func (d *Document) Root() ID { return d.model.Root() }

// Nodes returns the node identifiers in source order.
func (d *Document) Nodes() []ID { return d.model.Nodes() }

// NodeCount reports the number of indexed nodes.
func (d *Document) NodeCount() int { return d.model.NodeCount() }

// Delete removes a layer and its subtree using the codec's validation.
func (d *Document) Delete(ctx context.Context, id ID) error { return d.model.Delete(ctx, id) }

// Reparent moves a layer to a new container while preserving its local transform.
func (d *Document) Reparent(ctx context.Context, id, parent ID) error {
	return d.model.Reparent(ctx, id, parent)
}

// SetPosition changes the local position of a layer.
func (d *Document) SetPosition(ctx context.Context, id ID, x, y *float32) error {
	if x == nil && y == nil {
		return errors.New("position requires x or y")
	}
	return d.model.SetGeometry(ctx, id, figcodec.GeometryChange{X: x, Y: y})
}

// SetSolidFill replaces the layer's fills with a single solid color.
func (d *Document) SetSolidFill(ctx context.Context, id ID, color Color) error {
	return d.model.SetSolidFill(ctx, id, color)
}

// SetTextTypography updates explicit text size and/or weight.
func (d *Document) SetTextTypography(ctx context.Context, id ID, size, weight *float32) error {
	if size == nil && weight == nil {
		return errors.New("typography requires size or weight")
	}
	return d.model.SetTextTypography(ctx, id, size, weight)
}

// CheckCompatibility validates the editable document against the existing compatibility contract.
func (d *Document) CheckCompatibility(ctx context.Context) error {
	return prepare.CheckCompatibility(ctx, d.model)
}
