// Package fontfallback provides deterministic, glyph-coverage-aware text
// rendering for small pure-Go previews. Professional shaping and color emoji
// remain the responsibility of the optional native GoFIG renderer.
package fontfallback

import (
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/rivo/uniseg"
	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/goregular"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"
)

const (
	maxFontBytes    = 128 << 20
	maxCatalogBytes = 256 << 20
	maxFonts        = 32
)

// ErrMissingGlyph indicates that no loaded face covers the requested Unicode
// cluster. Missing characters are never silently replaced with .notdef boxes.
var ErrMissingGlyph = errors.New("no usable font glyph for text")

// FaceInfo describes one installed OpenType face. Font data is never embedded
// in release artifacts; callers provision and license system fonts themselves.
type FaceInfo struct {
	Family string
	File   string
	Index  int
}

type entry struct {
	info              FaceInfo
	font              *sfnt.Font
	typographicFamily string
	style             Style
}

// Catalog is immutable after loading and safe for concurrent DrawLine calls.
// Faces are opened separately for each render; parsed font buffers stay live.
type Catalog struct {
	faces []entry
	bytes int64
}

// Open reads explicitly provisioned TTF, OTF, TTC or OTC files, in priority
// order. Invalid or unreadable explicit files fail rather than silently pass.
// Each collection face is considered, within the bounded catalog capacity.
func Open(paths ...string) (*Catalog, error) {
	if len(paths) == 0 {
		return nil, errors.New("fontfallback: no font files supplied")
	}
	if len(paths) > maxFonts {
		return nil, errors.New("fontfallback: too many font files")
	}
	c := &Catalog{}
	seen := make(map[string]bool)
	for _, p := range paths {
		if !filepath.IsAbs(p) || strings.ContainsRune(p, 0) || seen[p] {
			return nil, fmt.Errorf("fontfallback: invalid or duplicate font path %q", p)
		}
		seen[p] = true
		if err := c.loadFile(p, maxFonts); err != nil {
			return nil, err
		}
	}
	if len(c.faces) == 0 {
		return nil, errors.New("fontfallback: no usable OpenType face")
	}
	return c, nil
}

func (c *Catalog) loadFile(path string, limit int) error {
	st, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("fontfallback: %s: %w", path, err)
	}
	if !st.Mode().IsRegular() || st.Size() < 12 || st.Size() > maxFontBytes || c.bytes+st.Size() > maxCatalogBytes {
		return fmt.Errorf("fontfallback: invalid font size or mode %q", path)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	collection, err := opentype.ParseCollection(raw)
	if err != nil {
		return fmt.Errorf("fontfallback: malformed font %q: %w", path, err)
	}
	n := collection.NumFonts()
	if n <= 0 || len(c.faces)+n > limit {
		return fmt.Errorf("fontfallback: too many faces in %q", path)
	}
	c.bytes += st.Size()
	for i := range n {
		f, e := collection.Font(i)
		if e != nil {
			return e
		}
		family, e := f.Name(nil, sfnt.NameIDFamily)
		if e != nil || strings.TrimSpace(family) == "" {
			family = filepath.Base(path)
		}
		typographicFamily, _ := f.Name(nil, sfnt.NameIDTypographicFamily)
		style := readStyle(f, family)
		c.faces = append(c.faces, entry{info: FaceInfo{Family: family, File: path, Index: i}, font: f, typographicFamily: typographicFamily, style: style})
	}
	return nil
}

// Faces returns a stable copy of loaded faces for diagnostics and verification.
func (c *Catalog) Faces() []FaceInfo {
	if c == nil {
		return nil
	}
	out := make([]FaceInfo, 0, len(c.faces))
	for _, f := range c.faces {
		out = append(out, f.info)
	}
	return out
}

