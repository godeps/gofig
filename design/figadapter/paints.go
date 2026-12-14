package figadapter

import (
	"context"
	"errors"
	"fmt"

	"github.com/godeps/gofig/codec"
	"github.com/godeps/gofig/codec/kiwi"
	"github.com/godeps/gofig/design"
)

func nativeColor(c codec.Color) design.Color { return design.Color{R: c.R, G: c.G, B: c.B, A: c.A} }

// literalPaintFields checks nested source records rather than trusting
// the decoder to retain every unknown field.
func literalPaintFields(ctx context.Context, def *kiwi.Definition, data []byte, stroke bool) error {
	value := map[string]any{}
	if err := def.Visit(ctx, data, func(f *kiwi.Field, raw []byte) error {
		if _, exists := value[f.Name]; exists {
			return errors.New("duplicate paint field")
		}
		v, e := f.DecodeValue(ctx, raw, 65536)
		if e != nil {
			return e
		}
		value[f.Name] = v
		return nil
	}); err != nil {
		return err
	}
	colorFields := func(raw any) bool { c, ok := raw.(map[string]any); return ok && onlyKeys(c, "r", "g", "b", "a") }
	switch value["type"] {
	case "SOLID":
		if !onlyKeys(value, "type", "opacity", "visible", "color", "blendMode") || !colorFields(value["color"]) {
			return errors.New("unmapped solid paint fields")
		}
	case "GRADIENT_LINEAR", "GRADIENT_RADIAL":
		if stroke || !onlyKeys(value, "type", "opacity", "visible", "transform", "stops", "blendMode") {
			return errors.New("unmapped gradient fields")
		}
		matrix, ok := value["transform"].(map[string]any)
		if !ok || !onlyKeys(matrix, "m00", "m01", "m02", "m10", "m11", "m12") {
			return errors.New("unmapped gradient transform")
		}
		stops, ok := value["stops"].([]any)
		if !ok || len(stops) < 2 || len(stops) > 128 {
			return errors.New("invalid gradient stops")
		}
		for _, entry := range stops {
			row, ok := entry.(map[string]any)
			if !ok || !onlyKeys(row, "position", "color") || !colorFields(row["color"]) {
				return errors.New("unmapped gradient stop")
			}
		}
	case "IMAGE":
		if stroke || !onlyKeys(value, "type", "opacity", "visible", "imageScaleMode", "originalImageWidth", "originalImageHeight", "transform", "image") {
			return errors.New("unmapped image paint fields")
		}
		image, ok := value["image"].(map[string]any)
		if !ok || !onlyKeys(image, "hash") {
			return errors.New("unmapped image resource")
		}
		if raw, exists := value["transform"]; exists {
			m, ok := raw.(map[string]any)
			if !ok || !onlyKeys(m, "m00", "m01", "m02", "m10", "m11", "m12") {
				return errors.New("unmapped image transform")
			}
		}
	default:
		return errors.New("unsupported paint kind")
	}
	if b, ok := value["blendMode"]; ok && b != "NORMAL" {
		return errors.New("unsupported paint blend")
	}
	return nil
}
func nativePaint(p codec.Paint) (design.Paint, error) {
	out := design.Paint{Hidden: !p.Visible}
	if p.Bound || p.OtherBinding || p.StopBindings || p.ColorBinding != nil || p.BlendMode != "" && p.BlendMode != "NORMAL" {
		return out, errors.New("bound or blended paint")
	}
	if p.Opacity != 1 {
		v := p.Opacity
		out.Opacity = &v
	}
	switch p.Kind {
	case "SOLID":
		c := nativeColor(p.Color)
		out.Kind = "SOLID"
		out.Color = &c
	case "GRADIENT_LINEAR", "GRADIENT_RADIAL":
		if p.Gradient == nil {
			return out, errors.New("missing gradient")
		}
		out.Kind = "LINEAR"
		if p.Kind == "GRADIENT_RADIAL" {
			out.Kind = "RADIAL"
		}
		out.Gradient = &design.PaintGradient{Transform: p.Gradient.Transform}
		for _, s := range p.Gradient.Stops {
			if s.Binding != nil {
				return out, errors.New("bound gradient stop")
			}
			out.Gradient.Stops = append(out.Gradient.Stops, design.PaintStop{Position: s.Position, Color: nativeColor(s.Color)})
		}
	default:
		return out, fmt.Errorf("unmapped paint kind %s", p.Kind)
	}
	return out, nil
}
func importNativePaints(ctx context.Context, source *codec.Document, n codec.Node, target *design.Node, fills, strokes []codec.Paint) error {
	var style design.PaintStyle
	useAdvanced := len(fills) > 1 || len(fills) == 1 && (fills[0].Kind != "SOLID" || !fills[0].Visible || fills[0].Opacity != 1)
	if useAdvanced {
		for _, p := range fills {
			paint, err := nativePaint(p)
			if err != nil {
				return err
			}
			style.Fills = append(style.Fills, paint)
		}
	} else if len(fills) == 1 {
		p, err := nativePaint(fills[0])
		if err != nil {
			return err
		}
		target.Fill = p.Color
	}
	if len(strokes) > 0 {
		if len(strokes) != 1 || strokes[0].Kind != "SOLID" || !strokes[0].Visible || strokes[0].Opacity != 1 || n.IndependentStrokeWeights || n.StrokeJoin != "" && n.StrokeJoin != "MITER" {
			return errors.New("unsupported independent stroke geometry or paint")
		}
		p, err := nativePaint(strokes[0])
		if err != nil {
			return err
		}
		shape, err := source.StrokeAttributes(ctx, n, nil)
		if err != nil {
			return err
		}
		if len(shape.Dashes) != 0 || shape.Sides != nil || shape.MiterLimit != nil || shape.Cap != "" && shape.Cap != "NONE" {
			return errors.New("unsupported stroke attributes")
		}
		outlines, err := source.Geometry(ctx, n.ID, true)
		if err != nil {
			return err
		}
		if len(outlines) != 0 {
			return errors.New("stored stroke outlines cannot be independently recreated")
		}
		align := n.StrokeAlign
		if align == "" {
			align = "CENTER"
		}
		style.Stroke = &design.PaintStroke{Color: *p.Color, Width: n.StrokeWeight, Align: align}
	}
	return target.SetPaintStyle(style)
}
