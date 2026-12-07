package canvas

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	figcodec "github.com/godeps/gofig/codec"
	"golang.org/x/image/colornames"
)

func (s *nativeSession) layerPaints(spec *figcodec.LayerSpec, props map[string]any) error {
	fills, err := s.designFills(spec.Kind, props)
	if err != nil {
		return err
	}
	spec.Visual.Fills = fills
	return designStrokes(spec, props)
}

func (s *nativeSession) designFills(kind string, props map[string]any) ([]figcodec.LayerPaint, error) {
	var entries []any
	if raw, found := props["fills"]; found {
		var ok bool
		entries, ok = raw.([]any)
		if !ok {
			return nil, errors.New("Design JSX fills requires an array.")
		}
	}
	if raw, found := props["color"]; found {
		// 即使前景覆盖背景，仍验证作者提供的填充。
		if _, err := s.readDesignFills(entries); err != nil {
			return nil, err
		}
		if background := props["bg"]; background != nil && entries == nil {
			if _, _, err := s.designPaint(background); err != nil {
				return nil, err
			}
		}
		color, err := designColor(raw)
		if err != nil {
			return nil, err
		}
		return []figcodec.LayerPaint{solidDesignPaint(color)}, nil
	}
	if _, found := props["fills"]; !found {
		if bg, found := props["bg"]; found {
			entries = []any{bg}
		} else if kind == "TEXT" {
			return []figcodec.LayerPaint{solidDesignPaint(figcodec.Color{A: 1})}, nil
		} else {
			return nil, nil
		}
	}
	return s.readDesignFills(entries)
}

func (s *nativeSession) readDesignFills(entries []any) ([]figcodec.LayerPaint, error) {
	if len(entries) > 64 {
		return nil, errors.New("Design JSX permits at most 64 fills.")
	}
	fills := make([]figcodec.LayerPaint, 0, len(entries))
	for _, entry := range entries {
		paint, clear, err := s.designPaint(entry)
		if err != nil {
			return nil, err
		}
		if !clear {
			fills = append(fills, paint)
		}
	}
	return fills, nil
}

func solidDesignPaint(color figcodec.Color) figcodec.LayerPaint {
	opacity := color.A
	color.A = 1
	return figcodec.LayerPaint{Paint: figcodec.Paint{Kind: "SOLID", Color: color, Opacity: opacity, Visible: true}}
}

