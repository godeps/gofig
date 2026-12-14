package fontfallback

import (
	"strings"
	"unicode"

	"golang.org/x/image/font/sfnt"
)

// Style selects an installed static font face. Weight zero with no italic
// retains the original catalog ordering. Otherwise the closest available
// real face is selected, preferring the requested family. No synthetic
// emboldening, font variation or complex shaping is performed.
type Style struct {
	Weight uint16
	Italic bool
}

func (s Style) valid() bool { return s.Weight == 0 || s.Weight >= 100 && s.Weight <= 900 }

func readStyle(f *sfnt.Font, family string) Style {
	sub, _ := f.Name(nil, sfnt.NameIDTypographicSubfamily)
	if sub == "" {
		sub, _ = f.Name(nil, sfnt.NameIDSubfamily)
	}
	// Some static faces record Regular in the subfamily while carrying the
	// weight in their family name. Use names from the font, not filenames.
	name := normalize(family + " " + sub)
	s := Style{Weight: 400, Italic: strings.Contains(name, "italic") || strings.Contains(name, "oblique")}
	switch {
	case strings.Contains(name, "extrablack"), strings.Contains(name, "ultrablack"), strings.Contains(name, "black"), strings.Contains(name, "heavy"):
		s.Weight = 900
	case strings.Contains(name, "extrabold"), strings.Contains(name, "ultrabold"):
		s.Weight = 800
	case strings.Contains(name, "semibold"), strings.Contains(name, "demibold"):
		s.Weight = 600
	case strings.Contains(name, "bold"):
		s.Weight = 700
	case strings.Contains(name, "medium"):
		s.Weight = 500
	case strings.Contains(name, "extralight"), strings.Contains(name, "ultralight"):
		s.Weight = 200
	case strings.Contains(name, "light"):
		s.Weight = 300
	case strings.Contains(name, "thin"):
		s.Weight = 100
	}
	return s
}

func (e entry) matchesFamily(family string) bool {
	return familyMatches(e.info.Family, family) || (e.typographicFamily != "" && familyMatches(e.typographicFamily, family))
}

func (e entry) covers(cluster []rune) bool {
	for _, r := range cluster {
		if unicode.Is(unicode.Cf, r) {
			continue
		}
		id, err := e.font.GlyphIndex(nil, r)
		if err != nil || id == 0 {
			return false
		}
	}
	return true
}

func styleDistance(actual, requested Style) int {
	weight := int(requested.Weight)
	if weight == 0 {
		weight = 400
	}
	distance := int(actual.Weight) - weight
	if distance < 0 {
		distance = -distance
	}
	if actual.Italic != requested.Italic {
		distance += 1000
	}
	return distance
}

func (c *Catalog) chooseStyled(cluster []rune, preferred string, style Style) int {
	if c == nil || !style.valid() {
		return -1
	}
	if style == (Style{}) {
		return c.choose(cluster, preferred)
	}
	best, score := -1, int(^uint(0)>>1)
	for i, face := range c.faces {
		rank := styleDistance(face.style, style)
		if preferred != "" && !face.matchesFamily(preferred) {
			rank += 10000
		}
		if isDisplayOnlyAlibaba(face.info.Family) && !face.matchesFamily(preferred) {
			rank += 100000
		}
		if rank >= score || !face.covers(cluster) {
			continue
		}
		best, score = i, rank
	}
	return best
}

// HasStyle reports whether the requested installed family contains a real
// face matching the requested weight and slant. It does not imply coverage
// of every glyph. Callers can explicitly report nearest-face fallback.
func (c *Catalog) HasStyle(family string, style Style) bool {
	if c == nil || family == "" || !style.valid() {
		return false
	}
	for _, face := range c.faces {
		if face.matchesFamily(family) && styleDistance(face.style, style) == 0 {
			return true
		}
	}
	return false
}
