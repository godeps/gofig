package textlayout

import (
	"errors"
	"image"
	"image/color"
	"math"
	"strings"
	"unicode/utf8"

	"github.com/godeps/gofig/render/fontfallback"
	"golang.org/x/image/math/fixed"
)

// Policy is an Agent-selected layout preference. Every policy is evaluated
// deterministically by GoFIG; the Agent never needs to count glyph pixels.
type Policy string

const (
	WrapThenShrink Policy = "wrap_then_shrink"
	WrapOnly       Policy = "wrap"
	ShrinkOnly     Policy = "shrink_only"
)

// Constraints specify an editable text frame, not a flattened raster image.
type Constraints struct {
	Text            string   `json:"text"`
	FontFamily      string   `json:"font_family"`
	FontWeight      uint16   `json:"font_weight,omitempty"`
	FontItalic      bool     `json:"font_italic,omitempty"`
	FontSize        float64  `json:"font_size"`
	MinFontSize     float64  `json:"min_font_size"`
	Width           int      `json:"width"`
	Height          int      `json:"height"`
	MaxLines        int      `json:"max_lines"`
	BalanceLines    bool     `json:"balance_lines"`
	PreservePhrases []string `json:"preserve_phrases"`
	Policy          Policy   `json:"policy"`
}

type Result struct {
	OriginalText   string    `json:"original_text"`
	Lines          []string  `json:"lines"`
	FontSize       float64   `json:"font_size"`
	LineWidths     []float64 `json:"line_widths"`
	RequiredHeight float64   `json:"required_height"`
	BoxWidth       int       `json:"box_width"`
	BoxHeight      int       `json:"box_height"`
	Fits           bool      `json:"fits"`
	ReducedFont    bool      `json:"reduced_font"`
	Policy         Policy    `json:"policy"`
	Diagnostics    []string  `json:"diagnostics"`
}

type Candidate struct {
	Policy Policy `json:"policy"`
	Result Result `json:"result"`
	Error  string `json:"error"`
}

var ErrInvalid = errors.New("gofig/textlayout: invalid constraints")

// Analyze exposes distinct, independently measured alternatives for an Agent
// to evaluate; it has no side effects on the native FIG source.
func Analyze(catalog *fontfallback.Catalog, spec Constraints) []Candidate {
	candidates := make([]Candidate, 0, 3)
	for _, mode := range []Policy{WrapOnly, WrapThenShrink, ShrinkOnly} {
		spec.Policy = mode
		result, err := Layout(catalog, spec)
		item := Candidate{Policy: mode, Result: result}
		if err != nil {
			item.Error = err.Error()
		}
		candidates = append(candidates, item)
	}
	return candidates
}

