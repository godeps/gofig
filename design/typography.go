package design

import (
	"context"
	"errors"
	"fmt"
	"math"

	"github.com/godeps/gofig/render"
	"github.com/rivo/uniseg"
)

// TypographyExtension declares independently editable horizontal text
// formatting and UTF-8 style spans. It is preserved in native archives.
const TypographyExtension = "gofig.typography/v1"

type Typography struct {
	Horizontal       string             `json:"horizontal,omitempty"`
	Vertical         string             `json:"vertical,omitempty"`
	Direction        string             `json:"direction,omitempty"`
	LineHeight       float32            `json:"lineHeight,omitempty"`
	LetterSpacing    float32            `json:"letterSpacing,omitempty"`
	ParagraphSpacing float32            `json:"paragraphSpacing,omitempty"`
	Features         map[string]bool    `json:"features,omitempty"`
	Axes             map[string]float32 `json:"axes,omitempty"`
	Runs             []StyledTextRun    `json:"runs,omitempty"`
}

// StyledTextRun covers the range from the previous End (or zero) to End,
// measured in UTF-8 bytes. All spans must cover the original text and end
// at extended grapheme boundaries. Font and size are explicit.
type StyledTextRun struct {
	End           int                `json:"end"`
	Font          string             `json:"font"`
	Size          float32            `json:"size"`
	Weight        uint16             `json:"weight"`
	Italic        bool               `json:"italic,omitempty"`
	Fill          Color              `json:"fill"`
	LineHeight    float32            `json:"lineHeight,omitempty"`
	LetterSpacing float32            `json:"letterSpacing,omitempty"`
	Features      map[string]bool    `json:"features,omitempty"`
	Axes          map[string]float32 `json:"axes,omitempty"`
}

func emptyTypography(t Typography) bool {
	return t.Horizontal == "" && t.Vertical == "" && t.Direction == "" && t.LineHeight == 0 && t.LetterSpacing == 0 && t.ParagraphSpacing == 0 && len(t.Features) == 0 && len(t.Axes) == 0 && len(t.Runs) == 0
}
func fontTag(tag string) bool {
	if len(tag) != 4 {
		return false
	}
	for i := range 4 {
		c := tag[i]
		if !(c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9') {
			return false
		}
	}
	return true
}
func checkFontOptions(features map[string]bool, axes map[string]float32) error {
	if len(features) > 256 || len(axes) > 64 {
		return errors.New("typography option limit")
	}
	for tag := range features {
		if !fontTag(tag) {
			return errors.New("invalid feature tag")
		}
	}
	for tag, value := range axes {
		if !fontTag(tag) || !finite(value) {
			return errors.New("invalid variation axis")
		}
	}
	return nil
}
func validSpacing(line, letter float32) bool {
	return layoutLength(line) && finite(letter) && math.Abs(float64(letter)) <= 10000
}
func checkTypography(n Node, t Typography) error {
	if emptyTypography(t) {
		return nil
	}
	if n.Type != "TEXT" {
		return errors.New("typography requires text layer")
	}
	switch t.Horizontal {
	case "", "LEFT", "CENTER", "RIGHT":
	default:
		return errors.New("invalid text horizontal alignment")
	}
	switch t.Vertical {
	case "", "TOP", "CENTER", "BOTTOM":
	default:
		return errors.New("invalid text vertical alignment")
	}
	switch t.Direction {
	case "", "AUTO", "LTR", "RTL":
	default:
		return errors.New("invalid text direction")
	}
	if !validSpacing(t.LineHeight, t.LetterSpacing) || !layoutLength(t.ParagraphSpacing) {
		return errors.New("invalid typography spacing")
	}
	if err := checkFontOptions(t.Features, t.Axes); err != nil {
		return err
	}
	if len(t.Runs) > 128 {
		return errors.New("rich text span limit")
	}
	if len(t.Runs) == 0 {
		return nil
	}
	if !goodText(n.Text) || n.Text == "" || t.ParagraphSpacing != 0 {
		return errors.New("rich text requires nonempty text and zero paragraph spacing")
	}
	boundaries := map[int]bool{}
	g := uniseg.NewGraphemes(n.Text)
	for g.Next() {
		_, end := g.Positions()
		boundaries[end] = true
	}
	last := 0
	for _, r := range t.Runs {
		if r.End <= last || !boundaries[r.End] || r.Font == "" || len(r.Font) >= 1024 || !goodText(r.Font) || !finite(r.Size) || r.Size <= 0 || r.Size > 2048 || r.Weight < 100 || r.Weight > 900 ||
			!goodColor(&r.Fill) || !validSpacing(r.LineHeight, r.LetterSpacing) {
			return errors.New("invalid rich text span")
		}
		if err := checkFontOptions(r.Features, r.Axes); err != nil {
			return err
		}
		last = r.End
	}
	if last != len(n.Text) {
		return errors.New("rich text spans must cover source text")
	}
	return nil
}
func (n Node) Typography() (Typography, error) {
	t, err := decodeResource[Typography](n, TypographyExtension, 2<<20)
	if err == nil {
		err = checkTypography(n, t)
	}
	return t, err
}
func (n *Node) SetTypography(t Typography) error {
	if n == nil {
		return errors.New("node required")
	}
	if err := checkTypography(*n, t); err != nil {
		return err
	}
	return setResource(n, TypographyExtension, t, emptyTypography(t), 2<<20)
}