func (s *nativeSession) designPaint(raw any) (figcodec.LayerPaint, bool, error) {
	object, record := raw.(map[string]any)
	if !record || object["type"] == nil {
		color, err := designColor(raw)
		return solidDesignPaint(color), color.A == 0, err
	}
	paint := figcodec.LayerPaint{Paint: figcodec.Paint{Visible: true, Opacity: 1, Color: figcodec.Color{A: 1}}}
	kind, ok := object["type"].(string)
	if !ok {
		return paint, false, errors.New("A fill requires a paint type.")
	}
	paint.Kind = kind
	var specific []string
	var clear bool
	switch kind {
	case "SOLID":
		color, err := designColor(object["color"])
		if err != nil {
			return paint, false, err
		}
		paint, clear = solidDesignPaint(color), color.A == 0
	case "GRADIENT_LINEAR", "GRADIENT_RADIAL", "GRADIENT_ANGULAR", "GRADIENT_DIAMOND":
		gradient, err := designGradient(object)
		if err != nil {
			return paint, false, err
		}
		paint.Gradient = gradient
		specific = []string{"gradientStops", "gradientTransform"}
	case "IMAGE":
		if err := s.designImagePaint(&paint, object); err != nil {
			return paint, false, err
		}
		specific = []string{"imageHash", "imageScaleMode", "imageTransform", "imageRotation", "scale", "imageAdjustments"}
	case "PATTERN":
		var err error
		if err := designFallbackPaint(&paint, object); err != nil {
			return paint, false, err
		}
		if source, found, err := optionalString(object, "sourceNodeId"); err != nil {
			return paint, false, err
		} else if found {
			id, err := figcodec.ParseID(source)
			if err != nil {
				return paint, false, errors.New("A pattern sourceNodeId requires a FIG layer ID.")
			}
			paint.PatternSource = &id
		}
		if value, found, err := optionalNumber(object, "scale"); err != nil {
			return paint, false, err
		} else if found {
			paint.PatternScale = &value
		}
		if value, found, err := optionalNumber(object, "spacing"); err != nil {
			return paint, false, err
		} else if found {
			paint.PatternSpacing = &value
		}
		if raw, found := object["patternSpacing"]; found {
			value, err := designPaintVector(raw, "patternSpacing")
			if err != nil {
				return paint, false, err
			}
			paint.PatternSpacingVector = &value
		}
		if paint.PatternTileType, err = designEnum(object, "patternTileType", "RECTANGULAR", "HORIZONTAL_HEXAGONAL", "VERTICAL_HEXAGONAL"); err != nil {
			return paint, false, err
		}
		if paint.PatternVerticalAlignment, err = designEnum(object, "verticalAlignment", "START", "CENTER", "END"); err != nil {
			return paint, false, err
		}
		if paint.PatternHorizontalAlignment, err = designEnum(object, "horizontalAlignment", "START", "CENTER", "END"); err != nil {
			return paint, false, err
		}
		specific = []string{"sourceNodeId", "scale", "spacing", "patternSpacing", "patternTileType", "verticalAlignment", "horizontalAlignment"}
	case "NOISE":
		var err error
		if err := designFallbackPaint(&paint, object); err != nil {
			return paint, false, err
		}
		if paint.NoiseType, err = designEnum(object, "noiseType", "MULTITONE", "MONOTONE", "DUOTONE"); err != nil {
			return paint, false, err
		}
		if value, found, err := optionalNumber(object, "density"); err != nil {
			return paint, false, err
		} else if found {
			paint.NoiseDensity = &value
		}
		if raw, found := object["noiseSize"]; found {
			value, err := designPaintVector(raw, "noiseSize")
			if err != nil {
				return paint, false, err
			}
			paint.NoiseSize = &value
		}
		specific = []string{"noiseType", "density", "noiseSize"}
	case "CUSTOM":
		if err := designFallbackPaint(&paint, object); err != nil {
			return paint, false, err
		}
		if value, found, err := optionalString(object, "customEffectId"); err != nil {
			return paint, false, err
		} else if found {
			id, err := figcodec.ParseID(value)
			if err != nil {
				return paint, false, errors.New("A customEffectId requires a FIG layer ID.")
			}
			paint.CustomEffectID = &id
		}
		specific = []string{"customEffectId"}
	default:
		return paint, false, fmt.Errorf("Unsupported Design JSX paint type %q.", kind)
	}
	if err := designPaintOptions(&paint, object); err != nil {
		return paint, false, err
	}
	for key := range object {
		if !slices.Contains(specific, key) && !slices.Contains([]string{"type", "color", "opacity", "visible", "blendMode"}, key) {
			return paint, false, fmt.Errorf("Unsupported Design JSX paint property %q.", key)
		}
	}
	return paint, clear, nil
}

func designFallbackPaint(paint *figcodec.LayerPaint, props map[string]any) error {
	color, err := designColor(props["color"])
	if err != nil {
		return err
	}
	paint.Color = color
	return nil
}

func designPaintVector(raw any, name string) (figcodec.PaintVector, error) {
	object, ok := raw.(map[string]any)
	if !ok || len(object) != 2 {
		return figcodec.PaintVector{}, fmt.Errorf("Design JSX %s requires x and y numbers.", name)
	}
	x, xFound, xErr := optionalNumber(object, "x")
	y, yFound, yErr := optionalNumber(object, "y")
	if xErr != nil || yErr != nil || !xFound || !yFound {
		return figcodec.PaintVector{}, fmt.Errorf("Design JSX %s requires x and y numbers.", name)
	}
	return figcodec.PaintVector{X: x, Y: y}, nil
}

