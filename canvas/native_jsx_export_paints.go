package canvas

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	figcodec "github.com/godeps/gofig/codec"
)

type nativeJSXColor struct {
	R float32 `json:"r"`
	G float32 `json:"g"`
	B float32 `json:"b"`
	A float32 `json:"a"`
}

func nativeJSXColorValue(color figcodec.Color) nativeJSXColor {
	return nativeJSXColor(color)
}

func nativeJSXOpaqueColor(paint figcodec.Paint) (string, bool) {
	if paint.Kind != "SOLID" || paint.Color.A != 1 || paint.Opacity != 1 || !paint.Visible || !nativeJSXNormalBlend(paint.BlendMode) {
		return "", false
	}
	rgb := figcodec.RGBKey(paint.Color)
	if float32(rgb[0])/255 != paint.Color.R || float32(rgb[1])/255 != paint.Color.G || float32(rgb[2])/255 != paint.Color.B {
		return "", false
	}
	return fmt.Sprintf("#%02x%02x%02x", rgb[0], rgb[1], rgb[2]), true
}

func nativeJSXNormalBlend(blend string) bool {
	return blend == "" || blend == "NORMAL" || blend == "PASS_THROUGH"
}

func (e *nativeJSXExport) resolvedPaints(id figcodec.ID, stroke bool, placed *nativeJSXOccurrence) ([]figcodec.Paint, error) {
	ctx := e.session.ctx
	var paints []figcodec.Paint
	var err error
	if placed == nil {
		paints, err = e.styles.Paints(ctx, id, stroke)
	} else {
		paints, err = e.styles.OccurrencePaints(ctx, placed.layer, stroke)
	}
	if err != nil {
		return nil, err
	}
	if e.session.doc.InMaskSource(id) || placed != nil && placed.layer.Layer.IsMask {
		for i := range paints {
			paints[i] = paints[i].MaskSourcePaint()
		}
	}
	return e.resolvePaintValues(id, paints, placed)
}

func (e *nativeJSXExport) resolvePaintValues(id figcodec.ID, paints []figcodec.Paint, placed *nativeJSXOccurrence) ([]figcodec.Paint, error) {
	var scope *figcodec.VariableScope
	for i, paint := range paints {
		if !paint.Bound {
			continue
		}
		var err error
		if scope == nil {
			scope, err = e.paintScope(id, placed)
			if err != nil {
				return nil, err
			}
		}
		paints[i], _, err = scope.ResolvePaintColor(paint)
		if err != nil {
			return nil, err
		}
	}
	return paints, nil
}

func (e *nativeJSXExport) paintScope(id figcodec.ID, placed *nativeJSXOccurrence) (*figcodec.VariableScope, error) {
	if placed != nil {
		return placed.scope()
	}
	ctx := e.session.ctx
	resolver, err := e.styles.Variables(ctx, nil)
	if err != nil {
		return nil, err
	}
	return resolver.Scope(ctx, id)
}

func (e *nativeJSXExport) paints(node figcodec.Node, placed *nativeJSXOccurrence) error {
	fills, err := e.resolvedPaints(node.ID, false, placed)
	if err != nil {
		return err
	}
	if err := e.fillProps(node.Kind, fills); err != nil {
		return err
	}
	strokes, err := e.resolvedPaints(node.ID, true, placed)
	if err != nil {
		return err
	}
	return e.strokeProps(node, strokes, placed)
}

func (e *nativeJSXExport) fillProps(kind string, fills []figcodec.Paint) error {
	out := &e.out
	shorthand := "bg"
	if kind == "TEXT" {
		shorthand = "color"
	}
	var color string
	var shorthandOK bool
	if len(fills) == 1 {
		color, shorthandOK = nativeJSXOpaqueColor(fills[0])
	}
	switch {
	case shorthandOK:
		out.attr(shorthand, color)
	case len(fills) != 0 || kind == "TEXT":
		out.write(" fills={[")
		for i, paint := range fills {
			if err := e.session.ctx.Err(); err != nil {
				return err
			}
			value, err := nativeJSXFill(paint)
			if err != nil {
				return err
			}
			if i > 0 {
				out.write(",")
			}
			out.literal(value)
		}
		out.write("]}")
	}

	return out.err
}