func (d *Document) SetTypography(ctx context.Context, id string, t Typography) error {
	return d.editResource(ctx, id, func(n *Node) error { return n.SetTypography(t) })
}
func fontFeatures(values map[string]bool) []render.FontFeature {
	var out []render.FontFeature
	for _, tag := range keys(values) {
		out = append(out, render.FontFeature{Tag: tag, Enabled: values[tag]})
	}
	return out
}
func fontAxes(values map[string]float32) []render.FontAxis {
	var out []render.FontAxis
	for _, tag := range keys(values) {
		v := uint32(tag[0])<<24 | uint32(tag[1])<<16 | uint32(tag[2])<<8 | uint32(tag[3])
		out = append(out, render.FontAxis{Tag: v, Value: values[tag]})
	}
	return out
}
func argb(c Color) uint32 {
	q := func(v float32) uint32 { return uint32(math.Round(float64(v * 255))) }
	return q(c.A)<<24 | q(c.R)<<16 | q(c.G)<<8 | q(c.B)
}

// ApplyTypography populates the shared draw format for a previously
// validated native text layer. It preserves source character boundaries.
func (t Typography) ApplyTypography(d *render.Draw) error {
	if d == nil || d.Op != render.Text {
		return fmt.Errorf("text draw required")
	}
	if err := checkTypography(Node{Type: "TEXT", Text: d.Characters}, t); err != nil {
		return err
	}
	d.TextRuns = nil
	if t.Horizontal != "" {
		d.TextAlign = t.Horizontal
	}
	if t.Vertical != "" {
		d.TextValign = t.Vertical
	}
	switch t.Direction {
	case "LTR":
		d.TextRTL = false
	case "RTL":
		d.TextRTL = true
	}
	d.LineHeight, d.LetterSpacing, d.ParagraphSpacing = t.LineHeight, t.LetterSpacing, t.ParagraphSpacing
	d.FontFeatures, d.FontAxes = fontFeatures(t.Features), fontAxes(t.Axes)
	for _, r := range t.Runs {
		d.TextRuns = append(d.TextRuns, render.TextRun{End: r.End, FontFamily: r.Font, FontSize: r.Size, FontWeight: r.Weight, FontItalic: r.Italic, ARGB: argb(r.Fill), LineHeight: r.LineHeight, LetterSpacing: r.LetterSpacing, FontFeatures: fontFeatures(r.Features), FontAxes: fontAxes(r.Axes)})
	}
	return nil
}
