package fig

import (
	"context"
	"errors"
	"fmt"
	figcodec "github.com/godeps/gofig/codec"
	"math"
	"strings"

	"github.com/godeps/gofig/render/fontfallback"
	"github.com/godeps/gofig/render/textlayout"
)

// PlanText computes bounded, measured candidates for an editable text node.
// It is a read-only operation suitable for Agent deliberation, and does not
// depend on the native renderer or CGO. Callers may provide a cached catalog.
func (d *Document) PlanText(ctx context.Context, id ID, catalog *fontfallback.Catalog, c textlayout.Constraints) (textlayout.Result, error) {
	if ctx.Err() != nil {
		return textlayout.Result{}, ctx.Err()
	}
	if d == nil || d.model == nil {
		return textlayout.Result{}, errors.New("gofig: nil document")
	}
	node, ok := d.model.Node(id)
	if !ok || node.Kind != "TEXT" {
		return textlayout.Result{}, fmt.Errorf("gofig: non-text node %s", id)
	}
	if catalog == nil {
		return textlayout.Result{}, errors.New("gofig: explicit font catalog required")
	}
	c.Text = node.Text
	if c.FontFamily == "" {
		c.FontFamily = node.FontFamily
	}
	if c.FontWeight == 0 {
		weight, italic := figcodec.RecordedFontFace(node.FontFamily, node.FontStyle, nil)
		c.FontWeight = uint16(weight)
		c.FontItalic = italic
	}
	if c.FontSize == 0 {
		c.FontSize = float64(node.FontSize)
	}
	if c.Width == 0 {
		c.Width = int(math.Round(float64(node.Width)))
	}
	if c.Height == 0 {
		c.Height = int(math.Round(float64(node.Height)))
	}
	return textlayout.Layout(catalog, c)
}

// ApplyTextLayout is an explicit opt-in native mutation. It saves measured
// line breaks and effective font size into editable FIG text rather than
// only drawing soft wraps into a PNG. The caller must decide whether that
// text-format change is desirable: Layout/PlanText themselves never mutate.
// Consumers needing the original unbroken copy should keep it in metadata.
func (d *Document) ApplyTextLayout(ctx context.Context, id ID, fit textlayout.Result) error {
	if d == nil || d.model == nil {
		return errors.New("gofig: nil document")
	}
	node, ok := d.model.Node(id)
	if !ok || node.Kind != "TEXT" {
		return fmt.Errorf("gofig: non-text node %s", id)
	}
	if !fit.Fits || len(fit.Lines) == 0 || fit.FontSize < 8 || fit.FontSize > 130 ||
		fit.OriginalText != node.Text || fit.BoxWidth != int(math.Round(float64(node.Width))) ||
		fit.BoxHeight != int(math.Round(float64(node.Height))) {
		return errors.New("gofig: text layout was not measured for this node")
	}
	// An Agent may choose new line breaks but not silently rewrite words.
	removeWhitespace := func(raw string) string {
		return strings.Map(func(r rune) rune {
			switch r {
			case ' ', '\n', '\r', '\t':
				return -1
			}
			return r
		}, raw)
	}
	text := strings.Join(fit.Lines, "\n")
	if removeWhitespace(node.Text) != removeWhitespace(text) {
		return errors.New("gofig: layout changed source characters")
	}
	size := float32(fit.FontSize)
	return d.model.Edit(func(next *figcodec.Document) error {
		if err := next.SetText(ctx, id, text); err != nil {
			return err
		}
		if size != node.FontSize {
			return next.SetTextTypography(ctx, id, &size, nil)
		}
		return nil
	})
}