// 纯色在 FIG 中允许颜色和颜料各有透明度，静态 JSX 导入器用颜料的透明度表达两者的乘积。
func nativeJSXSolidAlpha(paint figcodec.Paint) figcodec.Paint {
	paint.Opacity *= paint.Color.A
	paint.Color.A = 1
	return paint
}

func nativeJSXFill(paint figcodec.Paint) (map[string]any, error) {
	if paint.Kind == "SOLID" {
		paint = nativeJSXSolidAlpha(paint)
	}
	value := map[string]any{
		"type": paint.Kind, "color": nativeJSXColorValue(paint.Color),
		"opacity": paint.Opacity, "visible": paint.Visible,
	}
	if !nativeJSXNormalBlend(paint.BlendMode) {
		value["blendMode"] = paint.BlendMode
	}
	switch paint.Kind {
	case "SOLID":
	case "GRADIENT_LINEAR", "GRADIENT_RADIAL", "GRADIENT_ANGULAR", "GRADIENT_DIAMOND":
		if paint.Gradient == nil || len(paint.Gradient.Stops) < 2 {
			return nil, errors.New("JSX export found a gradient without valid stops.")
		}
		stops := make([]struct {
			Color    nativeJSXColor `json:"color"`
			Position float32        `json:"position"`
		}, len(paint.Gradient.Stops))
		for i, stop := range paint.Gradient.Stops {
			stops[i].Color, stops[i].Position = nativeJSXColorValue(stop.Color), stop.Position
		}
		value["gradientStops"] = stops
		value["gradientTransform"] = nativeJSXMatrixRows(paint.Gradient.Transform)
	case "IMAGE":
		if figcodec.CheckImagePaint(paint) != nil ||
			len(paint.ImageHash) > 256 || strings.ContainsAny(paint.ImageHash, "/\\\x00") ||
			paint.ImageHash == "." || paint.ImageHash == ".." {
			return nil, errors.New("JSX export cannot represent this image paint.")
		}
		value["imageHash"], value["imageScaleMode"] = paint.ImageHash, paint.ImageMode
		if paint.ImageTransform != nil {
			value["imageTransform"] = nativeJSXMatrixRows(*paint.ImageTransform)
		}
		if paint.ImageRotation != 0 {
			value["imageRotation"] = paint.ImageRotation
		}
		if paint.ImageScale != 0 {
			value["scale"] = paint.ImageScale
		}
		if paint.ImageFilter {
			value["imageAdjustments"] = paint.ImageAdjustments
		}
	case "PATTERN":
		if paint.PatternSource != nil {
			value["sourceNodeId"] = paint.PatternSource.String()
		}
		if paint.PatternScale != nil {
			value["scale"] = *paint.PatternScale
		}
		if paint.PatternSpacing != nil {
			value["spacing"] = *paint.PatternSpacing
		}
		if paint.PatternSpacingVector != nil {
			value["patternSpacing"] = *paint.PatternSpacingVector
		}
		if paint.PatternTileType != "" {
			value["patternTileType"] = paint.PatternTileType
		}
		if paint.PatternVerticalAlignment != "" {
			value["verticalAlignment"] = paint.PatternVerticalAlignment
		}
		if paint.PatternHorizontalAlignment != "" {
			value["horizontalAlignment"] = paint.PatternHorizontalAlignment
		}
	case "NOISE":
		if paint.NoiseType != "" {
			value["noiseType"] = paint.NoiseType
		}
		if paint.NoiseDensity != nil {
			value["density"] = *paint.NoiseDensity
		}
		if paint.NoiseSize != nil {
			value["noiseSize"] = *paint.NoiseSize
		}
	case "CUSTOM":
		if paint.CustomEffectID != nil {
			value["customEffectId"] = paint.CustomEffectID.String()
		}
	default:
		return nil, fmt.Errorf("JSX export does not support fill type %q.", paint.Kind)
	}
	return value, nil
}

func nativeJSXMatrixRows(matrix [6]float32) [2][3]float32 {
	return [2][3]float32{{matrix[0], matrix[1], matrix[2]}, {matrix[3], matrix[4], matrix[5]}}
}

type nativeJSXStrokeStyle struct {
	join  string
	cap   string
	dash  []float32
	sides *[4]float32
}

