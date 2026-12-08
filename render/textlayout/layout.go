package textlayout

import (
	"errors"
	"math"
	"strings"
	"unicode"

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

func tryTextSize(catalog *fontfallback.Catalog, text, family string, size float64, width, height int, balance bool, phrases []string) (fittedText, error) {
	// Reserve a small right inset for anti-aliased right-side bearings.
	measure := func(text string) (int, error) {
		advance, err := catalog.MeasureLine(text, size, family)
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

func wrapParagraph(raw string, maxWidth int, measure func(string) (int, error), balance bool, phrases []string) ([]string, error) {
	if maxWidth < 5 {
		return nil, ErrOverflow
	}
	runes := []rune(strings.TrimSpace(raw))
	if len(runes) == 0 {
		return []string{""}, nil
	}
	lines := make([]string, 0, 4)
	for start := 0; start < len(runes); {
		end, bestSpace := start, -1
		for end < len(runes) {
			if unicode.IsSpace(runes[end]) && end > start {
				bestSpace = end
			}
			text := strings.TrimRightFunc(string(runes[start:end+1]), unicode.IsSpace)
			if text == "" {
				end++
				continue
			}
			mw, err := measure(text)
			if err != nil {
				return nil, err
			}
			if mw > maxWidth {
				break
			}
			end++
		}
		if end == len(runes) {
			lines = append(lines, strings.TrimSpace(string(runes[start:])))
			break
		}
		if end == start {
			return nil, ErrOverflow
		}
		cut := end
		if bestSpace > start && bestSpace < end {
			cut = bestSpace
		}
		if cut > start && cut < len(runes) && breakInsidePhrase(runes, cut, phrases) {
			allowed := false
			for i := cut - 1; i > start; i-- {
				if unicode.IsSpace(runes[i]) && !breakInsidePhrase(runes, i, phrases) {
					cut = i
					allowed = true
					break
				}
			}
			if !allowed {
				return nil, ErrOverflow
			} // honour phrase constraint; try smaller font
		}
		line := strings.TrimSpace(string(runes[start:cut]))
		if line == "" {
			return nil, ErrOverflow
		}
		lines = append(lines, line)
		start = cut
		for start < len(runes) && unicode.IsSpace(runes[start]) {
			start++
		}
	}
	if balance && len(lines) == 2 {
		// For short product headlines a balanced pair looks more intentional
		// than a greedily filled first line and a stranded two-word tail.
		// Prefer whitespace boundaries, keeping the separator · attached
		// to its neighboring phrase rather than dangling at either edge.
		bestScore := math.MaxFloat64
		best := lines
		for i := 1; i < len(runes); i++ {
			if !unicode.IsSpace(runes[i]) || breakInsidePhrase(runes, i, phrases) {
				continue
			}
			left := strings.TrimSpace(string(runes[:i]))
			right := strings.TrimSpace(string(runes[i:]))
			if left == "" || right == "" {
				continue
			}
			if strings.HasSuffix(left, "·") || strings.HasPrefix(right, "·") {
				continue
			}
			a, errA := measure(left)
			b, errB := measure(right)
			if errA != nil || errB != nil || a > maxWidth || b > maxWidth {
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

// breakInsidePhrase identifies illegal word boundaries for agent-supplied
// semantic units, without assuming Western scripts or splitting glyph clusters.
func breakInsidePhrase(text []rune, position int, phrases []string) bool {
	for _, phrase := range phrases {
		if phrase == "" {
			continue
		}
		needle := []rune(phrase)
		for start := 0; start+len(needle) <= len(text); start++ {
			if start < position && position < start+len(needle) && string(text[start:start+len(needle)]) == phrase {
				return true
			}
		}
	}
	return false
}
