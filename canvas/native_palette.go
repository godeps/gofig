package canvas

import (
	"cmp"
	"encoding/hex"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf16"

	figcodec "github.com/godeps/gofig/codec"
)

type paletteSample struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Reason string `json:"reason,omitempty"`
}

type paletteColor struct {
	Hex      string          `json:"hex"`
	Fills    int             `json:"fills"`
	Strokes  int             `json:"strokes"`
	Nodes    int             `json:"nodes"`
	Examples []paletteSample `json:"examples"`
}

func (s *nativeSession) getPalette(arguments jsontext.Value) (Reply, error) {
	var input struct {
		Root jsontext.Value `json:"root_id"`
	}
	if err := readNativeArgs(arguments, &input); err != nil {
		return Reply{}, err
	}
	root, occurrence, err := s.paletteRoot(input.Root)
	if err != nil {
		return Reply{}, err
	}
	reader := s
	if slot, ok := s.generatedSlot(root); ok {
		reader, err = s.generatedReader(slot.owner, map[uint32]figcodec.ID{slot.slot: root})
		if err != nil {
			return Reply{}, err
		}
	}
	layers, err := figcodec.NewStyleResolver(reader.doc).ReadPalette(s.ctx, root, occurrence)
	if err != nil {
		return Reply{}, err
	}
	colors := make(map[[3]byte]*paletteColor)
	var ordered []*paletteColor
	var total int
	for _, layer := range layers {
		if layer.SkipReason != "" {
			continue
		}
		total++
		seen := make(map[[3]byte]bool)
		for _, stroke := range [...]bool{false, true} {
			for color := range layer.SolidColors(stroke) {
				key := figcodec.PaletteRGBKey(color)
				entry := colors[key]
				if entry == nil {
					entry = &paletteColor{Hex: rgbHex(key)}
					colors[key] = entry
					ordered = append(ordered, entry)
				}
				if stroke {
					entry.Strokes++
				} else {
					entry.Fills++
				}
				if !seen[key] {
					entry.Nodes++
					if len(entry.Examples) < 3 {
						entry.Examples = append(entry.Examples, paletteLayerSample(layer))
					}
					seen[key] = true
				}
			}
		}
	}
	slices.SortStableFunc(ordered, func(a, b *paletteColor) int {
		return cmp.Compare(b.Fills+b.Strokes, a.Fills+a.Strokes)
	})
	skipped, samples := paletteSkips(layers)
	return marshalNativeReply(map[string]any{
		"rootId": cmp.Or(occurrence, root.String()), "totalNodes": total, "skippedNodes": skipped,
		"skipped": samples, "totalColors": len(ordered), "truncated": len(ordered) > 64,
		"colors": ordered[:min(len(ordered), 64)],
	})
}

type requestedColor struct {
	From    string `json:"from"`
	To      string `json:"to"`
	Fills   int    `json:"fills"`
	Strokes int    `json:"strokes"`
}

