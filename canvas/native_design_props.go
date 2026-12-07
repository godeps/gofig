package canvas

import (
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"

	figcodec "github.com/godeps/gofig/codec"
	figrender "github.com/godeps/gofig/render"
)

var designPropAliases = map[string][]string{
	"w": {"width"}, "h": {"height"}, "bg": {"fill", "background", "backgroundColor"},
	"stroke": {"border", "borderColor"}, "strokeWidth": {"borderWidth"},
	"rounded": {"cornerRadius", "borderRadius"}, "rotate": {"rotation"}, "p": {"padding"},
	"justify": {"justifyContent"}, "items": {"align", "alignItems"}, "size": {"fontSize"}, "font": {"fontFamily"},
	"weight": {"fontWeight"}, "textAlign": {"textAlignHorizontal", "textHorizontalAlignment"},
	"textAlignVertical": {"textVerticalAlignment"},
	"colStart":          {"col"}, "rowStart": {"row"},
}

var designStyleProps = map[string]struct {
	prop string
	px   bool
}{
	"background": {"bg", false}, "backgroundColor": {"bg", false}, "color": {"color", false},
	"borderColor": {"stroke", false}, "borderWidth": {"strokeWidth", true}, "borderRadius": {"rounded", true},
	"fontSize": {"size", true}, "fontWeight": {"weight", false},
	"width": {"w", true}, "height": {"h", true}, "opacity": {"opacity", false},
}

func designProps(node designElement) (map[string]any, error) {
	props := make(map[string]any, len(node.props))
	for _, key := range slices.Sorted(maps.Keys(node.props)) {
		value := node.props[key]
		canonical := key
		for name, aliases := range designPropAliases {
			if slices.Contains(aliases, key) {
				canonical = name
				break
			}
		}
		if !designPropSupported(node.tag, canonical) {
			return nil, fmt.Errorf("Unsupported Design JSX prop %q on <%s>.", key, node.tag)
		}
		if value != nil && key == canonical {
			props[key] = value
		}
	}
	for canonical, aliases := range designPropAliases {
		if _, found := props[canonical]; found {
			continue
		}
		for _, key := range aliases {
			if value := node.props[key]; value != nil {
				props[canonical] = value
				break
			}
		}
	}
	if raw, found := props["style"]; found {
		style, ok := raw.(map[string]any)
		if !ok {
			return nil, errors.New("Design JSX style requires a literal object.")
		}
		// 排序固定报错与别名顺序，background 先于 backgroundColor。
		for _, key := range slices.Sorted(maps.Keys(style)) {
			value := style[key]
			entry, known := designStyleProps[key]
			if !known || !designPropSupported(node.tag, entry.prop) {
				return nil, fmt.Errorf("Unsupported style property %q on <%s>.", key, node.tag)
			}
			if props[entry.prop] != nil || value == nil {
				continue
			}
			if entry.px {
				if raw, ok := value.(string); ok {
					number, err := designCSSLength(raw)
					if err != nil {
						return nil, fmt.Errorf("Invalid %s CSS length.", key)
					}
					value = number
				}
			}
			props[entry.prop] = value
		}
	}
	for _, alias := range []struct{ source, target string }{{"top", "y"}, {"left", "x"}} {
		if value, found := props[alias.source]; found {
			props[alias.target] = value
		}
	}
	return props, nil
}

func designPropSupported(tag, key string) bool {
	switch key {
	case "style", "key", "name", "w", "h", "x", "y", "top", "left", "position", "grow", "minW", "minH", "maxW", "maxH",
		"colStart", "rowStart", "colSpan", "rowSpan",
		"visible", "locked", "mask", "constraints", "opacity", "rounded", "roundedTL", "roundedTR", "roundedBR", "roundedBL",
		"cornerSmoothing", "rotate", "flipX", "flipY", "overflow", "blendMode", "bg", "fills", "effects", "shadow", "blur",
		"stroke", "strokes", "strokeWidth", "strokeAlign", "strokeCap", "strokeJoin", "strokeDash", "dashPattern", "strokeWeights":
		return true
	case "bind", "mode", "ref":
		return tag != "Sticky" && tag != "Shape" && tag != "Connector"
	case "grid", "columns", "rows", "flex", "gap", "wrap", "rowGap", "columnGap", "p", "px", "py", "pt", "pr", "pb", "pl", "items", "justify", "flow":
		return tag == "Frame"
	case "dir":
		return tag == "Frame" || tag == "Text"
	case "font", "size", "weight", "italic", "color", "text", "characters", "content", "label", "value", "title", "markdown",
		"textAlign", "textAlignVertical", "textAutoResize", "lineHeight", "letterSpacing", "textDecoration", "textCase",
		"maxLines", "truncate", "paragraphSpacing", "paragraphIndent", "listSpacing", "fontFeatures", "fontOpticalSizing",
		"fontVariations", "lang", "textDecorationStyle", "textDecorationColor", "textDecorationThickness",
		"textUnderlineOffset", "textDecorationSkipInk", "hangingList":
		return tag == "Text"
	case "pointCount", "points":
		return tag == "Star" || tag == "Polygon"
	case "innerRadius":
		return tag == "Star" || tag == "Ellipse"
	case "startAngle", "endAngle":
		return tag == "Ellipse"
	case "d", "paths", "fillRule":
		return tag == "Vector"
	default:
		return false
	}
}