func designPaintOptions(paint *figcodec.LayerPaint, props map[string]any) error {
	if value, found, err := optionalNumber(props, "opacity"); err != nil || found && (value < 0 || value > 1) {
		return errors.New("Paint opacity must be between 0 and 1.")
	} else if found {
		paint.Opacity = value
	}
	if value, err := designBool(props, "visible"); err != nil {
		return err
	} else if value != nil {
		paint.Visible = *value
	}
	var err error
	paint.BlendMode, _, err = optionalString(props, "blendMode")
	paint.BlendMode = strings.ToUpper(paint.BlendMode)
	return err
}

func (s *nativeSession) designImagePaint(paint *figcodec.LayerPaint, props map[string]any) error {
	hash, found, err := optionalString(props, "imageHash")
	if err != nil || !found {
		return errors.New("A native image fill requires a registered imageHash.")
	}
	paint.ImageData, err = s.registeredImage(hash)
	if err != nil {
		return err
	}
	paint.ImageMode, err = designEnum(props, "imageScaleMode", "FILL", "FIT", "CROP", "TILE")
	if err != nil {
		return err
	}
	if paint.ImageMode == "" {
		paint.ImageMode = "FILL"
	}
	if transform, found := props["imageTransform"]; found {
		matrix, err := designPaintMatrix(transform)
		if err != nil {
			return err
		}
		paint.ImageTransform = &matrix
	}
	if paint.ImageRotation, _, err = optionalNumber(props, "imageRotation"); err != nil {
		return err
	}
	if raw, found := props["imageAdjustments"]; found {
		controls, ok := raw.(map[string]any)
		if !ok {
			return errors.New("Image adjustments require a numeric property map.")
		}
		data, err := json.Marshal(controls)
		if err != nil {
			return err
		}
		if err := json.Unmarshal(data, &paint.ImageAdjustments, json.RejectUnknownMembers(true)); err != nil {
			return fmt.Errorf("Invalid image adjustment: %w", err)
		}
		paint.ImageFilter = paint.ImageAdjustments != (figcodec.ImageAdjustments{})
	}
	paint.ImageScale, _, err = optionalNumber(props, "scale")
	return err
}

func designGradient(props map[string]any) (*figcodec.Gradient, error) {
	gradient := &figcodec.Gradient{Transform: [6]float32{1, 0, 0, 0, 1, 0}}
	if raw, found := props["gradientTransform"]; found {
		transform, err := designPaintMatrix(raw)
		if err != nil {
			return nil, err
		}
		gradient.Transform = transform
	}
	stops, ok := props["gradientStops"].([]any)
	if !ok || len(stops) < 2 || len(stops) > 512 {
		return nil, errors.New("A gradient requires 2 to 512 color stops.")
	}
	for _, raw := range stops {
		stop, ok := raw.(map[string]any)
		if !ok || len(stop) != 2 {
			return nil, errors.New("A gradient stop requires color and position.")
		}
		position, found, err := optionalNumber(stop, "position")
		if err != nil || !found {
			return nil, errors.New("A gradient stop requires a position.")
		}
		color, err := designColor(stop["color"])
		if err != nil {
			return nil, err
		}
		gradient.Stops = append(gradient.Stops, figcodec.ColorStop{Position: position, Color: color})
	}
	return gradient, nil
}

func designPaintMatrix(raw any) ([6]float32, error) {
	var matrix [6]float32
	var values [6]any
	switch value := raw.(type) {
	case []any:
		if len(value) != 2 {
			return matrix, errors.New("A paint transform requires two rows of three numbers.")
		}
		for i, rawRow := range value {
			row, ok := rawRow.([]any)
			if !ok || len(row) != 3 {
				return matrix, errors.New("A paint transform requires two rows of three numbers.")
			}
			copy(values[i*3:], row)
		}
	case map[string]any:
		if len(value) != 6 {
			return matrix, errors.New("A paint transform requires six matrix fields.")
		}
		for i, key := range [...]string{"m00", "m01", "m02", "m10", "m11", "m12"} {
			values[i] = value[key]
		}
	default:
		return matrix, errors.New("A paint transform requires a matrix.")
	}
	for i, rawNumber := range values {
		number, ok := rawNumber.(float64)
		if !ok || math.Abs(number) > 10_000_000 || math.IsNaN(number) {
			return matrix, errors.New("Invalid paint transform coordinate.")
		}
		matrix[i] = float32(number)
	}
	return matrix, nil
}

