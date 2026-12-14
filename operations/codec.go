package operations

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/godeps/gofig"
	"github.com/godeps/gofig/codec"
)

// figEditor is the common mutation target for the root SDK and a codec draft.
type figEditor interface {
	Pages() []fig.ID
	AddPage(context.Context, string) (fig.ID, error)
	AddLayer(context.Context, fig.LayerSpec) (fig.ID, error)
	Rename(context.Context, fig.ID, string) error
	SetText(context.Context, fig.ID, string) error
	Resize(context.Context, fig.ID, float32, float32) error
	ResizeAxis(context.Context, fig.ID, string, float32) error
	SetPosition(context.Context, fig.ID, *float32, *float32) error
	SetSolidFill(context.Context, fig.ID, fig.Color) error
	SetImageFill(context.Context, fig.ID, []byte) error
	SetTextTypography(context.Context, fig.ID, *float32, *float32) error
	Delete(context.Context, fig.ID) error
	Reparent(context.Context, fig.ID, fig.ID) error
}

var _ figEditor = (*fig.Document)(nil)

type codecEditor struct{ *codec.Document }

var _ figEditor = codecEditor{}

func (d codecEditor) Resize(ctx context.Context, id codec.ID, w, h float32) error {
	return d.Document.Resize(ctx, id, codec.GeometryChange{Width: &w, Height: &h}, false, nil)
}
func (d codecEditor) ResizeAxis(ctx context.Context, id codec.ID, axis string, value float32) error {
	switch axis {
	case "width":
		return d.Document.Resize(ctx, id, codec.GeometryChange{Width: &value}, true, nil)
	case "height":
		return d.Document.Resize(ctx, id, codec.GeometryChange{Height: &value}, true, nil)
	default:
		return fmt.Errorf("unknown resize axis %q", axis)
	}
}
func (d codecEditor) SetPosition(ctx context.Context, id codec.ID, x, y *float32) error {
	if x == nil && y == nil {
		return errors.New("position requires x or y")
	}
	return d.Document.SetGeometry(ctx, id, codec.GeometryChange{X: x, Y: y})
}
func (d codecEditor) SetTextTypography(ctx context.Context, id codec.ID, size, weight *float32) error {
	if size == nil && weight == nil {
		return errors.New("typography requires size or weight")
	}
	return d.Document.SetTextTypography(ctx, id, size, weight)
}

// ApplyCodecDraft executes one already-authorized literal layer mutation on
// a codec draft, using the same operation validation and dispatch as ApplyFIG.
// The caller owns transaction scope, permissions, connector routing, and layout
// reflow. No temporary references, page creation or structural edits are
// admitted here: Canvas has additional rules for those operations.
func ApplyCodecDraft(ctx context.Context, d *codec.Document, o Operation) error {
	if d == nil {
		return errors.New("codec draft required")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	switch o.Op {
	case "rename", "set-text", "set-fill", "set-typography":
	default:
		return fmt.Errorf("%w: codec draft operation %q", ErrUnsupported, o.Op)
	}
	if strings.HasPrefix(o.ID, "$") {
		return errors.New("explicit layer ID required")
	}
	if err := Validate(o); err != nil {
		return err
	}
	_, err := executeOperation(ctx, codecEditor{d}, o, nil, Options{})
	return err
}
