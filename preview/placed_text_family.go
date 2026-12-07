package preview

import (
	"context"
	"maps"
	"slices"
	"strings"

	"github.com/godeps/gofig/codec"
)

// Only a bound family can be deferred to the exact stored face. The occurrence
// walker associates one text cache with its authored assignment, invalidating
// it when the literal is edited. An outer size alone cannot prove a text box.
func (v *LayoutView) storedPlacedFamily(ctx context.Context, before, after codec.Node, placed *codec.InstanceOccurrence, scope *codec.VariableScope) (resolvedNode, bool) {
	if placed == nil || !before.DetachedOpticalSize || before.HasFontAxes || before.FontFamily == after.FontFamily ||
		before.Text != after.Text || before.Width != after.Width || before.Height != after.Height ||
		v.renderer == nil {
		return resolvedNode{}, false
	}
	requested := after.FontFamily
	bound := after
	after.FontFamily = before.FontFamily
	if codec.TypographyChanged(before, after) {
		return resolvedNode{}, false
	}
	var metrics map[string]any
	var units float32
	var verticalAlignment bool
	var explicitFace map[string]any
	for _, edit := range placed.Edits {
		if edit.TextData != nil || len(edit.FontFeatures) != 0 || len(edit.FontFeatureTags) != 0 {
			return resolvedNode{}, false
		}
		if len(edit.Typography) != 0 {
			if _, style := edit.Typography["styleIdForText"]; style {
				return resolvedNode{}, false
			}
			typography := maps.Clone(edit.Typography)
			if raw, found := typography["fontName"]; found {
				family, style, err := codec.OccurrenceFontName(raw)
				if err != nil || explicitFace != nil || strings.ReplaceAll(family, " ", "_") != requested || style != bound.FontStyle {
					return resolvedNode{}, false
				}
				explicitFace = raw.(map[string]any)
				delete(typography, "fontName")
				if typography["fontVersion"] == "" {
					delete(typography, "fontVersion")
				}
			}
			if align, found := typography["textAlignVertical"]; found {
				if value, ok := align.(string); !ok || !slices.Contains([]string{"TOP", "CENTER", "BOTTOM"}, value) {
					return resolvedNode{}, false
				}
				verticalAlignment = true
				delete(typography, "textAlignVertical")
			}
			same, err := matchesSourceTextVersions(ctx, v.document, before.ID, typography)
			if err != nil || !same {
				return resolvedNode{}, false
			}
		}
		if edit.TextMetrics != nil {
			if metrics != nil || !edit.IsDerivedRecord() {
				return resolvedNode{}, false
			}
			metrics, units = edit.TextMetrics, edit.PlacementUnits()
		}
	}
	if verticalAlignment {
		// Top, center and bottom have the same vertical offset for a
		// single unwrapped line that fills the entire placement height.
		lines, _ := metrics["baselines"].([]any)
		if len(lines) != 1 {
			return resolvedNode{}, false
		}
		line, _ := lines[0].(map[string]any)
		height, ok := line["lineHeight"].(float32)
		if !ok || height <= 0 || units*height != before.Height {
			return resolvedNode{}, false
		}
	}
	if explicitFace != nil && codec.CheckPlacedFontFace(explicitFace, metrics) != nil {
		return resolvedNode{}, false
	}
	request := map[string]any{"family": requested}
	faces, _ := metrics["fontMetaData"].([]any)
	if len(faces) == 1 {
		face, _ := faces[0].(map[string]any)
		key, _ := face["key"].(map[string]any)
		family, _ := key["family"].(string)
		if family != "" && strings.ReplaceAll(family, " ", "_") == requested &&
			v.savedSubstituteFace(ctx, scaleTextMetrics(bound, placed.Scale), placed.PropertyTextData, metrics, request, *placed, scope, units) {
			// This assignment was laid out in the selected mode's face. Its
			// original pens remain authoritative even without the font file.
			bound.FontFamily = family
			bound.FontStyle, _ = key["style"].(string)
			bound.FontPostScript, _ = key["postscript"].(string)
			return resolvedNode{node: bound}, true
		}
	}
	if !v.renderer.HasFontFamily(before.FontFamily) {
		return resolvedNode{}, false
	}
	recorded := map[string]any{"family": before.FontFamily, "style": before.FontStyle}
	if codec.CheckPlacedFontFace(recorded, metrics) != nil {
		return resolvedNode{}, false
	}
	if v.savedSubstituteFace(ctx, scaleTextMetrics(after, placed.Scale), placed.PropertyTextData, metrics, request, *placed, scope, units) {
		return resolvedNode{node: after, textChanged: true}, true
	}
	return resolvedNode{}, false
}
