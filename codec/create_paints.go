package codec

import (
	"bytes"
	"context"
	"errors"
	"maps"
	"math"
	"slices"
)

func (d *Document) createdPaints(ctx context.Context, spec LayerSpec, fields map[string]any) (map[string][]byte, error) {
	assets := make(map[string][]byte)
	fills := spec.Visual.Fills
	if fills != nil && (spec.Solid != nil || len(spec.Image) != 0) {
		return nil, errors.New("新图层须使用一种颜料配置")
	}
	if spec.Solid != nil {
		fields["fillPaints"] = []any{solidPaint(*spec.Solid)}
	}
	if len(spec.Image) != 0 {
		fills = []LayerPaint{{Paint: Paint{Kind: "IMAGE", ImageMode: "FILL", Visible: true, Opacity: 1}, ImageData: spec.Image}}
	}
	for name, paints := range map[string][]LayerPaint{"fillPaints": fills, "strokePaints": spec.Visual.Strokes} {
		if paints == nil {
			continue
		}
		if len(paints) > 64 {
			return nil, errors.New("新图层的颜料数量超限")
		}
		encoded := make([]any, 0, len(paints))
		for _, paint := range paints {
			if name == "strokePaints" && spec.Kind != "BOOLEAN_OPERATION" && paint.Kind != "SOLID" {
				return nil, errors.New("新图层描边要求纯色颜料")
			}
			record, err := d.createdPaintRecord(ctx, paint, assets)
			if err != nil {
				return nil, err
			}
			encoded = append(encoded, record)
		}
		fields[name] = encoded
	}
	return assets, nil
}

// createdPaintRecord 收集本次编辑用到的新资源。只有整个图层改写成功才发布这些图片。
func (d *Document) createdPaintRecord(ctx context.Context, paint LayerPaint, assets map[string][]byte) (map[string]any, error) {
	record, asset, err := d.createdPaint(ctx, paint)
	if err != nil {
		return nil, err
	}
	if asset != "" {
		if existing := assets[asset]; existing != nil && !bytes.Equal(existing, paint.ImageData) {
			return nil, errors.New("FIG 图片资源标识冲突")
		}
		assets[asset] = paint.ImageData
	}
	return record, nil
}

func (d *Document) keepCreatedImages(assets map[string][]byte) {
	if len(assets) == 0 {
		return
	}
	if d.assets == nil {
		d.assets = make(map[string][]byte)
	}
	for name, data := range assets {
		d.assets[name] = bytes.Clone(data)
	}
}

