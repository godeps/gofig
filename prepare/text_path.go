package prepare

import (
	"context"
	"fmt"
	"math"

	figcodec "github.com/godeps/gofig/codec"
)

func (p *sceneProjection) projectTextPath(ctx context.Context, node figcodec.Node, layer, fields map[string]any) error {
	network, err := p.document.TextPathNetwork(ctx, node.ID)
	if err != nil {
		return fmt.Errorf("%w: 文字路径 %s: %v", ErrUnsupported, node.ID, err)
	}
	if network == nil || network.SourceSize.X <= 0 || network.SourceSize.Y <= 0 {
		return fmt.Errorf("%w: 文字路径缺少有效的参考尺寸", ErrUnsupported)
	}
	start, _ := fields["textPathStart"].(map[string]any)
	position, _ := start["tValue"].(float32)
	if math.IsNaN(float64(position)) || math.IsInf(float64(position), 0) {
		return fmt.Errorf("%w: 文字路径的起点无效", ErrUnsupported)
	}
	layer["textPathData"] = map[string]any{
		"network": network, "normalizedSize": network.SourceSize, "tValue": position,
		"forward": start["forward"] != false, "startSegment": network.TextStartSegment,
	}
	if p.nativeBlock == "" {
		if _, _, err := p.styles.CurvedTextDrawing(ctx, node); err != nil {
			p.nativeBlock = err.Error()
		}
	}
	return fitTextPathBox(ctx, layer, float64(node.Width), float64(node.Height))
}

// Figma 可以让文字溢出原始路径框。准备包扩大图层的命中范围，并保持路径和字形的原绝对位置。
func fitTextPathBox(ctx context.Context, layer map[string]any, width, height float64) error {
	fills, _ := layer["fillGeometry"].([]map[string]any)
	strokes, _ := layer["strokeGeometry"].([]map[string]any)
	paths := [][]map[string]any{fills, strokes}
	bounds := [4]float64{math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)}
	for _, collection := range paths {
		for _, path := range collection {
			stored, _ := path["commandsBlob"].(storedBinary)
			box, found, err := figcodec.PathCoordinateBounds(ctx, stored.Bytes)
			if err != nil {
				return err
			}
			if found {
				bounds[0], bounds[1] = min(bounds[0], box[0]), min(bounds[1], box[1])
				bounds[2], bounds[3] = max(bounds[2], box[2]), max(bounds[3], box[3])
			}
		}
	}
	if math.IsInf(bounds[0], 1) {
		bounds = [4]float64{0, 0, width, height}
	}
	glyphs, _ := layer["derivedTextGlyphs"].([]map[string]any)
	for _, glyph := range glyphs {
		x, _ := glyph["x"].(float32)
		y, _ := glyph["y"].(float32)
		pad, _ := glyph["fontSize"].(float32)
		bounds[0] = min(bounds[0], float64(x)-float64(pad)*0.25)
		bounds[1] = min(bounds[1], float64(y)-float64(pad))
		bounds[2] = max(bounds[2], float64(x)+float64(pad))
		bounds[3] = max(bounds[3], float64(y)+float64(pad)*0.35)
	}
	dx, dy, right, bottom := figcodec.PathTextOverflow(width, height, bounds)
	layer["textPathBox"] = map[string]float64{"x": dx, "y": dy, "width": width, "height": height}
	layer["width"] = width + dx + right
	layer["height"] = height + dy + bottom
	if dx == 0 && dy == 0 {
		return nil
	}
	x, _ := layer["x"].(float64)
	y, _ := layer["y"].(float64)
	layer["x"], layer["y"] = x-dx, y-dy
	for _, collection := range paths {
		for _, path := range collection {
			stored, _ := path["commandsBlob"].(storedBinary)
			shifted, err := figcodec.TranslatePath(ctx, stored.Bytes, dx, dy)
			if err != nil {
				return err
			}
			path["commandsBlob"] = storedBytes(shifted)
		}
	}
	for _, glyph := range glyphs {
		x, _ := glyph["x"].(float32)
		y, _ := glyph["y"].(float32)
		glyph["x"], glyph["y"] = float64(x)+dx, float64(y)+dy
	}
	return nil
}