// Layout uses the exact installed GoFIG font catalog for measuring glyphs.
// It never alters native text or typography; ApplyTextLayout is opt-in.
func Layout(catalog *fontfallback.Catalog, spec Constraints) (Result, error) {
	style := fontfallback.Style{Weight: spec.FontWeight, Italic: spec.FontItalic}
	if spec.Policy == "" {
		spec.Policy = WrapThenShrink
	}
	res := Result{OriginalText: spec.Text, BoxWidth: spec.Width, BoxHeight: spec.Height, Policy: spec.Policy}
	if catalog == nil || !utf8.ValidString(spec.Text) || len(spec.Text) > 8192 ||
		spec.Width < 8 || spec.Height < 8 || spec.Width > 8192 || spec.Height > 8192 ||
		spec.FontSize < 8 || spec.FontSize > 130 || math.IsNaN(spec.FontSize) || math.IsInf(spec.FontSize, 0) ||
		spec.MaxLines < 0 || spec.MaxLines > 128 ||
		(spec.FontWeight != 0 && (spec.FontWeight < 100 || spec.FontWeight > 900)) ||
		(spec.Policy != WrapThenShrink && spec.Policy != WrapOnly && spec.Policy != ShrinkOnly) {
		return res, ErrInvalid
	}
	if spec.MinFontSize == 0 {
		spec.MinFontSize = min(10, spec.FontSize)
	}
	if spec.MinFontSize < 8 || spec.MinFontSize > spec.FontSize || math.IsNaN(spec.MinFontSize) {
		return res, ErrInvalid
	}
	if len(spec.PreservePhrases) > 32 {
		return res, ErrInvalid
	}
	for _, phrase := range spec.PreservePhrases {
		if len(phrase) > 256 || !utf8.ValidString(phrase) {
			return res, ErrInvalid
		}
	}
	rect := image.Rect(0, 0, spec.Width, spec.Height)
	atSize := func(size float64) (fittedText, error) {
		if spec.Policy == ShrinkOnly {
			return singleLineFit(catalog, spec.Text, spec.FontFamily, style, size, rect)
		}
		return tryTextSize(catalog, spec.Text, spec.FontFamily, style, size, spec.Width, spec.Height, spec.BalanceLines, spec.PreservePhrases)
	}
	fill := func(f fittedText, errorState error) Result {
		out := res
		out.FontSize = f.size
		out.Lines = f.lines
		for _, line := range f.lines {
			width, e := catalog.MeasureStyledLine(line, f.size, spec.FontFamily, style)
			if e != nil {
				out.Diagnostics = append(out.Diagnostics, "missing_glyph")
				break
			}
			out.LineWidths = append(out.LineWidths, width)
		}
		out.RequiredHeight = textHeight(f.size, len(f.lines))
		if spec.FontFamily != "" && !catalog.HasInstalledFamily(spec.FontFamily) {
			out.Diagnostics = append(out.Diagnostics, "requested_font_unavailable_fallback")
		} else if style != (fontfallback.Style{}) && spec.FontFamily != "" && !catalog.HasStyle(spec.FontFamily, style) {
			out.Diagnostics = append(out.Diagnostics, "requested_font_style_unavailable_fallback")
		}
		out.ReducedFont = f.size < spec.FontSize-.1
		out.Fits = errorState == nil && len(f.lines) > 0 && (spec.MaxLines == 0 || len(f.lines) <= spec.MaxLines)
		if !out.Fits {
			out.Diagnostics = append(out.Diagnostics, "text_exceeds_box_or_line_limit")
		}
		if out.ReducedFont {
			out.Diagnostics = append(out.Diagnostics, "font_size_reduced")
		}
		return out
	}
	initial, err := atSize(spec.FontSize)
	if err != nil && !errors.Is(err, ErrOverflow) {
		return fill(initial, err), err
	}
	if err == nil && (spec.MaxLines == 0 || len(initial.lines) <= spec.MaxLines) {
		return fill(initial, nil), nil
	}
	if spec.Policy == WrapOnly {
		return fill(initial, ErrOverflow), ErrOverflow
	}
	best, e := atSize(spec.MinFontSize)
	if e != nil && !errors.Is(e, ErrOverflow) {
		return fill(best, e), e
	}
	if e != nil || (spec.MaxLines > 0 && len(best.lines) > spec.MaxLines) {
		return fill(best, ErrOverflow), ErrOverflow
	}
	lo, hi := spec.MinFontSize, spec.FontSize
	for range 9 {
		mid := (lo + hi) / 2
		f, err := atSize(mid)
		if err != nil && !errors.Is(err, ErrOverflow) {
			return fill(f, err), err
		}
		if err != nil || (spec.MaxLines > 0 && len(f.lines) > spec.MaxLines) {
			hi = mid
			continue
		}
		best, lo = f, mid
	}
	return fill(best, nil), nil
}

func textHeight(size float64, lines int) float64 {
	if lines <= 0 {
		return 0
	}
	return math.Ceil(size*1.12) + float64(lines-1)*math.Ceil(size*1.23) + math.Ceil(size*.22)
}

func singleLineFit(catalog *fontfallback.Catalog, text, family string, style fontfallback.Style, size float64, rect image.Rectangle) (fittedText, error) {
	if strings.ContainsAny(text, "\n\r") {
		return fittedText{}, ErrOverflow
	}
	length, err := catalog.MeasureStyledLine(text, size, family, style)
	if err != nil {
		return fittedText{}, err
	}
	if length > float64(rect.Dx()-5) || textHeight(size, 1) > float64(rect.Dy()) {
		return fittedText{}, ErrOverflow
	}
	return fittedText{lines: []string{text}, size: size}, nil
}

// Paint clips the immutable-layout preview to its native text frame. A caller
// can preserve FIG layers and source bytes, or deliberately persist explicit
// line breaks with fig.Document.ApplyTextLayout.
func Paint(dst *image.RGBA, catalog *fontfallback.Catalog, spec Constraints, box image.Rectangle, ink color.Color, fit Result) error {
	if dst == nil || catalog == nil || ink == nil || !fit.Fits || fit.BoxWidth != box.Dx() || fit.BoxHeight != box.Dy() {
		return ErrInvalid
	}
	origin := box.Min
	box = box.Intersect(dst.Bounds())
	if box.Empty() {
		return nil
	}
	sub := dst.SubImage(box).(*image.RGBA)
	base := origin.Y + int(math.Ceil(fit.FontSize*1.12))
	advance := int(math.Ceil(fit.FontSize * 1.23))
	for i, line := range fit.Lines {
		if line == "" {
			continue
		}
		if err := catalog.DrawStyledLine(sub, line, fixed.P(origin.X, base+i*advance),
			fit.FontSize, ink, spec.FontFamily, fontfallback.Style{Weight: spec.FontWeight, Italic: spec.FontItalic}); err != nil {
			return err
		}
	}
	return nil
}