func designStrokes(spec *figcodec.LayerSpec, props map[string]any) error {
	base := figcodec.LayerStroke{Weight: 1}
	var err error
	if base.Cap, err = designEnum(props, "strokeCap", "NONE", "ROUND", "SQUARE", "ARROW_LINES", "ARROW_EQUILATERAL", "TRIANGLE_FILLED", "DIAMOND_FILLED", "CIRCLE_FILLED"); err != nil {
		return err
	}
	if base.Join, err = designEnum(props, "strokeJoin", "MITER", "ROUND", "BEVEL"); err != nil {
		return err
	}
	if base.Dashes, err = designDashes(props, "dashPattern"); err != nil {
		return err
	}
	if raw, found := props["strokeWeights"]; found {
		weights, ok := raw.(map[string]any)
		if !ok {
			return errors.New("Design JSX strokeWeights requires an object.")
		}
		base.SideWeights = new([4]float32)
		sides := []string{"top", "right", "bottom", "left"}
		for key := range weights {
			side := slices.Index(sides, key)
			if side < 0 {
				return fmt.Errorf("Unknown stroke weight side %q.", key)
			}
			if base.SideWeights[side], _, err = optionalNumber(weights, key); err != nil {
				return err
			}
		}
	}
	spec.Visual.Stroke = &base
	if raw, found := props["strokes"]; found {
		strokes, ok := raw.([]any)
		if !ok {
			return errors.New("Design JSX strokes requires an array.")
		}
		spec.Visual.Strokes = make([]figcodec.LayerPaint, 0, len(strokes))
		for i, entry := range strokes {
			stroke, ok := entry.(map[string]any)
			if !ok {
				return errors.New("Design JSX strokes requires stroke objects.")
			}
			if err := addDesignStroke(spec, base, stroke, i); err != nil {
				return err
			}
		}
		return nil
	}
	if raw, found := props["stroke"]; found {
		stroke := map[string]any{"color": raw}
		for key, target := range map[string]string{"strokeAlign": "align", "strokeWidth": "weight", "strokeDash": "dash"} {
			if value, found := props[key]; found {
				stroke[target] = value
			}
		}
		return addDesignStroke(spec, base, stroke, 0)
	}
	if value, found, err := optionalNumber(props, "strokeWidth"); err != nil {
		return err
	} else if found {
		base.Weight = value
	}
	if base.Align, err = designEnum(props, "strokeAlign", "INSIDE", "CENTER", "OUTSIDE"); err != nil {
		return err
	}
	if dashes, err := designDashes(props, "strokeDash"); err != nil {
		return err
	} else if dashes != nil {
		base.Dashes = dashes
	}
	if base.Weight == 1 && base.Align == "" && base.Cap == "" && base.Join == "" && base.Dashes == nil && base.SideWeights == nil {
		spec.Visual.Stroke = nil
	}
	return nil
}

