package canvas

import (
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/image/colornames"

	figcodec "github.com/godeps/gofig/codec"
	"github.com/godeps/gofig/design"
	"github.com/godeps/gofig/operations"
)

var mutationGradientDirections = []string{"top-bottom", "bottom-top", "left-right", "right-left"}

func (s *nativeSession) setFill(arguments jsontext.Value) (Reply, error) {
	var input struct {
		ID       string  `json:"id"`
		Color    string  `json:"color"`
		End      *string `json:"color_end"`
		Gradient *string `json:"gradient"`
	}
	if err := readMutationArgs(arguments, &input); err != nil {
		return Reply{}, err
	}
	occurrence := strings.Contains(input.ID, "/")
	var id figcodec.ID
	if occurrence {
		if _, err := s.occurrenceOwner(input.ID); err != nil {
			return Reply{}, err
		}
	} else {
		var err error
		id, err = figcodec.ParseID(input.ID)
		if err != nil || !s.canEdit(id) {
			return Reply{}, errors.New("Fill changes must stay within the selected layers.")
		}
		if slot, ok := s.generatedSlot(id); ok {
			return s.mutateGeneratedSlot(id, slot, arguments, (*nativeSession).setFill)
		}
		input.ID = id.String()
	}
	color, err := parseMutationColor(input.Color)
	if err != nil {
		return Reply{}, err
	}
	var stop figcodec.Color
	if input.End != nil {
		stop, err = parseMutationColor(*input.End)
		if err != nil {
			return Reply{}, err
		}
	}
	if input.Gradient != nil && !slices.Contains(mutationGradientDirections, *input.Gradient) {
		return Reply{}, errors.New("Invalid gradient direction.")
	}
	result := map[string]any{"id": input.ID}
	if input.End != nil && input.Gradient != nil {
		if occurrence {
			err = s.doc.SetOccurrenceLinearFill(s.ctx, input.ID, color, stop, *input.Gradient)
		} else {
			err = s.doc.SetLinearFill(s.ctx, id, color, stop, *input.Gradient)
		}
		if err != nil {
			return Reply{}, err
		}
		result["gradient"], result["start"], result["end"] = *input.Gradient, canvasColor(color), canvasColor(stop)
	} else {
		if occurrence {
			err = s.doc.SetOccurrenceAppearance(s.ctx, input.ID, figcodec.OccurrenceAppearanceChange{Fill: &color})
		} else {
			err = s.doc.Edit(func(draft *figcodec.Document) error {
				return operations.ApplyCodecDraft(s.ctx, draft, operations.Operation{Op: "set-fill", ID: id.String(), Color: &design.Color{R: color.R, G: color.G, B: color.B, A: color.A}})
			})
		}
		if err != nil {
			return Reply{}, err
		}
		result["color"] = canvasColor(color)
	}
	s.revision++
	return marshalNativeReply(result)
}

