package figadapter

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/godeps/gofig/codec"
	"github.com/godeps/gofig/design"
)

func orderedFeatures(values map[string]bool) []codec.FontFeature {
	names := make([]string, 0, len(values))
	for k := range values {
		names = append(names, k)
	}
	slices.Sort(names)
	out := make([]codec.FontFeature, 0, len(names))
	for _, name := range names {
		out = append(out, codec.FontFeature{Tag: name, Enabled: values[name]})
	}
	return out
}
func textLength(v float32) codec.TextLength {
	if v == 0 {
		return codec.TextLength{}
	}
	return codec.TextLength{Value: v, Unit: "PIXELS"}
}
func codecTypography(t design.Typography) codec.LayerTypography {
	out := codec.LayerTypography{Format: codec.TextFormat{Horizontal: t.Horizontal, Vertical: t.Vertical, Direction: t.Direction}, LineHeight: textLength(t.LineHeight), LetterSpacing: textLength(t.LetterSpacing), Features: orderedFeatures(t.Features), Variations: t.Axes}
	if t.ParagraphSpacing != 0 {
		out.ParagraphSpacing = &t.ParagraphSpacing
	}
	return out
}
func exportTextRuns(ctx context.Context, d *codec.Document, id codec.ID, text string, t design.Typography) error {
	var runs []codec.InlineTextRun
	lastByte, lastUTF16 := 0, 0
	for _, r := range t.Runs {
		if err := ctx.Err(); err != nil {
			return err
		}
		size, weight, italic := r.Size, float32(r.Weight), r.Italic
		fill := codec.Color{R: r.Fill.R, G: r.Fill.G, B: r.Fill.B, A: r.Fill.A}
		// createdInlineStyle consumes native paint records, not flattened glyphs.
		style := codec.InlineTextStyle{Family: r.Font, Size: &size, Weight: &weight, Italic: &italic, Fills: []codec.LayerPaint{{Paint: codec.Paint{Kind: "SOLID", Color: fill, Visible: true, Opacity: 1}}}, Features: orderedFeatures(r.Features), Variations: r.Axes}
		if r.LineHeight != 0 {
			v := textLength(r.LineHeight)
			style.LineHeight = &v
		}
		if r.LetterSpacing != 0 {
			v := textLength(r.LetterSpacing)
			style.LetterSpacing = &v
		}
		end := lastUTF16 + codec.TextUTF16Length(text[lastByte:r.End])
		runs = append(runs, codec.InlineTextRun{Start: lastUTF16, End: end, Style: style})
		lastByte, lastUTF16 = r.End, end
	}
	live, err := d.SetCreatedInlineText(ctx, id, runs, nil)
	if err != nil {
		return fmt.Errorf("native rich text export: %w", err)
	}
	if !live {
		return errors.New("rich text requires unsupported FIG inline layout")
	}
	return nil
}