func addDesignStroke(spec *figcodec.LayerSpec, base figcodec.LayerStroke, stroke map[string]any, index int) error {
	for key := range stroke {
		if !slices.Contains([]string{"type", "color", "opacity", "visible", "weight", "align", "dash", "cap", "join"}, key) {
			return fmt.Errorf("Unsupported Design JSX stroke property %q.", key)
		}
	}
	if kind, found := stroke["type"]; found && kind != "SOLID" {
		return errors.New("Design JSX strokes require solid colors.")
	}
	color, err := designColor(stroke["color"])
	if err != nil {
		return err
	}
	paint := solidDesignPaint(color)
	if err := designPaintOptions(&paint, stroke); err != nil {
		return err
	}
	if color.A == 0 {
		paint.Opacity = 0
	}
	base.Align = "INSIDE"
	if value, err := designEnum(stroke, "align", "INSIDE", "CENTER", "OUTSIDE"); err != nil {
		return err
	} else if value != "" {
		base.Align = value
	}
	if value, found, err := optionalNumber(stroke, "weight"); err != nil {
		return err
	} else if found {
		base.Weight = value
	}
	if value, err := designEnum(stroke, "cap", "NONE", "ROUND", "SQUARE", "ARROW_LINES", "ARROW_EQUILATERAL", "TRIANGLE_FILLED", "DIAMOND_FILLED", "CIRCLE_FILLED"); err != nil {
		return err
	} else if value != "" {
		base.Cap = value
	}
	if value, err := designEnum(stroke, "join", "MITER", "ROUND", "BEVEL"); err != nil {
		return err
	} else if value != "" {
		base.Join = value
	}
	if dashes, err := designDashes(stroke, "dash"); err != nil {
		return err
	} else if dashes != nil {
		base.Dashes = dashes
	}
	if index == 0 {
		spec.Visual.Stroke = &base
	} else {
		first := spec.Visual.Stroke
		if first.Weight != base.Weight || first.Align != base.Align || first.Cap != base.Cap || first.Join != base.Join || !slices.Equal(first.Dashes, base.Dashes) {
			return errors.New("FIG strokes on one layer must share width, alignment, cap, join and dashes.")
		}
	}
	spec.Visual.Strokes = append(spec.Visual.Strokes, paint)
	return nil
}

func designDashes(props map[string]any, key string) ([]float32, error) {
	raw, found := props[key]
	if !found {
		return nil, nil
	}
	dashes, ok := raw.([]any)
	if !ok || len(dashes) > 1024 {
		return nil, errors.New("A stroke dash pattern requires up to 1024 numbers.")
	}
	values := make([]float32, 0, len(dashes))
	for _, raw := range dashes {
		dash, ok := raw.(float64)
		if !ok || dash < 0 || dash > 10_000_000 || math.IsNaN(dash) {
			return nil, errors.New("A stroke dash interval must be nonnegative and finite.")
		}
		values = append(values, float32(dash))
	}
	return values, nil
}

func designColor(raw any) (figcodec.Color, error) {
	switch value := raw.(type) {
	case string:
		return parseColor(value)
	case map[string]any:
		var color figcodec.Color
		if len(value) != 4 {
			break
		}
		for key, channel := range map[string]*float32{"r": &color.R, "g": &color.G, "b": &color.B, "a": &color.A} {
			number, found, err := optionalNumber(value, key)
			if err != nil || !found || number < 0 || number > 1 {
				return figcodec.Color{}, fmt.Errorf("Invalid RGBA channel %q.", key)
			}
			*channel = number
		}
		return color, nil
	}
	return figcodec.Color{}, errors.New("Use a CSS color or an RGBA object.")
}

func parseColor(raw string) (figcodec.Color, error) {
	value := strings.ToLower(strings.TrimSpace(raw))
	if value == "none" || value == "transparent" {
		return figcodec.Color{}, nil
	}
	if named, found := colornames.Map[value]; found {
		return figcodec.Color{R: float32(named.R) / 255, G: float32(named.G) / 255, B: float32(named.B) / 255, A: 1}, nil
	}
	if value == "rebeccapurple" {
		value = "#663399"
	}
	if hex, found := strings.CutPrefix(value, "#"); found {
		switch len(hex) {
		case 3, 4:
			var expanded strings.Builder
			for _, digit := range hex {
				expanded.WriteRune(digit)
				expanded.WriteRune(digit)
			}
			hex = expanded.String()
			fallthrough
		case 6, 8:
			if len(hex) == 6 {
				hex += "ff"
			}
			if n, err := strconv.ParseUint(hex, 16, 32); err == nil {
				return figcodec.Color{R: float32(n>>24) / 255, G: float32(n>>16&255) / 255, B: float32(n>>8&255) / 255, A: float32(n&255) / 255}, nil
			}
		}
	}
	if function, body, found := strings.Cut(value, "("); found && strings.HasSuffix(body, ")") {
		if color, ok := designFunctionalColor(function, strings.TrimSuffix(body, ")")); ok {
			return color, nil
		}
	}
	return figcodec.Color{}, fmt.Errorf("Invalid paint color %.80q.", raw)
}