func (s *nativeSession) setStroke(arguments jsontext.Value) (Reply, error) {
	var input struct {
		ID          string          `json:"id"`
		Color       *string         `json:"color"`
		Weight      *mutationNumber `json:"weight"`
		Align       *string         `json:"align"`
		Cap         *string         `json:"cap"`
		Join        *string         `json:"join"`
		DashPattern *[]float32      `json:"dash_pattern"`
		SideWeights *[]float32      `json:"side_weights"`
		Independent *bool           `json:"independent"`
	}
	if err := readMutationArgs(arguments, &input); err != nil {
		return Reply{}, err
	}
	occurrence := strings.Contains(input.ID, "/")
	var id figcodec.ID
	if occurrence {
		if _, err := s.occurrenceOwner(input.ID); err != nil {
			return Reply{}, err
		}
	} else {
		var err error
		id, err = figcodec.ParseID(input.ID)
		if err != nil || !s.canEdit(id) {
			return Reply{}, errors.New("Stroke changes must stay within the selected layers.")
		}
		if slot, ok := s.generatedSlot(id); ok {
			return s.mutateGeneratedSlot(id, slot, arguments, (*nativeSession).setStroke)
		}
		input.ID = id.String()
		if s.generatedTarget == id && input.Color != nil {
			if input.Weight == nil {
				input.Weight = new(mutationNumber(1))
			}
			if input.Align == nil {
				input.Align = new("INSIDE")
			}
		}
	}
	change := figcodec.StrokeChange{Weight: (*float32)(input.Weight), Align: input.Align, Cap: input.Cap, Join: input.Join,
		DashPattern: input.DashPattern, Independent: input.Independent}
	result := map[string]any{"id": input.ID}
	if input.Color != nil {
		color, err := parseMutationColor(*input.Color)
		if err != nil {
			return Reply{}, err
		}
		change.Color = &color
		result["color"] = canvasColor(color)
	}
	if input.SideWeights != nil {
		if len(*input.SideWeights) != 4 {
			return Reply{}, errors.New("Supply exactly four side widths in top, right, bottom, left order.")
		}
		change.SideWeights = new([4]float32(*input.SideWeights))
	}
	var node figcodec.Node
	var err error
	if occurrence {
		node, err = s.doc.SetOccurrenceStroke(s.ctx, input.ID, change)
	} else {
		node, err = s.setPhysicalStroke(id, change)
	}
	if err != nil {
		return Reply{}, err
	}
	s.revision++
	result["weight"], result["independent"] = node.StrokeWeight, node.IndependentStrokeWeights
	return marshalNativeReply(result)
}

func (s *nativeSession) setPhysicalStroke(id figcodec.ID, change figcodec.StrokeChange) (figcodec.Node, error) {
	node, _ := s.doc.Node(id)
	if (node.Kind == "TEXT" || node.Kind == "TEXT_PATH") && s.generatedTarget != id {
		return figcodec.Node{}, errors.New("This text layer needs more stroke rendering support.")
	}
	paints, err := figcodec.NewStyleResolver(s.doc).Paints(s.ctx, id, true)
	if err != nil {
		return figcodec.Node{}, err
	}
	if len(paints) == 0 && change.Color == nil {
		return figcodec.Node{}, errors.New("A new stroke needs a color.")
	}
	if err := s.doc.SetStroke(s.ctx, id, change); err != nil {
		return figcodec.Node{}, err
	}
	node, _ = s.doc.Node(id)
	return node, nil
}

func parseMutationColor(raw string) (figcodec.Color, error) {
	value := strings.ToLower(strings.TrimSpace(raw))
	switch value {
	case "none", "transparent":
		return figcodec.Color{}, nil
	case "rebeccapurple":
		value = "#663399"
	}
	if named, exists := colornames.Map[value]; exists {
		return figcodec.Color{R: float32(named.R) / 255, G: float32(named.G) / 255, B: float32(named.B) / 255, A: 1}, nil
	}
	if color, valid := mutationHexColor(value); valid {
		if color.A == 0 {
			return figcodec.Color{}, nil
		}
		return color, nil
	}
	if kind, args, found := strings.Cut(value, "("); found {
		if body, ended := strings.CutSuffix(args, ")"); ended {
			if color, err := mutationFunctionalColor(kind, body); err == nil {
				return color, nil
			}
		}
	}
	return figcodec.Color{}, fmt.Errorf("Invalid paint color %q.", raw)
}

func mutationHexColor(raw string) (figcodec.Color, bool) {
	digits, found := strings.CutPrefix(raw, "#")
	if !found {
		return figcodec.Color{}, false
	}
	switch len(digits) {
	case 3, 4:
		var expanded strings.Builder
		for _, digit := range digits {
			expanded.WriteRune(digit)
			expanded.WriteRune(digit)
		}
		digits = expanded.String()
	case 6, 8:
	default:
		return figcodec.Color{}, false
	}
	if len(digits) == 6 {
		digits += "ff"
	}
	value, err := strconv.ParseUint(digits, 16, 32)
	if err != nil {
		return figcodec.Color{}, false
	}
	return figcodec.Color{
		R: float32(value>>24) / 255, G: float32(value>>16&255) / 255,
		B: float32(value>>8&255) / 255, A: float32(value&255) / 255,
	}, true
}