func designVisual(spec *figcodec.LayerSpec, props map[string]any) error {
	visual := &spec.Visual
	var err error
	if visual.Visible, err = designBool(props, "visible"); err != nil {
		return err
	}
	for key, target := range map[string]*bool{"locked": &visual.Locked, "flipX": &visual.FlipX, "flipY": &visual.FlipY} {
		value, err := designBool(props, key)
		if err != nil {
			return err
		}
		if value != nil {
			*target = *value
		}
	}
	if spec.Opacity, err = designNumberPointer(props, "opacity"); err != nil {
		return err
	}
	for key, target := range map[string]*float32{
		"rounded": &spec.Radius, "cornerSmoothing": &visual.CornerSmoothing, "rotate": &visual.Rotation,
	} {
		if *target, _, err = optionalNumber(props, key); err != nil {
			return err
		}
	}
	for i, key := range [...]string{"roundedTL", "roundedTR", "roundedBR", "roundedBL"} {
		radius, found, err := optionalNumber(props, key)
		if err != nil {
			return err
		}
		if found {
			if visual.IndependentCorners == nil {
				visual.IndependentCorners = new([4]float32)
			}
			visual.IndependentCorners[i] = radius
		}
	}
	if overflow, exists, err := optionalString(props, "overflow"); err != nil {
		return err
	} else if exists {
		if spec.Kind != "FRAME" || overflow != "hidden" && overflow != "visible" {
			return errors.New("Overflow requires a Frame and a hidden or visible value.")
		}
		spec.Clips = overflow == "hidden"
	}
	if raw, exists := props["mask"]; exists && raw != false {
		if raw == true {
			visual.Mask = "ALPHA"
		} else if visual.Mask, err = designEnum(props, "mask", "ALPHA", "LUMINANCE", "VECTOR"); err != nil {
			return err
		} else if visual.Mask == "VECTOR" {
			visual.Mask = "OUTLINE"
		}
	}
	if raw, exists := props["constraints"]; exists {
		constraints, ok := raw.(map[string]any)
		if !ok {
			return errors.New("Design JSX constraints requires a literal object.")
		}
		for key := range constraints {
			if key != "horizontal" && key != "vertical" {
				return fmt.Errorf("Unsupported constraint %q.", key)
			}
		}
		options := []string{"MIN", "MAX", "CENTER", "STRETCH", "SCALE"}
		if visual.HorizontalConstraint, err = designEnum(constraints, "horizontal", options...); err != nil {
			return err
		}
		if visual.VerticalConstraint, err = designEnum(constraints, "vertical", options...); err != nil {
			return err
		}
	}
	visual.Blend, _, err = optionalString(props, "blendMode")
	visual.Blend = strings.ToUpper(visual.Blend)
	if _, supported := figrender.ParseBlendMode(visual.Blend); err != nil || !supported {
		return errors.New("Invalid Design JSX blend mode.")
	}
	if visual.Effects, err = designEffects(props); err != nil {
		return err
	}
	return designShape(spec, props)
}

func designShape(spec *figcodec.LayerSpec, props map[string]any) error {
	visual := &spec.Visual
	switch spec.Kind {
	case "STAR", "REGULAR_POLYGON":
		key := "pointCount"
		if _, found := props[key]; !found {
			key = "points"
		}
		if raw, found := props[key]; found {
			value, ok := raw.(float64)
			if !ok || value < 3 || value > 60 || value != math.Trunc(value) {
				return errors.New("Polygon and Star point count must be an integer from 3 to 60.")
			}
			visual.PointCount = new(uint32(value))
		}
		var err error
		visual.StarInnerRadius, err = designNumberPointer(props, "innerRadius")
		return err
	case "ELLIPSE":
		start, startFound, err := optionalNumber(props, "startAngle")
		if err != nil {
			return err
		}
		end, endFound, err := optionalNumber(props, "endAngle")
		if err != nil {
			return err
		}
		inner, innerFound, err := optionalNumber(props, "innerRadius")
		if err != nil {
			return err
		}
		if startFound || endFound || innerFound {
			if !endFound {
				end = start + 360
			}
			visual.Arc = &figcodec.EllipseArc{Start: start * math.Pi / 180, End: end * math.Pi / 180, Inner: inner}
		}
	}
	return nil
}