func designFunctionalColor(function, body string) (figcodec.Color, bool) {
	var parts []string
	if strings.Contains(body, ",") {
		if strings.Contains(body, "/") || function == "hwb" {
			return figcodec.Color{}, false
		}
		for item := range strings.SplitSeq(body, ",") {
			channel := strings.Fields(item)
			if len(channel) != 1 {
				return figcodec.Color{}, false
			}
			parts = append(parts, channel[0])
		}
		if len(parts) != 3 && len(parts) != 4 {
			return figcodec.Color{}, false
		}
	} else {
		channels, alpha, slash := strings.Cut(body, "/")
		parts = strings.Fields(channels)
		if len(parts) != 3 {
			return figcodec.Color{}, false
		}
		if slash {
			alphaFields := strings.Fields(alpha)
			if len(alphaFields) != 1 {
				return figcodec.Color{}, false
			}
			parts = append(parts, alphaFields[0])
		}
	}
	var valid bool
	alpha := 1.0
	if len(parts) == 4 {
		alpha, valid = designCSSChannel(parts[3], 1, false)
		if !valid {
			return figcodec.Color{}, false
		}
	}
	var r, g, b float64
	switch function {
	case "rgb", "rgba":
		var okR, okG, okB bool
		r, okR = designCSSChannel(parts[0], 255, false)
		g, okG = designCSSChannel(parts[1], 255, false)
		b, okB = designCSSChannel(parts[2], 255, false)
		valid = okR && okG && okB
	case "hsl", "hsla", "hwb":
		hue, okH := designHue(parts[0])
		second, okS := designCSSChannel(parts[1], 100, true)
		third, okT := designCSSChannel(parts[2], 100, true)
		valid = okH && okS && okT
		if function == "hwb" {
			if sum := second + third; sum >= 1 {
				r, g, b = second/sum, second/sum, second/sum
			} else {
				r, g, b = designHSL(hue, 1, .5)
				scale := 1 - second - third
				r, g, b = second+r*scale, second+g*scale, second+b*scale
			}
		} else {
			r, g, b = designHSL(hue, second, third)
		}
	default:
		valid = false
	}
	return figcodec.Color{R: float32(r), G: float32(g), B: float32(b), A: float32(alpha)}, valid
}

func designCSSChannel(raw string, scale float64, percentRequired bool) (float64, bool) {
	value, percent := strings.CutSuffix(raw, "%")
	if percent {
		scale = 100
	}
	number, err := strconv.ParseFloat(value, 64)
	return max(0, min(1, number/scale)), err == nil && !math.IsInf(number, 0) && !math.IsNaN(number) && (!percentRequired || percent)
}

func designHue(raw string) (float64, bool) {
	scale := 360.0
	for _, unit := range []struct {
		suffix string
		scale  float64
	}{{"grad", 400}, {"rad", 2 * math.Pi}, {"turn", 1}, {"deg", 360}} {
		if value, found := strings.CutSuffix(raw, unit.suffix); found {
			raw, scale = value, unit.scale
			break
		}
	}
	hue, err := strconv.ParseFloat(raw, 64)
	hue = math.Mod(hue/scale, 1)
	if hue < 0 {
		hue++
	}
	return hue, err == nil && !math.IsNaN(hue)
}

func designHSL(hue, saturation, lightness float64) (float64, float64, float64) {
	a := saturation * min(lightness, 1-lightness)
	channel := func(offset float64) float64 {
		k := math.Mod(offset+hue*12, 12)
		return lightness - a*max(-1, min(k-3, 9-k, 1))
	}
	return channel(0), channel(8), channel(4)
}
