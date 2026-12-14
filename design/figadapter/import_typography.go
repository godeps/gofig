package figadapter

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
	"unicode/utf16"

	"github.com/godeps/gofig/codec"
	"github.com/godeps/gofig/design"
)

func onlyKeys(row map[string]any, allowed ...string) bool {
	for key := range row {
		found := false
		for _, a := range allowed {
			if key == a {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}
func literalTextLength(raw any) bool {
	row, ok := raw.(map[string]any)
	return ok && onlyKeys(row, "units", "value") && row["units"] == "PIXELS"
}
func literalAxes(raw any) bool {
	values, ok := raw.([]any)
	if !ok {
		return false
	}
	axes := codec.ReadFontAxes(values)
	if len(axes) != len(values) {
		return false
	}
	for _, item := range values {
		row, ok := item.(map[string]any)
		if !ok || !onlyKeys(row, "axisTag", "axisName", "value") {
			return false
		}
		var tag [4]byte
		id, ok := row["axisTag"].(uint32)
		if !ok {
			return false
		}
		binary.BigEndian.PutUint32(tag[:], id)
		if name, exists := row["axisName"]; exists && name != string(tag[:]) {
			return false
		}
	}
	return true
}
func literalFontFeature(name string, value any) bool {
	// The independent subset accepts only fields whose complete value
	// maps to an explicit OpenType switch. Unknown/generic feature
	// declarations stay in the source-preserving path.
	switch name {
	case "fontVariantCommonLigatures", "fontVariantContextualLigatures", "fontVariantDiscretionaryLigatures", "fontVariantHistoricalLigatures", "fontVariantOrdinal", "fontVariantSlashedZero":
		_, ok := value.(bool)
		return ok
	}
	return false
}
func literalInlineStyle(row map[string]any) bool {
	for key, value := range row {
		switch key {
		case "styleID", "fontSize":
		case "fontName":
			f, ok := value.(map[string]any)
			if !ok || !onlyKeys(f, "family", "style", "postscript") || f["postscript"] != nil && f["postscript"] != "" {
				return false
			}
		case "lineHeight", "letterSpacing":
			if !literalTextLength(value) {
				return false
			}
		case "fontVariations":
			if !literalAxes(value) {
				return false
			}
		case "fillPaints":
			fills, ok := value.([]any)
			if !ok || len(fills) != 1 {
				return false
			}
			p, ok := fills[0].(map[string]any)
			if !ok || !onlyKeys(p, "type", "opacity", "visible", "color") || p["type"] != "SOLID" {
				return false
			}
			c, ok := p["color"].(map[string]any)
			if !ok || !onlyKeys(c, "r", "g", "b", "a") {
				return false
			}
		default:
			if !literalFontFeature(key, value) {
				return false
			}
		}
	}
	return true
}

func nativeFontOptions(n codec.Node) (map[string]bool, map[string]float32) {
	var features map[string]bool
	var axes map[string]float32
	for _, f := range n.FontFeatures {
		if features == nil {
			features = map[string]bool{}
		}
		features[strings.ToLower(f.Tag)] = f.Enabled
	}
	for _, a := range n.FontAxes {
		var tag [4]byte
		binary.BigEndian.PutUint32(tag[:], a.Tag)
		if axes == nil {
			axes = map[string]float32{}
		}
		axes[string(tag[:])] = a.Value
	}
	return features, axes
}
func supportedTextFormat(n codec.Node) bool {
	f := n.TextFormat
	return n.FontPostScript == "" && !n.DetachedOpticalSize && !f.Truncate && f.MaxLines == 0 &&
		(f.AutoResize == "" || f.AutoResize == "NONE") && (f.Decoration == "" || f.Decoration == "NONE") &&
		(f.Case == "" || f.Case == "ORIGINAL") && f.Appearance == (codec.DecorationAppearance{}) &&
		n.ParagraphIndent == 0 && n.ListSpacing == 0 &&
		(n.LineHeight.Unit == "" || n.LineHeight.Unit == "PIXELS") &&
		(n.LetterSpacing.Unit == "" || n.LetterSpacing.Unit == "PIXELS")
}

// importTypography handles the authored literal independent subset only.
// Layout caches, shared styles, bound fonts, links, list formatting and
// unsupported source fields must use the compatibility-backed adapter.
func importTypography(ctx context.Context, source *codec.Document, n codec.Node, target design.Node, fills, strokes []codec.Paint) (design.Typography, error) {
	var result design.Typography
	if !supportedTextFormat(n) {
		return result, errors.New("unsupported source text formatting")
	}
	data, derived, err := source.TextData(ctx, n.ID)
	if err != nil {
		return result, err
	}
	if data["characters"] != n.Text || !onlyKeys(data, "characters", "characterStyleIDs", "styleOverrideTable", "lines") ||
		!onlyKeys(derived, "characters", "characterStyleIDs", "styleOverrideTable", "lines") {
		return result, errors.New("unsupported source text data or layout cache")
	}
	if raw, ok := data["lines"]; ok {
		lines, ok := raw.([]any)
		if !ok || len(lines) != strings.Count(n.Text, "\n")+1 {
			return result, errors.New("unsupported paragraph records")
		}
		for _, item := range lines {
			row, ok := item.(map[string]any)
			if !ok || !onlyKeys(row, "lineType", "styleId", "indentationLevel", "sourceDirectionality", "listStartOffset", "isFirstLineOfList") ||
				row["lineType"] != "PLAIN" || row["styleId"] != int32(0) || row["indentationLevel"] != int32(0) || row["sourceDirectionality"] != "AUTO" || row["listStartOffset"] != int32(0) || row["isFirstLineOfList"] != false {
				return result, errors.New("unsupported paragraph style")
			}
		}
	}
	result.Horizontal, result.Vertical, result.Direction = n.TextFormat.Horizontal, n.TextFormat.Vertical, n.TextFormat.Direction
	// Do not introduce declarations for the native defaults.
	if result.Horizontal == "LEFT" {
		result.Horizontal = ""
	}
	if result.Vertical == "TOP" {
		result.Vertical = ""
	}
	if result.Direction == "AUTO" {
		result.Direction = ""
	}
	result.LineHeight, result.LetterSpacing, result.ParagraphSpacing = n.LineHeight.Pixels(n.FontSize), n.LetterSpacing.Pixels(n.FontSize), n.ParagraphSpacing
	result.Features, result.Axes = nativeFontOptions(n)
	if !codec.HasTextRuns(data) {
		return result, nil
	}
	if result.LineHeight != 0 || result.LetterSpacing != 0 || result.ParagraphSpacing != 0 || len(result.Features) != 0 || len(result.Axes) != 0 {
		return design.Typography{}, errors.New("rich text with base advanced overrides is not independently mapped")
	}
	table := codec.TextStyleTable(data)
	for _, row := range table {
		if !literalInlineStyle(row) {
			return result, errors.New("unsupported inline style fields")
		}
	}
	resolver := codec.NewStyleResolver(source)
	ranges, styles, err := resolver.NativeTextRuns(ctx, n, data, derived, nil)
	if err != nil {
		return result, err
	}
	used := map[uint32]bool{}
	// Convert UTF-16 source ranges to validated UTF-8 boundaries.
	byteAt := map[int]int{0: 0}
	units := 0
	for off, r := range n.Text {
		byteAt[units] = off
		units += utf16.RuneLen(r)
	}
	byteAt[units] = len(n.Text)
	for _, span := range ranges {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		end, ok := byteAt[span.End]
		if !ok {
			return result, errors.New("inline range splits a Unicode scalar")
		}
		style, ok := styles[span.StyleID]
		if !ok || style.BoundTypography || !supportedTextFormat(style.Node) || style.Weight < 100 || style.Weight > 900 {
			return result, errors.New("unsupported inline typography")
		}
		used[span.StyleID] = true
		paints := style.Fills
		if len(paints) == 0 {
			paints = fills
		}
		color := design.Color{A: 1}
		if len(paints) > 1 || len(strokes) > 0 {
			return result, errors.New("unsupported inline paint")
		}
		if len(paints) == 1 {
			p := paints[0]
			if !p.Visible || p.Kind != "SOLID" || p.Bound || p.ColorBinding != nil || p.OtherBinding || p.Gradient != nil || p.BlendMode != "" && p.BlendMode != "NORMAL" {
				return result, errors.New("unsupported inline paint")
			}
			color = design.Color{R: p.Color.R, G: p.Color.G, B: p.Color.B, A: p.Color.A * p.Opacity}
		} else if target.Fill != nil {
			color = *target.Fill
		}
		features, axes := nativeFontOptions(style.Node)
		result.Runs = append(result.Runs, design.StyledTextRun{End: end, Font: style.Node.FontFamily, Size: style.Node.FontSize, Weight: uint16(style.Weight), Italic: style.Italic, Fill: color, LineHeight: style.Node.LineHeight.Pixels(style.Node.FontSize), LetterSpacing: style.Node.LetterSpacing.Pixels(style.Node.FontSize), Features: features, Axes: axes})
	}
	for id := range table {
		if !used[id] {
			return result, fmt.Errorf("unused inline style %d", id)
		}
	}
	return result, nil
}