// NewDefault loads installed families from a deterministic, bounded
// allowlist of common open-source fonts, plus optional explicit paths. Files
// are never downloaded. Absence of system fonts is not fatal: the Go project's
// freely redistributable Latin font is used as the last resort.
func NewDefault(explicit ...string) (*Catalog, error) {
	if len(explicit) > maxFonts {
		return nil, errors.New("fontfallback: too many explicit paths")
	}
	c := &Catalog{}
	seen := make(map[string]bool)
	add := func(p string, strict bool) error {
		if p == "" {
			return nil
		}
		if !filepath.IsAbs(p) || strings.ContainsRune(p, 0) {
			return fmt.Errorf("fontfallback: non-absolute path %q", p)
		}
		if seen[p] {
			return nil
		}
		seen[p] = true
		if len(c.faces) >= maxFonts-1 {
			if strict {
				return errors.New("fontfallback: explicit faces exceed catalog capacity")
			}
			return nil
		}
		if strict {
			return c.loadFile(p, maxFonts-1)
		}
		if _, e := os.Stat(p); e != nil {
			return nil
		}
		// An optional system font can be malformed or unsupported (e.g. color
		// bitmap-only); never let it disable all other usable faces.
		_ = c.loadFile(p, maxFonts-1)
		return nil
	}
	for _, p := range explicit {
		if err := add(p, true); err != nil {
			return nil, err
		}
	}
	for _, p := range Discover() {
		if len(c.faces) >= maxFonts-1 {
			break
		}
		if err := add(p, false); err != nil {
			return nil, err
		}
	}
	embedded, err := opentype.Parse(goregular.TTF)
	if err != nil {
		return nil, err
	}
	c.faces = append(c.faces, entry{info: FaceInfo{Family: "Go Regular (Latin fallback)", File: "embedded:go-regular"}, font: embedded, style: Style{Weight: 400}})
	return c, nil
}

// HasInstalledFamily reports whether an installed non-embedded font family
// matches an exact name or a supported alias. It does not claim that a font
// covers every glyph in a requested script or that its license grants use.
func (c *Catalog) HasInstalledFamily(family string) bool {
	if c == nil || family == "" {
		return false
	}
	for _, face := range c.faces {
		if face.info.File != "embedded:go-regular" && familyMatches(face.info.Family, family) {
			return true
		}
	}
	return false
}

// Missing returns distinct printable Unicode runes not supported by any
// available face. The requested family is prioritized only when installed.
func (c *Catalog) Missing(s string) []rune {
	var result []rune
	seen := map[rune]bool{}
	for _, r := range s {
		if r == '\n' || r == '\r' || r == '\t' || unicode.Is(unicode.Cf, r) {
			continue
		}
		if !seen[r] && c.faceForRune(r) < 0 {
			seen[r] = true
			result = append(result, r)
		}
	}
	return result
}

func (c *Catalog) faceForRune(r rune) int {
	if c == nil {
		return -1
	}
	for i := range c.faces {
		id, e := c.faces[i].font.GlyphIndex(nil, r)
		if e == nil && id != 0 {
			return i
		}
	}
	return -1
}

func normalize(s string) string {
	return strings.ToLower(strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return r
		}
		return -1
	}, s))
}

func familyMatches(family, wanted string) bool {
	wanted = normalize(wanted)
	name := normalize(family)
	if name == wanted {
		return true
	}
	if strings.TrimSuffix(name, "variable") == wanted {
		return true
	}
	actualID, wantedID := alibabaFamilyID(family), alibabaFamilyID(wanted)
	return actualID != "" && actualID == wantedID
}

func (c *Catalog) choose(cluster []rune, preferred string) int {
	if c == nil {
		return -1
	}
	want := normalize(preferred)
	covers := func(f *sfnt.Font) bool {
		for _, r := range cluster {
			if unicode.Is(unicode.Cf, r) {
				continue
			}
			id, e := f.GlyphIndex(nil, r)
			if e != nil || id == 0 {
				return false
			}
		}
		return true
	}
	if want != "" {
		for i := range c.faces {
			if familyMatches(c.faces[i].info.Family, want) && covers(c.faces[i].font) {
				return i
			}
		}
	}
	for i := range c.faces {
		if isDisplayOnlyAlibaba(c.faces[i].info.Family) {
			continue
		}
		if covers(c.faces[i].font) {
			return i
		}
	}
	// A decorative face is a last resort when no ordinary face can draw the
	// glyph at all; explicit document family selection still takes priority.
	for i := range c.faces {
		if covers(c.faces[i].font) {
			return i
		}
	}
	return -1
}

// DrawLine paints a single line with true glyph-coverage fallback and advances
// across style runs. It keeps combining marks with their base character and
// never drops an unsupported cluster. It does not implement full bidi, Indic
// shaping, kerning across different faces or color bitmap emoji; use native
// Skia for those documents. Pixel font size is bounded for preview workloads.
// textRuns resolves grapheme clusters to installed font faces once, preserving
// glyph coverage policy for both drawing and measurement.
type textRun struct {
	index int
	text  string
}

func (c *Catalog) textRuns(s, preferred string) ([]textRun, error) {
	return c.styledRuns(s, preferred, Style{})
}

