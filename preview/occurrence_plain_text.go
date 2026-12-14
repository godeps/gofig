package preview

import (
	"context"

	figcodec "github.com/godeps/gofig/codec"
)

// A newly authored literal text layer may have no archived glyph data at
// all. When the placed text is also a plain literal and its fixed geometry
// and font can be checked by a real renderer, shape the current characters.
// Never use this path to replace an existing archived glyph/layout cache.
func (b *frameBuilder) drawLivePlainOccurrenceText(ctx context.Context, node figcodec.Node, transform [6]float32, source map[string]any, paints []figcodec.Paint, o figcodec.InstanceOccurrence, scope *figcodec.VariableScope) (bool, error) {
	literal, ok := source["characters"].(string)
	if !ok || len(source) != 1 || literal != node.Text || node.Kind != "TEXT" || o.Scale != 1 ||
		node.HasFontAxes || node.DetachedOpticalSize || node.FontPostScript != "" ||
		node.TextFormat.Truncate || node.TextFormat.AutoResize != "" && node.TextFormat.AutoResize != "NONE" ||
		len(o.FillOutline.Paths) != 0 || len(o.StrokeOutline.Paths) != 0 || o.HasDerivedPresentation() ||
		b.layout == nil || b.layout.renderer == nil {
		return false, nil
	}
	base, derived, err := b.doc.TextData(ctx, node.ID)
	if err != nil {
		return true, err
	}
	baseText, ok := base["characters"].(string)
	if !ok || len(base) != 1 {
		return false, nil
	}
	if len(derived) != 0 {
		derivedText, ok := derived["characters"].(string)
		if !ok || len(derived) != 1 || derivedText != baseText {
			return false, nil
		}
	}
	original, ok := b.doc.Node(node.ID)
	if !ok || original.HasPropertyVariables() || original.HasFontAxes || original.DetachedOpticalSize {
		return false, nil
	}
	style, err := b.styles.TextStyle(ctx, node.ID)
	if err != nil {
		return true, err
	}
	if style.Kind != "" {
		return false, nil
	}
	// Earlier cached or richer text edits are not interchangeable with
	// the deliberately cache-free independent authoring subset.
	for _, edit := range o.Edits {
		bindings, err := edit.PropertyVariableEntries()
		if err != nil {
			return true, err
		}
		for key, value := range bindings {
			if key != "TEXT_DATA" || value != nil {
				return false, nil
			}
		}
		if edit.TextMetrics != nil || len(edit.Typography) != 0 || len(edit.FontFeatures) != 0 || len(edit.FontFeatureTags) != 0 || edit.SetsTextDirection() {
			return false, nil
		}
		if edit.TextData != nil && (edit.IsDerivedRecord() || len(edit.TextData) != 1 || edit.PlacementUnits() != 1) {
			return false, nil
		}
	}
	if err = b.styles.CheckComponentTextSource(ctx, original, literal); err != nil {
		return true, err
	}
	return true, b.drawResolvedText(ctx, node, transform, source, paints, o, scope)
}
