package codec

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
)

// LiveList reports authored list paragraphs without an imported typesetting cache.
// A partial archived cache still follows the original strict outline validation.
func LiveList(source, derived map[string]any) bool {
	if !hasSourceTextList(source) {
		return false
	}
	for _, key := range []string{"glyphs", "baselines", "logicalIndexToCharacterOffsetMap"} {
		if entries, _ := derived[key].([]any); len(entries) != 0 {
			return false
		}
	}
	return true
}

// ListParagraph contains the marker and paragraph metrics used to shape a single editable paragraph.
type ListParagraph struct {
	Marker, Direction            string
	Level, Group, Ordinal        int
	Ordered                      bool
	Indent, Spacing, ListSpacing float32
}

// LiveParagraphs resolves the authored UTF-16 paragraph records without changing the FIG.
// A deeper item keeps the shallower counter; plain paragraphs and changes of list type restart it.
func LiveParagraphs(n Node, source map[string]any) ([]ListParagraph, error) {
	rows, _ := source["lines"].([]any)
	if len(rows) == 0 || len(rows) > 4096 || len(rows) != strings.Count(n.Text, "\n")+1 {
		return nil, fmt.Errorf("invalid live list paragraph count")
	}
	table := TextStyleTable(source)
	var levels [5]string
	var counts [5]int
	group := -1
	result := make([]ListParagraph, len(rows))
	for i, value := range rows {
		line, ok := value.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("invalid list paragraph %d", i)
		}
		fields := maps.Clone(line)
		p := ListParagraph{Indent: n.ParagraphIndent, Spacing: n.ParagraphSpacing, ListSpacing: n.ListSpacing}
		kind, _ := fields["lineType"].(string)
		level, _ := fields["indentationLevel"].(int32)
		switch kind {
		case "PLAIN":
			if level != 0 {
				return nil, fmt.Errorf("unexpected plain paragraph indentation")
			}
			clear(levels[:])
			clear(counts[:])
			group = -1
		case "UNORDERED_LIST", "ORDERED_LIST":
			if level < 1 || level > int32(len(levels)) {
				return nil, fmt.Errorf("invalid list nesting level %d", level)
			}
			ix := int(level) - 1
			if levels[ix] != kind {
				counts[ix] = 0
				if !slices.ContainsFunc(levels[:ix], func(s string) bool { return s != "" }) {
					group = i
				}
			}
			if group < 0 {
				group = i
			}
			counts[ix]++
			levels[ix] = kind
			clear(levels[ix+1:])
			clear(counts[ix+1:])
			p.Level, p.Group, p.Ordinal = int(level), group, counts[ix]
			p.Ordered = kind == "ORDERED_LIST"
			p.Marker = "•"
			if p.Ordered {
				p.Marker = listNumber(p.Ordinal, p.Level) + "."
			}
		default:
			return nil, fmt.Errorf("unknown list paragraph type %q", kind)
		}
		fields["lineType"] = "PLAIN"
		fields["indentationLevel"] = int32(0)
		if _, ok := fields["isFirstLineOfList"].(bool); ok {
			fields["isFirstLineOfList"] = false
		}
		if dir, _ := fields["sourceDirectionality"].(string); dir == "LTR" || dir == "RTL" {
			p.Direction = dir
			fields["sourceDirectionality"] = "AUTO"
		}
		var spacing map[string]any
		if sid, _ := fields["styleId"].(int32); sid != 0 {
			spacing = table[uint32(sid)]
			if spacing == nil {
				return nil, fmt.Errorf("unknown paragraph style %d", sid)
			}
			fields["styleId"] = int32(0)
		}
		if err := checkComponentTextLine(fields); err != nil {
			return nil, err
		}
		if err := p.applySpacing(spacing); err != nil {
			return nil, err
		}
		result[i] = p
	}
	return result, nil
}

func (p *ListParagraph) applySpacing(row map[string]any) error {
	for _, item := range [...]struct {
		key string
		dst *float32
	}{{"paragraphSpacing", &p.Spacing}, {"paragraphIndent", &p.Indent}, {"listSpacing", &p.ListSpacing}} {
		if raw, present := row[item.key]; present {
			value, ok := raw.(float32)
			if !ok {
				return fmt.Errorf("列表段落的 %s 无效", item.key)
			}
			*item.dst = value
		}
		if !finite(*item.dst) || *item.dst < 0 {
			return fmt.Errorf("列表段落的 %s 无效", item.key)
		}
	}
	return nil
}

func listNumber(n, level int) string {
	switch (level - 1) % 3 {
	case 1:
		var rev []byte
		for n > 0 {
			n--
			rev = append(rev, 'a'+byte(n%26))
			n /= 26
		}
		slices.Reverse(rev)
		return string(rev)
	case 2:
		var s strings.Builder
		for _, part := range []struct {
			n int
			s string
		}{{1000, "m"}, {900, "cm"}, {500, "d"}, {400, "cd"}, {100, "c"}, {90, "xc"}, {50, "l"}, {40, "xl"}, {10, "x"}, {9, "ix"}, {5, "v"}, {4, "iv"}, {1, "i"}} {
			for n >= part.n {
				s.WriteString(part.s)
				n -= part.n
			}
		}
		return s.String()
	default:
		return strconv.Itoa(n)
	}
}