func (c *Catalog) styledRuns(s, preferred string, style Style) ([]textRun, error) {
	var runs []textRun
	for _, cluster := range clusters(s) {
		index := c.chooseStyled(cluster, preferred, style)
		if index < 0 {
			return nil, fmt.Errorf("%w: U+%04X %q", ErrMissingGlyph, cluster[0], string(cluster))
		}
		str := string(cluster)
		if len(runs) > 0 && runs[len(runs)-1].index == index {
			runs[len(runs)-1].text += str
		} else {
			runs = append(runs, textRun{index, str})
		}
	}
	return runs, nil
}
func validLine(s string, size float64) bool {
	return size >= 4 && size <= 512 && !math.IsNaN(size) && !math.IsInf(size, 0) &&
		len(s) <= 32768 && utf8.ValidString(s) && !strings.ContainsAny(s, "\n\r")
}

// MeasureLine measures advance using exactly the same per-grapheme font
// fallback and font instances as DrawLine. No raster scan and no CGo required.
// The result is in pixel units at the requested font size.
func (c *Catalog) MeasureLine(s string, size float64, preferred string) (float64, error) {
	return c.MeasureStyledLine(s, size, preferred, Style{})
}

// MeasureStyledLine resolves installed font faces for the requested style.
func (c *Catalog) MeasureStyledLine(s string, size float64, preferred string, style Style) (float64, error) {
	if c == nil || !validLine(s, size) || !style.valid() {
		return 0, errors.New("fontfallback: invalid measure arguments")
	}
	if s == "" {
		return 0, nil
	}
	runs, err := c.styledRuns(s, preferred, style)
	if err != nil {
		return 0, err
	}
	var advance fixed.Int26_6
	for _, r := range runs {
		face, e := opentype.NewFace(c.faces[r.index].font, &opentype.FaceOptions{Size: size, DPI: 72, Hinting: font.HintingNone})
		if e != nil {
			return 0, e
		}
		drawer := font.Drawer{Face: face}
		advance += drawer.MeasureString(r.text)
		_ = face.Close()
	}
	return float64(advance) / 64, nil
}

// DrawLine paints one line, matching MeasureLine's glyph coverage, fallback
// order and advances. Clipping and wrapping are owned by render/textlayout.
func (c *Catalog) DrawLine(dst draw.Image, s string, dot fixed.Point26_6, size float64, ink color.Color, preferred string) error {
	return c.DrawStyledLine(dst, s, dot, size, ink, preferred, Style{})
}

// DrawStyledLine uses the same real installed faces as MeasureStyledLine.
func (c *Catalog) DrawStyledLine(dst draw.Image, s string, dot fixed.Point26_6, size float64, ink color.Color, preferred string, style Style) error {
	if c == nil || dst == nil || ink == nil || !validLine(s, size) || !style.valid() {
		return errors.New("fontfallback: invalid draw arguments")
	}
	if s == "" {
		return nil
	}
	runs, err := c.styledRuns(s, preferred, style)
	if err != nil {
		return err
	}
	cursor := dot
	for _, r := range runs {
		face, e := opentype.NewFace(c.faces[r.index].font, &opentype.FaceOptions{Size: size, DPI: 72, Hinting: font.HintingNone})
		if e != nil {
			return e
		}
		drawer := font.Drawer{Dst: dst, Src: &image.Uniform{C: ink}, Face: face, Dot: cursor}
		drawer.DrawString(r.text)
		cursor.X += drawer.MeasureString(r.text)
		_ = face.Close()
	}
	return nil
}

// clusters uses Unicode extended grapheme boundaries; this is segmentation,
// not full shaping. Measurement and drawing use the same segmentation.
func clusters(s string) [][]rune {
	var out [][]rune
	g := uniseg.NewGraphemes(s)
	for g.Next() {
		out = append(out, g.Runes())
	}
	return out
}

// OpenSourceFamilies lists families recognized by Discover. The project does
// not bundle their fonts or assume a license for every installed file.
func OpenSourceFamilies() []string {
	return slices.Clone([]string{"Alibaba PuHuiTi 3.0", "Alibaba Sans", "Alimama ShuHeiTi", "Alimama FangYuanTi", "Alimama DongFangDaKai", "Alimama DaoLiTi", "Alimama LingDongTi", "DingTalk JinBuTi", "Noto Sans CJK/SC/TC/JP/KR", "Source Han Sans", "Noto Serif CJK", "Source Han Serif",
		"LXGW WenKai", "Sarasa Gothic", "WenQuanYi", "Noto Sans", "Noto Serif", "Noto Naskh Arabic", "Noto Sans Devanagari",
		"Inter", "Roboto", "Open Sans", "Source Sans 3", "IBM Plex Sans", "DejaVu Sans", "Liberation Sans", "Lato",
		"Montserrat", "Poppins", "Ubuntu", "JetBrains Mono", "Fira Sans", "Cascadia Code", "Droid Sans Fallback", "Go Regular"})
}
