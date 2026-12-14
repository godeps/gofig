package textshape

import (
	"context"
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/go-text/typesetting/di"
	"github.com/go-text/typesetting/font"
	ot "github.com/go-text/typesetting/font/opentype"
	"github.com/go-text/typesetting/shaping"
	"github.com/godeps/gofig/render"
	"github.com/rivo/uniseg"
	"golang.org/x/image/math/fixed"
)

type Glyph struct {
	ID            uint32
	Cluster       int // source rune index
	Family        string
	X, Y, Advance float32
	ARGB          uint32
	outline       []ot.Segment
	scale         float32
}

type Line struct {
	Width, Height, Baseline float32
	Glyphs                  []Glyph
}

type Paragraph struct {
	Width, Height float32
	Lines         []Line
}

type style struct {
	end                       int // UTF-8 byte offset
	size, lineHeight, spacing float32
	color                     uint32
	font                      fontStyle
	features                  []shaping.FontFeature
	candidates                []candidate
}

type onlyFace struct{ face *font.Face }

func (f onlyFace) ResolveFace(rune) *font.Face { return f.face }

func fixedPixels(v float32) fixed.Int26_6 { return fixed.Int26_6(math.Round(float64(v) * 64)) }
func pixels(v fixed.Int26_6) float32      { return float32(v) / 64 }

func makeStyle(c *Catalog, end int, size, lineHeight, spacing float32, color uint32, family string, weight uint16, italic bool, features []render.FontFeature, axes []render.FontAxis, scale float32) (style, error) {
	s := style{end: end, size: size * scale, lineHeight: lineHeight * scale, spacing: spacing * scale, color: color, font: fontStyle{family: family, weight: weight, italic: italic, axes: map[uint32]float32{}}}
	if s.size < 4 || s.size > 512 || s.lineHeight > 8192 || math.Abs(float64(s.spacing)) > 512 {
		return s, ErrUnsupported
	}
	for _, axis := range axes {
		if _, ok := s.font.axes[axis.Tag]; ok {
			return s, ErrUnsupported
		}
		s.font.axes[axis.Tag] = axis.Value
	}
	for _, f := range features {
		value := uint32(0)
		if f.Enabled {
			value = 1
		}
		s.features = append(s.features, shaping.FontFeature{Tag: ot.MustNewTag(f.Tag), Value: value})
	}
	var err error
	s.candidates, err = c.candidates(s.font)
	return s, err
}

func inactiveDecoration(d render.DecorationPaint) bool {
	return (d.Style == "" || d.Style == "NONE") && !d.HasColor && !d.HasThickness && !d.HasOffset && !d.Continuous && d.Thickness == 0 && d.Offset == 0
}

func textStyles(c *Catalog, d render.Draw, scale float32) ([]style, error) {
	if d.NamedPostScript != "" || !inactiveDecoration(d.DecorationPaint) || d.DetachedOpticalSize || len(d.LineOffsets) != 0 || d.ParagraphIndent != 0 || d.Truncate || d.Decoration != "" && d.Decoration != "NONE" || len(d.TextRuns) > 128 {
		return nil, ErrUnsupported
	}
	if len(d.TextRuns) == 0 {
		s, e := makeStyle(c, len(d.Characters), d.FontSize, d.LineHeight, d.LetterSpacing, d.ARGB, d.FontFamily, d.FontWeight, d.FontItalic, d.FontFeatures, d.FontAxes, scale)
		return []style{s}, e
	}
	var styles []style
	for _, r := range d.TextRuns {
		if r.NamedPostScript != "" || !inactiveDecoration(r.DecorationPaint) || r.DetachedOpticalSize || r.Decoration != "" && r.Decoration != "NONE" {
			return nil, ErrUnsupported
		}
		s, e := makeStyle(c, r.End, r.FontSize, r.LineHeight, r.LetterSpacing, r.ARGB, r.FontFamily, r.FontWeight, r.FontItalic, r.FontFeatures, r.FontAxes, scale)
		if e != nil {
			return nil, e
		}
		styles = append(styles, s)
	}
	// A style boundary inside an extended grapheme would split shaping.
	ends := map[int]bool{0: true}
	g := uniseg.NewGraphemes(d.Characters)
	for g.Next() {
		_, end := g.Positions()
		ends[end] = true
	}
	for _, s := range styles {
		if !ends[s.end] {
			return nil, fmt.Errorf("%w: style splits a grapheme", ErrUnsupported)
		}
	}
	return styles, nil
}

func chooseCluster(c []candidate, cluster []rune) (candidate, error) {
	for _, f := range c {
		covered := true
		for _, r := range cluster {
			// Formatting controls and variation selectors are interpreted by
			// HarfBuzz, not painted as independent glyphs.
			if unicode.Is(unicode.Cf, r) || r >= 0xfe00 && r <= 0xfe0f || r >= 0xe0100 && r <= 0xe01ef {
				continue
			}
			if id, ok := f.face.NominalGlyph(r); !ok || id == 0 {
				covered = false
				break
			}
		}
		if covered {
			return f, nil
		}
	}
	return candidate{}, fmt.Errorf("%w: %q", ErrMissingGlyph, string(cluster))
}

