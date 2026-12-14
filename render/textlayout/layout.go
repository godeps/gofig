package textlayout

import (
	"errors"
	"github.com/rivo/uniseg"
	"math"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/godeps/gofig/render/fontfallback"
)

var ErrOverflow = errors.New("文字超出了当前文本框：请扩大文本框或缩短内容")

// fittedText is transient layout computed by GoFIG, independent of Hobby. The editable FIG keeps the original
// paragraph, native layer ID and user-selected nominal font size intact.
// Explicit newlines are honored; soft wraps do not alter underlying text.
type fittedText struct {
	lines []string
	size  float64
}

func tryTextSize(catalog *fontfallback.Catalog, text, family string, style fontfallback.Style, size float64, width, height int, balance bool, phrases []string) (fittedText, error) {
	// Reserve a small right inset for anti-aliased right-side bearings.
	measure := func(text string) (int, error) {
		advance, err := catalog.MeasureStyledLine(text, size, family, style)
		return int(math.Ceil(advance)), err
	}
	var lines []string
	for _, paragraph := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		items, err := wrapParagraph(paragraph, width-5, measure, balance, phrases)
		if err != nil {
			return fittedText{}, err
		}
		lines = append(lines, items...)
		if len(lines) > 128 {
			return fittedText{}, ErrOverflow
		}
	}
	// Baseline + descender must fit in the actual layer, not just the page.
	baseline := math.Ceil(size * 1.12)
	advance := math.Ceil(size * 1.23)
	required := baseline + math.Max(0, float64(len(lines)-1))*advance + math.Ceil(size*.22)
	if required > float64(height) {
		return fittedText{}, ErrOverflow
	}
	return fittedText{lines: lines, size: size}, nil
}

// paragraphCuts identifies UAX #29 grapheme boundaries and UAX #14 line
// opportunities. Emergency wrapping is only allowed at a grapheme
// boundary and cannot strand protected phrases or common CJK punctuation.
type paragraphCut struct {
	offset  int
	legal   bool
	blocked bool
}

func paragraphCuts(raw string, phrases []string) []paragraphCut {
	cuts := []paragraphCut{{offset: 0, legal: true}}
	g := uniseg.NewGraphemes(raw)
	for g.Next() {
		_, end := g.Positions()
		cuts = append(cuts, paragraphCut{offset: end, legal: g.LineBreak() != uniseg.LineDontBreak})
	}
	// Mark interior cuts for every occurrence, including overlapping ones.
	for _, phrase := range phrases {
		if phrase == "" {
			continue
		}
		for search := 0; search < len(raw); {
			i := strings.Index(raw[search:], phrase)
			if i < 0 {
				break
			}
			start := search + i
			end := start + len(phrase)
			p := sort.Search(len(cuts), func(i int) bool { return cuts[i].offset > start })
			for p < len(cuts) && cuts[p].offset < end {
				cuts[p].blocked = true
				p++
			}
			_, n := utf8.DecodeRuneInString(raw[start:])
			search = start + n
		}
	}
	for i := 1; i < len(cuts)-1; i++ {
		cut := cuts[i].offset
		left, _ := utf8.DecodeLastRuneInString(strings.TrimRightFunc(raw[:cut], unicode.IsSpace))
		right, _ := utf8.DecodeRuneInString(strings.TrimLeftFunc(raw[cut:], unicode.IsSpace))
		// Preserve the most common kinsoku constraints even for emergency wraps.
		// Non-breaking spaces and word joiners are also never emergency breaks.
		prev, _ := utf8.DecodeLastRuneInString(raw[:cut])
		next, _ := utf8.DecodeRuneInString(raw[cut:])
		if strings.ContainsRune("（［｛〈《「『【〔〖〘〚([{«“‘", left) ||
			strings.ContainsRune("、。，．！？：；％）］｝〉》」』】〕〗〙〛…)]}»”’", right) ||
			prev == '\u00a0' || next == '\u00a0' || prev == '\u202f' || next == '\u202f' || prev == '\u2060' || next == '\u2060' {
			cuts[i].blocked = true
		}
	}
	return cuts
}

func wrapParagraph(raw string, maxWidth int, measure func(string) (int, error), balance bool, phrases []string) ([]string, error) {
	if maxWidth < 5 {
		return nil, ErrOverflow
	}
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return []string{""}, nil
	}
	cuts := paragraphCuts(raw, phrases)
	lines := make([]string, 0, 4)
	for start := 0; start < len(cuts)-1; {
		from := cuts[start].offset
		bestLegal, bestEmergency := -1, -1
		for end := start + 1; end < len(cuts); end++ {
			cut := cuts[end]
			text := strings.TrimSpace(raw[from:cut.offset])
			if text == "" {
				continue
			}
			width, err := measure(text)
			if err != nil {
				return nil, err
			}
			if width > maxWidth {
				break
			}
			if !cut.blocked {
				bestEmergency = end
				if cut.legal {
					bestLegal = end
				}
			}
		}
		selected := bestLegal
		if selected < 0 {
			selected = bestEmergency
		}
		if selected <= start {
			return nil, ErrOverflow
		}
		lines = append(lines, strings.TrimSpace(raw[from:cuts[selected].offset]))
		if len(lines) > 128 {
			return nil, ErrOverflow
		}
		start = selected
		for start < len(cuts)-1 && strings.TrimSpace(raw[cuts[start].offset:cuts[start+1].offset]) == "" {
			start++
		}
	}
	if balance && len(lines) == 2 {
		// Prefer whitespace opportunities for short headings; CJK line breaks
		// are still available during greedy wrapping.
		bestScore := math.MaxFloat64
		best := lines
		for _, cut := range cuts[1 : len(cuts)-1] {
			if cut.blocked || !cut.legal {
				continue
			}
			prev, _ := utf8.DecodeLastRuneInString(raw[:cut.offset])
			next, _ := utf8.DecodeRuneInString(raw[cut.offset:])
			if !unicode.IsSpace(prev) && !unicode.IsSpace(next) {
				continue
			}
			left, right := strings.TrimSpace(raw[:cut.offset]), strings.TrimSpace(raw[cut.offset:])
			if left == "" || right == "" || strings.HasSuffix(left, "·") || strings.HasPrefix(right, "·") {
				continue
			}
			a, ea := measure(left)
			b, eb := measure(right)
			if ea != nil || eb != nil || a > maxWidth || b > maxWidth {
				continue
			}
			score := math.Abs(float64(a - b))
			if score < bestScore {
				bestScore = score
				best = []string{left, right}
			}
		}
		lines = best
	}
	return lines, nil
}
