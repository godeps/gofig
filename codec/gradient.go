package codec

import (
	"context"
	"errors"
	"fmt"

	"github.com/godeps/gofig/codec/kiwi"
)

// Gradient 保留渐变坐标系和原生颜色锚点。
type Gradient struct {
	Transform [6]float32
	Stops     []ColorStop
}

// ColorStop 是渐变在 0 到 1 之间的位置及颜色。
type ColorStop struct {
	Position float32
	Color    Color
	Binding  *ResourceRef
}

func readColorStops(ctx context.Context, field *kiwi.Field, data []byte) ([]ColorStop, error) {
	var stops []ColorStop
	err := field.VisitRecords(ctx, data, func(def *kiwi.Definition, raw []byte) error {
		if len(stops) >= 512 {
			return errors.New("FIG 渐变颜色锚点超限")
		}
		var stop ColorStop
		if err := def.Visit(ctx, raw, func(field *kiwi.Field, raw []byte) error {
			var err error
			switch field.Name {
			case "color":
				stop.Color, err = readColor(ctx, field, raw)
			case "position":
				stop.Position, err = readScalar[float32](ctx, field, raw)
			}
			return err
		}); err != nil {
			return err
		}
		stops = append(stops, stop)
		return nil
	})
	return stops, err
}

func readVariableStops(ctx context.Context, field *kiwi.Field, raw []byte, plain []ColorStop) ([]ColorStop, error) {
	var stops []ColorStop
	err := field.VisitRecords(ctx, raw, func(def *kiwi.Definition, raw []byte) error {
		if len(stops) >= 512 {
			return kiwi.ErrLimit
		}
		var stop ColorStop
		var value VariableValue
		var hasColor, hasValue, hasPosition bool
		err := def.Visit(ctx, raw, func(field *kiwi.Field, raw []byte) error {
			var err error
			switch field.Name {
			case "position":
				stop.Position, err = readScalar[float32](ctx, field, raw)
				hasPosition = true
			case "color":
				stop.Color, err = readColor(ctx, field, raw)
				hasColor = true
			case "colorVar":
				value, err = readVariableValue(ctx, field, raw)
				hasValue = true
			default:
				return fmt.Errorf("渐变锚点字段 %q 尚未支持", field.Name)
			}
			return err
		})
		if err != nil {
			return err
		}
		if !hasPosition || !finite(stop.Position) || stop.Position < 0 || stop.Position > 1 {
			return fmt.Errorf("渐变锚点缺少有效位置")
		}
		if hasValue {
			switch {
			case value.Type == "ALIAS" && value.Alias != nil && value.Value == nil &&
				(value.resolvedType == "" || value.resolvedType == "COLOR"):
				stop.Binding = value.Alias
			case value.Type == "COLOR" && validVariableLiteral(value):
				stop.Color, hasColor = value.Value.(Color), true
			default:
				return fmt.Errorf("渐变锚点的颜色变量类型尚未支持")
			}
		}
		// 部分稿件只将锚点的后备颜色存放在并列的普通锚点数组中。
		if !hasColor && len(stops) < len(plain) {
			stop.Color, hasColor = plain[len(stops)].Color, true
		}
		if !hasColor && stop.Binding != nil {
			stop.Color = Color{A: 1}
		}
		if stop.Binding == nil && (!hasColor || !validColor(stop.Color)) {
			return fmt.Errorf("渐变锚点缺少有效颜色")
		}
		stops = append(stops, stop)
		return nil
	})
	return stops, err
}

// SetLinearFill 把图层填充替换为 Figma 坐标约定的线性渐变。
func (d *Document) SetLinearFill(ctx context.Context, id ID, first, last Color, direction string) error {
	node := d.mutableNode(id)
	if node == nil {
		return errors.New("FIG 渐变图层无效")
	}
	gradient, err := linearFillGradient(first, last, direction)
	if err != nil {
		return err
	}
	return d.setFillPaints(ctx, node, []any{encodeLinearFill(gradient)})
}

func linearFillGradient(first, last Color, direction string) (Gradient, error) {
	if !validColor(first) || !validColor(last) {
		return Gradient{}, errors.New("FIG 渐变颜色无效")
	}
	var matrix [6]float32
	switch direction {
	case "left-right":
		matrix = [6]float32{1, 0, 0, 0, 1, 0}
	case "right-left":
		matrix = [6]float32{-1, 0, 1, 0, -1, 1}
	case "top-bottom":
		matrix = [6]float32{0, 1, 0, -1, 0, 1}
	case "bottom-top":
		matrix = [6]float32{0, -1, 1, 1, 0, 0}
	default:
		return Gradient{}, errors.New("FIG 渐变方向无效")
	}
	return Gradient{Transform: matrix, Stops: []ColorStop{
		{Position: 0, Color: first},
		{Position: 1, Color: last},
	}}, nil
}

func encodeLinearFill(gradient Gradient) map[string]any {
	stops := make([]any, 0, len(gradient.Stops))
	for _, stop := range gradient.Stops {
		stops = append(stops, map[string]any{"position": stop.Position, "color": encodeColor(stop.Color)})
	}
	return map[string]any{
		"type": "GRADIENT_LINEAR", "transform": encodeMatrix(gradient.Transform),
		"visible": true, "opacity": float32(1), "stops": stops,
	}
}

func encodeColor(c Color) map[string]any {
	return map[string]any{"r": c.R, "g": c.G, "b": c.B, "a": c.A}
}