type cluster struct {
	start, end, style int
	face              candidate
}

// Layout shapes horizontal paragraphs, including mixed bidi, ligatures,
// mark positioning, static font styles, variable axes and styled UTF-8
// runs. Line wrapping is cluster-aware. Overflow, color-only glyphs and
// unsupported decorations are explicit errors; no text is silently lost.
// Coordinates are local output pixels. The caller chooses font files.
func (c *Catalog) Layout(ctx context.Context, d render.Draw, width, height int, scale float32) (Paragraph, error) {
	var result Paragraph
	if c == nil || width < 1 || height < 1 || width > 8192 || height > 8192 || scale <= 0 || math.IsNaN(float64(scale)) || math.IsInf(float64(scale), 0) ||
		!utf8.ValidString(d.Characters) || len(d.Characters) > 32768 || d.MaxLines < 0 || d.MaxLines > 256 || d.ParagraphSpacing*scale > 8192 {
		return result, ErrUnsupported
	}
	if d.Op != render.Text {
		return result, ErrUnsupported
	}
	if err := (render.Frame{Width: 1, Height: 1, Draws: []render.Draw{d}}).Validate(ctx); err != nil {
		return result, err
	}
	switch d.TextAlign {
	case "", "LEFT", "CENTER", "RIGHT":
	default:
		return result, ErrUnsupported
	}
	switch d.TextValign {
	case "", "TOP", "CENTER", "BOTTOM":
	default:
		return result, ErrUnsupported
	}
	if len(c.faces)*max(1, len(d.TextRuns)) > 256 {
		return result, ErrUnsupported
	}
	styles, err := textStyles(c, d, scale)
	if err != nil {
		return result, err
	}
	// Limit parsed face variants in one call, including rich-text runs.
	faceCount := 0
	for _, s := range styles {
		faceCount += len(s.candidates)
	}
	if faceCount > 256 {
		return result, ErrUnsupported
	}
	dir := di.DirectionLTR
	if d.TextRTL {
		dir = di.DirectionRTL
	}
	var shaper shaping.HarfbuzzShaper
	var seg shaping.Segmenter
	var wrapper shaping.LineWrapper
	byteBase, runeBase, glyphCount, segmentCount := 0, 0, 0, 0
	y := float32(0)
	parts := strings.Split(d.Characters, "\n")
	for partIndex, text := range parts {
		if err := ctx.Err(); err != nil {
			return Paragraph{}, err
		}
		runes := []rune(text)
		styleAt := func(byteIndex int) int {
			return min(len(styles)-1, sort.Search(len(styles), func(i int) bool { return styles[i].end > byteBase+byteIndex }))
		}
		if len(runes) == 0 {
			s := styles[styleAt(0)]
			h := max(s.lineHeight, s.size*1.2)
			result.Lines = append(result.Lines, Line{Height: h, Baseline: y + s.size*.9})
			y += h
		} else {
			var clusters []cluster
			byRune := make([]int, len(runes))
			g := uniseg.NewGraphemes(text)
			offset := 0
			for g.Next() {
				if err := ctx.Err(); err != nil {
					return Paragraph{}, err
				}
				begin, _ := g.Positions()
				rs := g.Runes()
				styleID := styleAt(begin)
				f, e := chooseCluster(styles[styleID].candidates, rs)
				if e != nil {
					return Paragraph{}, e
				}
				ci := len(clusters)
				clusters = append(clusters, cluster{start: offset, end: offset + len(rs), style: styleID, face: f})
				for i := offset; i < offset+len(rs); i++ {
					byRune[i] = ci
				}
				offset += len(rs)
			}
			// First determine script and bidi runs independently of style and
			// face; then intersect with whole grapheme/style spans.
			input := shaping.Input{Text: runes, RunEnd: len(runes), Direction: dir, Size: fixedPixels(styles[0].size)}
			segments := seg.Split(input, onlyFace{styles[0].candidates[0].face})
			var shaped []shaping.Output
			for _, segment := range segments {
				for start := segment.RunStart; start < segment.RunEnd; {
					if err := ctx.Err(); err != nil {
						return Paragraph{}, err
					}
					cl := clusters[byRune[start]]
					if cl.start != start || cl.end > segment.RunEnd {
						return Paragraph{}, fmt.Errorf("%w: script boundary splits a grapheme", ErrUnsupported)
					}
					end := cl.end
					for end < segment.RunEnd {
						next := clusters[byRune[end]]
						if next.start != end || next.end > segment.RunEnd || next.style != cl.style || next.face.face != cl.face.face {
							break
						}
						end = next.end
					}
					s := styles[cl.style]
					in := segment
					in.RunStart, in.RunEnd = start, end
					in.Face = cl.face.face
					in.Size = fixedPixels(s.size)
					in.FontFeatures = s.features
					out := shaper.Shape(in)
					if s.spacing != 0 {
						out.AddLetterSpacing(fixedPixels(s.spacing), start == 0, end == len(runes))
					}
					shaped = append(shaped, out)
					start = end
				}
			}
			// The segmenter returns logical order; wrapping computes visual
			// indices for each line, including RTL and mixed script.
			slices.SortStableFunc(shaped, func(a, b shaping.Output) int { return a.Runes.Offset - b.Runes.Offset })
			lines, truncated := wrapper.WrapParagraph(shaping.WrapConfig{Direction: dir, BreakPolicy: shaping.WhenNecessary}, width, runes, shaping.NewSliceIterator(shaped))
			if truncated != 0 {
				return Paragraph{}, ErrUnsupported
			}
			for _, line := range lines {
				if err := ctx.Err(); err != nil {
					return Paragraph{}, err
				}
				slices.SortStableFunc(line, func(a, b shaping.Output) int { return int(a.VisualIndex - b.VisualIndex) })
				var advance, ascent, descent, gap, lineHeight float32
				for _, run := range line {
					advance += pixels(run.Advance)
					ascent = max(ascent, pixels(run.LineBounds.Ascent), pixels(run.GlyphBounds.Ascent))
					descent = max(descent, -pixels(run.LineBounds.Descent), -pixels(run.GlyphBounds.Descent))
					gap = max(gap, pixels(run.LineBounds.Gap))
					s := styles[clusters[byRune[run.Runes.Offset]].style]
					lineHeight = max(lineHeight, s.lineHeight)
				}
				h := max(lineHeight, ascent+descent+gap)
				if advance > float32(width)+.015625 || advance < 0 || h <= 0 {
					return Paragraph{}, fmt.Errorf("%w: line overflow", ErrUnsupported)
				}
				x := float32(0)
				switch d.TextAlign {
				case "CENTER":
					x = (float32(width) - advance) / 2
				case "RIGHT":
					x = float32(width) - advance
				}
				baseline := y + (h-ascent-descent)/2 + ascent
				placed := Line{Width: advance, Height: h, Baseline: baseline}
				for _, run := range line {
					styleID := clusters[byRune[run.Runes.Offset]].style
					s := styles[styleID]
					for _, glyph := range run.Glyphs {
						if err := ctx.Err(); err != nil {
							return Paragraph{}, err
						}
						glyphCount++
						if glyphCount > 32768 {
							return Paragraph{}, ErrUnsupported
						}
						if glyph.GlyphID == 0 {
							return Paragraph{}, ErrMissingGlyph
						}
						if glyph.GlyphID != font.EmptyGlyph {
							outline, ok := run.Face.GlyphDataOutline(glyph.GlyphID)
							if !ok && (glyph.Width != 0 || glyph.Height != 0) {
								return Paragraph{}, fmt.Errorf("%w: glyph has no vector outline", ErrUnsupported)
							}
							if ok && len(outline.Segments) > 0 {
								segmentCount += len(outline.Segments)
								if segmentCount > 2_000_000 {
									return Paragraph{}, ErrUnsupported
								}
								placed.Glyphs = append(placed.Glyphs, Glyph{ID: uint32(glyph.GlyphID), Cluster: runeBase + glyph.ClusterIndex, Family: run.Face.Describe().Family, X: x + pixels(glyph.XOffset), Y: baseline - pixels(glyph.YOffset), Advance: pixels(glyph.Advance), ARGB: s.color, outline: outline.Segments, scale: pixels(run.Size) / float32(run.Face.Upem())})
							}
						}
						x += pixels(glyph.Advance)
					}
				}
				result.Width = max(result.Width, advance)
				result.Lines = append(result.Lines, placed)
				y += h
			}
		}
		if partIndex < len(parts)-1 {
			y += d.ParagraphSpacing * scale
		}
		byteBase += len(text) + 1
		runeBase += len(runes) + 1
		if len(result.Lines) > 256 || d.MaxLines > 0 && len(result.Lines) > int(d.MaxLines) || y > float32(height)+.015625 {
			return Paragraph{}, fmt.Errorf("%w: text frame overflow", ErrUnsupported)
		}
	}
	result.Height = y
	offset := float32(0)
	switch d.TextValign {
	case "CENTER":
		offset = (float32(height) - y) / 2
	case "BOTTOM":
		offset = float32(height) - y
	}
	if offset != 0 {
		for i := range result.Lines {
			result.Lines[i].Baseline += offset
			for j := range result.Lines[i].Glyphs {
				result.Lines[i].Glyphs[j].Y += offset
			}
		}
	}
	return result, ctx.Err()
}