func (d *Document) createdPaint(ctx context.Context, paint LayerPaint) (map[string]any, string, error) {
	if !unitInterval(paint.Opacity) || paint.Bound || paint.OtherBinding || paint.StopBindings ||
		paint.ColorBinding != nil && paint.Kind != "SOLID" {
		return nil, "", errors.New("新图层的颜料透明度或变量绑定无效")
	}
	fields := map[string]any{"type": paint.Kind, "opacity": paint.Opacity, "visible": paint.Visible}
	var asset string
	switch paint.Kind {
	case "SOLID":
		if !validColor(paint.Color) {
			return nil, "", errors.New("新图层的纯色颜料无效")
		}
		fields["color"] = encodeColor(paint.Color)
		if paint.ColorBinding != nil {
			fields["colorVar"] = createdAlias("COLOR", *paint.ColorBinding)
		}
	case "GRADIENT_LINEAR", "GRADIENT_RADIAL", "GRADIENT_ANGULAR", "GRADIENT_DIAMOND":
		gradient := paint.Gradient
		if gradient == nil || len(gradient.Stops) < 2 || len(gradient.Stops) > 512 || !validCreatedPaintMatrix(gradient.Transform) {
			return nil, "", errors.New("新图层的渐变变换或色标数量无效")
		}
		stops := make([]any, 0, len(gradient.Stops))
		var previous float32
		for _, stop := range gradient.Stops {
			if !unitInterval(stop.Position) || stop.Position < previous || !validColor(stop.Color) {
				return nil, "", errors.New("新图层的渐变色标无效或顺序颠倒")
			}
			stops = append(stops, map[string]any{"position": stop.Position, "color": encodeColor(stop.Color)})
			previous = stop.Position
		}
		fields["transform"], fields["stops"] = encodeMatrix(gradient.Transform), stops
		var variableStops []any
		for i, stop := range gradient.Stops {
			if stop.Binding == nil {
				continue
			}
			if variableStops == nil {
				variableStops = slices.Clone(stops)
			}
			varBound := maps.Clone(stops[i].(map[string]any))
			varBound["colorVar"] = createdAlias("COLOR", *stop.Binding)
			variableStops[i] = varBound
		}
		if variableStops != nil {
			fields["stopsVar"] = variableStops
		}
	case "IMAGE":
		image, name, err := d.imageFill(ctx, paint.ImageData)
		if err != nil {
			return nil, "", err
		}
		image["opacity"], image["visible"], image["imageScaleMode"] = paint.Opacity, paint.Visible, paint.ImageMode
		checked := paint.Paint
		checked.ImageHash = "registered"
		if err := CheckImagePaint(checked); err != nil {
			return nil, "", err
		}
		if paint.ImageMode == "CROP" {
			image["imageScaleMode"] = "STRETCH"
		}
		if paint.ImageTransform != nil {
			image["transform"] = encodeMatrix(*paint.ImageTransform)
		}
		if paint.ImageRotation != 0 {
			image["rotation"] = paint.ImageRotation
		}
		if paint.ImageScale != 0 {
			image["scale"] = paint.ImageScale
		}
		if paint.ImageAdjustments != (ImageAdjustments{}) {
			controls, err := paint.ImageAdjustments.record()
			if err != nil {
				return nil, "", err
			}
			image["paintFilter"] = controls
		}
		if paint.ImageColorManaged {
			image["imageShouldColorManage"] = true
		}
		fields, asset = image, name
	case "PATTERN":
		if !validColor(paint.Color) || !validOptionalPaintNumber(paint.PatternScale) ||
			!validOptionalPaintNumber(paint.PatternSpacing) || !validPaintVector(paint.PatternSpacingVector) {
			return nil, "", errors.New("新图层的图案颜料参数无效")
		}
		fields["color"] = encodeColor(paint.Color)
		if paint.PatternSource != nil {
			fields["sourceNodeId"] = encodeID(*paint.PatternSource)
		}
		if paint.PatternScale != nil {
			fields["scale"] = *paint.PatternScale
		}
		if paint.PatternSpacing != nil {
			fields["spacing"] = *paint.PatternSpacing
		}
		if paint.PatternSpacingVector != nil {
			fields["patternSpacing"] = encodePaintVector(*paint.PatternSpacingVector)
		}
		for key, value := range map[string]string{
			"patternTileType": paint.PatternTileType, "verticalAlignment": paint.PatternVerticalAlignment,
			"horizontalAlignment": paint.PatternHorizontalAlignment,
		} {
			if value != "" {
				fields[key] = value
			}
		}
	case "NOISE":
		if !validColor(paint.Color) || !validOptionalPaintNumber(paint.NoiseDensity) || !validPaintVector(paint.NoiseSize) {
			return nil, "", errors.New("新图层的噪声颜料参数无效")
		}
		fields["color"] = encodeColor(paint.Color)
		if paint.NoiseType != "" {
			fields["noiseType"] = paint.NoiseType
		}
		if paint.NoiseDensity != nil {
			fields["density"] = *paint.NoiseDensity
		}
		if paint.NoiseSize != nil {
			fields["noiseSize"] = encodePaintVector(*paint.NoiseSize)
		}
	case "CUSTOM":
		if !validColor(paint.Color) {
			return nil, "", errors.New("新图层的自定义颜料颜色无效")
		}
		fields["color"] = encodeColor(paint.Color)
		if paint.CustomEffectID != nil {
			fields["customEffectId"] = map[string]any{"guid": encodeID(*paint.CustomEffectID)}
		}
	default:
		return nil, "", errors.New("新图层包含未支持的颜料类型")
	}
	if paint.BlendMode != "" {
		fields["blendMode"] = paint.BlendMode
	}
	return fields, asset, nil
}

func validOptionalPaintNumber(value *float32) bool {
	return value == nil || finite(*value) && math.Abs(float64(*value)) <= 10_000_000
}

func validPaintVector(value *PaintVector) bool {
	return value == nil || finite(value.X) && finite(value.Y) &&
		math.Abs(float64(value.X)) <= 10_000_000 && math.Abs(float64(value.Y)) <= 10_000_000
}

func encodePaintVector(value PaintVector) map[string]any {
	return map[string]any{"x": value.X, "y": value.Y}
}

func validCreatedPaintMatrix(matrix [6]float32) bool {
	for _, value := range matrix {
		if !finite(value) {
			return false
		}
	}
	return float64(matrix[0])*float64(matrix[4]) != float64(matrix[1])*float64(matrix[3])
}
