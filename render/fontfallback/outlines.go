package fontfallback

import (
	"context"
	"errors"
	"fmt"
	"math"
	"unicode"

	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"
)

// WalkLineOutlines visits glyph contours in the same font-run order and
// advance positions as MeasureLine/DrawLine. The callback must not retain
// segments: their storage is reused. Coordinates are relative to origin and
// increase downward. This provides basic vector text export, not shaping;
// callers must reject text needing unsupported complex shaping.
func (c *Catalog) WalkLineOutlines(ctx context.Context, s string, dot fixed.Point26_6, size float64, preferred string, visit func(fixed.Point26_6, sfnt.Segments) error) (float64, error) {
	if c == nil || visit == nil || !validLine(s, size) {
		return 0, errors.New("fontfallback: invalid outline arguments")
	}
	for _, r := range s {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return 0, errors.New("fontfallback: control or format character requires richer shaping")
		}
	}
	runs, err := c.textRuns(s, preferred)
	if err != nil {
		return 0, err
	}
	cursor := dot
	ppem := fixed.Int26_6(math.Round(size * 64))
	var buffer sfnt.Buffer
	for _, run := range runs {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		f := c.faces[run.index].font
		face, err := opentype.NewFace(f, &opentype.FaceOptions{Size: size, DPI: 72, Hinting: font.HintingNone})
		if err != nil {
			return 0, err
		}
		err = func() error {
			defer face.Close()
			var prev rune = -1
			for _, r := range run.text {
				if err := ctx.Err(); err != nil {
					return err
				}
				if prev >= 0 {
					cursor.X += face.Kern(prev, r)
				}
				advance, ok := face.GlyphAdvance(r)
				if !ok {
					return fmt.Errorf("%w: U+%04X", ErrMissingGlyph, r)
				}
				id, err := f.GlyphIndex(&buffer, r)
				if err != nil || id == 0 {
					return fmt.Errorf("%w: U+%04X", ErrMissingGlyph, r)
				}
				segments, err := f.LoadGlyph(&buffer, id, ppem, nil)
				if err != nil {
					return err
				}
				if len(segments) > 0 {
					if err := visit(cursor, segments); err != nil {
						return err
					}
				}
				cursor.X += advance
				prev = r
			}
			return nil
		}()
		if err != nil {
			return 0, err
		}
	}
	return float64(cursor.X-dot.X) / 64, ctx.Err()
}