func (e *nativeJSXExport) strokeProps(node figcodec.Node, strokes []figcodec.Paint, placed *nativeJSXOccurrence) error {
	style, err := e.strokeStyle(node, placed)
	if err != nil {
		return err
	}
	if style.join != "" {
		node.StrokeJoin = style.join
	}
	return e.writeStrokeProps(node, strokes, style)
}

func (e *nativeJSXExport) writeStrokeProps(node figcodec.Node, strokes []figcodec.Paint, style nativeJSXStrokeStyle) error {
	out := &e.out
	align := strings.ToLower(node.StrokeAlign)
	switch align {
	case "inside", "center", "outside":
	default:
		return errors.New("JSX export cannot represent this stroke alignment.")
	}
	if style.cap != "" && style.cap != "none" {
		out.attr("strokeCap", style.cap)
	}
	switch node.StrokeJoin {
	case "", "MITER":
	case "BEVEL", "ROUND":
		out.attr("strokeJoin", strings.ToLower(node.StrokeJoin))
	default:
		return errors.New("JSX export cannot represent this stroke join.")
	}
	if len(style.dash) != 0 {
		out.literalAttr("dashPattern", style.dash)
	}
	if style.sides != nil {
		out.literalAttr("strokeWeights", map[string]float32{
			"top": style.sides[0], "right": style.sides[1], "bottom": style.sides[2], "left": style.sides[3],
		})
	}
	if len(strokes) == 0 {
		if node.StrokeWeight != 1 {
			out.numAttr("strokeWidth", node.StrokeWeight)
		}
		if align != "center" {
			out.attr("strokeAlign", align)
		}
		return out.err
	}
	// The static JSX Stroke has only a color and opacity. The FIG reader keeps
	// gradient stops and blend modes on its scene paint, but the published JSX
	// serializer projects just the base color. Do not modify the document's paints.
	projected := false
	for i, paint := range strokes {
		if paint.Kind == "SOLID" && nativeJSXNormalBlend(paint.BlendMode) {
			continue
		}
		if _, err := nativeJSXFill(paint); err != nil {
			return err
		}
		if !projected {
			strokes = slices.Clone(strokes)
			projected = true
			e.warn("JSX represents gradient, image and blended strokes using their base color and opacity.")
		}
		for _, channel := range [...]float32{paint.Color.R, paint.Color.G, paint.Color.B, paint.Color.A, paint.Opacity} {
			if !(channel >= 0 && channel <= 1) {
				return errors.New("JSX export found an invalid stroke color or opacity.")
			}
		}
		rgb := figcodec.RGBKey(paint.Color)
		paint.Color.R, paint.Color.G, paint.Color.B = float32(rgb[0])/255, float32(rgb[1])/255, float32(rgb[2])/255
		if paint.Color.A == 0 {
			paint.Opacity = 0
		}
		paint.Color.A = 1
		paint.Kind, paint.BlendMode = "SOLID", "NORMAL"
		strokes[i] = paint
	}
	if len(strokes) == 1 {
		if color, ok := nativeJSXOpaqueColor(strokes[0]); ok {
			out.attr("stroke", color)
			if node.StrokeWeight != 1 {
				out.numAttr("strokeWidth", node.StrokeWeight)
			}
			if align != "inside" {
				out.attr("strokeAlign", align)
			}
			if len(style.dash) != 0 {
				out.literalAttr("strokeDash", style.dash)
			}
			return out.err
		}
	}
	out.write(" strokes={[")
	for i, paint := range strokes {
		if err := e.session.ctx.Err(); err != nil {
			return err
		}
		if i > 0 {
			out.write(",")
		}
		paint = nativeJSXSolidAlpha(paint)
		stroke := map[string]any{
			"color": nativeJSXColorValue(paint.Color), "opacity": paint.Opacity, "visible": paint.Visible,
			"weight": node.StrokeWeight, "align": align,
		}
		cap := style.cap
		if cap == "" {
			cap = "none"
		}
		stroke["cap"], stroke["join"] = cap, strings.ToLower(node.StrokeJoin)
		if node.StrokeJoin == "" {
			stroke["join"] = "miter"
		}
		if len(style.dash) != 0 {
			stroke["dash"] = style.dash
		}
		out.literal(stroke)
	}
	out.write("]}")
	return out.err
}