func mutationFunctionalColor(kind, body string) (figcodec.Color, error) {
	var args []string
	var alpha string
	if strings.Contains(body, ",") {
		if strings.Contains(body, "/") || kind == "hwb" {
			return figcodec.Color{}, errors.New("Invalid comma-separated CSS color.")
		}
		args = strings.Split(body, ",")
		if len(args) == 4 {
			alpha, args = strings.TrimSpace(args[3]), args[:3]
			if alpha == "" {
				return figcodec.Color{}, errors.New("Missing CSS alpha.")
			}
		}
	} else {
		channels, opacity, found := strings.Cut(body, "/")
		args = strings.Fields(channels)
		alpha = strings.TrimSpace(opacity)
		if found && alpha == "" {
			return figcodec.Color{}, errors.New("Missing CSS alpha.")
		}
	}
	if len(args) != 3 {
		return figcodec.Color{}, errors.New("CSS color requires three channels.")
	}
	opacity := float64(1)
	if alpha != "" {
		var err error
		opacity, err = mutationColorChannel(alpha, 1)
		if err != nil {
			return figcodec.Color{}, err
		}
	}
	var channels [3]float64
	switch kind {
	case "rgb", "rgba":
		for i, arg := range args {
			value, err := mutationColorChannel(strings.TrimSpace(arg), 255)
			if err != nil {
				return figcodec.Color{}, err
			}
			channels[i] = value
		}
	case "hsl", "hsla", "hwb":
		hue, err := mutationColorHue(strings.TrimSpace(args[0]))
		if err != nil {
			return figcodec.Color{}, err
		}
		var values [2]float64
		for i, arg := range args[1:] {
			arg = strings.TrimSpace(arg)
			if !strings.HasSuffix(arg, "%") {
				return figcodec.Color{}, errors.New("CSS saturation, lightness, whiteness and blackness require percentages.")
			}
			values[i], err = mutationColorChannel(arg, 1)
			if err != nil {
				return figcodec.Color{}, err
			}
		}
		channels = mutationHueChannels(kind, hue, values[0], values[1])
	default:
		return figcodec.Color{}, errors.New("Unsupported CSS color function.")
	}
	if opacity == 0 {
		return figcodec.Color{}, nil
	}
	return figcodec.Color{R: float32(channels[0]), G: float32(channels[1]), B: float32(channels[2]), A: float32(opacity)}, nil
}

func mutationColorChannel(raw string, scale float64) (float64, error) {
	if percentage, found := strings.CutSuffix(raw, "%"); found {
		raw, scale = percentage, 100
	}
	value, err := toolNumberValue(raw)
	return min(max(value/scale, 0), 1), err
}

func mutationColorHue(raw string) (float64, error) {
	scale := float64(1)
	for _, unit := range []struct {
		suffix string
		scale  float64
	}{{"turn", 360}, {"grad", .9}, {"rad", 180 / math.Pi}, {"deg", 1}} {
		if value, found := strings.CutSuffix(raw, unit.suffix); found {
			raw, scale = value, unit.scale
			break
		}
	}
	value, err := toolNumberValue(raw)
	return math.Mod(math.Mod(value*scale, 360)+360, 360) / 60, err
}

func mutationHueChannels(kind string, hue, first, second float64) [3]float64 {
	var channels [3]float64
	for i, offset := range [...]float64{0, 8, 4} {
		k := math.Mod(2*hue+offset, 12)
		base := (1 - max(-1, min(k-3, 9-k, 1))) / 2
		if kind == "hwb" {
			if first+second >= 1 {
				channels[i] = first / (first + second)
			} else {
				channels[i] = base*(1-first-second) + first
			}
		} else {
			a := first * min(second, 1-second)
			channels[i] = second + a*(2*base-1)
		}
	}
	return channels
}