func (s *nativeSession) replaceColors(arguments jsontext.Value) (Reply, error) {
	var input struct {
		Root     jsontext.Value `json:"root_id"`
		Mappings []struct {
			From string `json:"from"`
			To   string `json:"to"`
		} `json:"mappings"`
	}
	if err := readNativeArgs(arguments, &input); err != nil {
		return Reply{}, err
	}
	if len(input.Mappings) < 1 || len(input.Mappings) > 16 {
		return Reply{}, errors.New("Use one to sixteen solid color mappings.")
	}
	replacements := make(map[[3]byte]figcodec.Color, len(input.Mappings))
	keys := make([][3]byte, len(input.Mappings))
	changes := make([]requestedColor, len(input.Mappings))
	// 输入仅允许 from 和 to。计数字段由实际写入结果计算。
	for i, mapping := range input.Mappings {
		key, err := parsePaletteHex(mapping.From)
		if err != nil {
			return Reply{}, err
		}
		target, err := parsePaletteHex(mapping.To)
		if err != nil {
			return Reply{}, err
		}
		if _, duplicate := replacements[key]; duplicate || key == target {
			return Reply{}, errors.New("Source colors must be unique and differ from the replacement.")
		}
		keys[i] = key
		replacements[key] = figcodec.Color{
			R: float32(target[0]) / 255, G: float32(target[1]) / 255, B: float32(target[2]) / 255, A: 1,
		}
		changes[i] = requestedColor{From: rgbHex(key), To: rgbHex(target)}
	}
	root, occurrence, err := s.paletteRoot(input.Root)
	if err != nil {
		return Reply{}, err
	}
	if !s.canEdit(root) {
		return Reply{}, errors.New("Color replacements must stay within the selected layers.")
	}
	if slot, ok := s.generatedSlot(root); ok {
		return s.mutateGeneratedSlot(root, slot, arguments, (*nativeSession).replaceColors)
	}
	result, err := s.doc.ReplacePaletteColors(s.ctx, root, occurrence, replacements)
	if err != nil {
		return Reply{}, err
	}
	unmatched := make([]string, 0)
	for i, key := range keys {
		count := result.Counts[key]
		changes[i].Fills, changes[i].Strokes = count.Fills, count.Strokes
		if count.Fills+count.Strokes == 0 {
			unmatched = append(unmatched, changes[i].From)
		}
	}
	if result.Updated != 0 {
		s.revision++
	}
	skipped, samples := paletteSkips(result.Layers)
	return marshalNativeReply(map[string]any{
		"rootId": cmp.Or(occurrence, root.String()), "updatedNodes": result.Updated, "skippedNodes": skipped,
		"skipped": samples, "mappings": changes, "unmatchedSources": unmatched,
	})
}

func (s *nativeSession) paletteRoot(value jsontext.Value) (figcodec.ID, string, error) {
	root := s.page
	var occurrence string
	if len(value) != 0 {
		var supplied string
		if err := json.Unmarshal(value, &supplied); err != nil || len(supplied) == 0 || len(supplied) > 128 {
			return root, "", errors.New("Use a layer ID of 1 to 128 characters for the palette root.")
		}
		owner, _, placed := strings.Cut(supplied, "/")
		var err error
		root, err = figcodec.ParseID(owner)
		if err != nil {
			return root, "", err
		}
		if placed {
			occurrence = supplied
		}
	}
	pageLayer := root
	if slot, ok := s.generatedSlot(root); ok && occurrence == "" {
		pageLayer = slot.owner
	}
	if !s.doc.Within(s.page, pageLayer) || s.doc.IsUnprojectedInstanceDescendant(pageLayer) {
		return root, "", errors.New("The palette root must be on the current page.")
	}
	return root, occurrence, nil
}

func paletteSkips(layers []figcodec.PaletteLayer) (int, []paletteSample) {
	var skipped int
	samples := make([]paletteSample, 0, min(len(layers), 20))
	for _, layer := range layers {
		if layer.SkipReason != "" {
			skipped++
			if len(samples) < 20 {
				samples = append(samples, paletteLayerSample(layer))
			}
		}
	}
	return skipped, samples
}

func paletteLayerSample(layer figcodec.PaletteLayer) paletteSample {
	var units int
	for i, r := range layer.Name {
		units += utf16.RuneLen(r)
		if units > 100 {
			return paletteSample{ID: layer.ID, Name: layer.Name[:i], Reason: layer.SkipReason}
		}
	}
	return paletteSample{ID: layer.ID, Name: layer.Name, Reason: layer.SkipReason}
}

func parsePaletteHex(color string) ([3]byte, error) {
	var rgb [3]byte
	if len(color) != 7 || color[0] != '#' {
		return rgb, errors.New("Color mappings require exact #RRGGBB colors.")
	}
	if _, err := hex.Decode(rgb[:], []byte(color[1:])); err != nil {
		return rgb, errors.New("Color mappings require exact #RRGGBB colors.")
	}
	return rgb, nil
}

func rgbHex(rgb [3]byte) string {
	return fmt.Sprintf("#%02X%02X%02X", rgb[0], rgb[1], rgb[2])
}
