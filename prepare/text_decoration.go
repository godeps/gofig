package prepare

import (
	"context"

	figcodec "github.com/godeps/gofig/codec"
)

// projectTextDecoration 保留 FIG 导入时的装饰值；RAW 0 和 PIXELS 0 均是明确写入的数值，
// 缺少字段时继续使用场景默认的 null。实际绘制按原始单位选择字体度量。
func (p *sceneProjection) projectTextDecoration(ctx context.Context, layer, fields map[string]any) error {
	if p.nativeOnly && layer["type"] == "TEXT" && p.nativeBlock == "" {
		if err := figcodec.CheckNativeDecorationFields(fields); err != nil {
			p.nativeBlock = err.Error()
		}
	}
	if style, ok := fields["textDecorationStyle"].(string); ok {
		layer["textDecorationStyle"] = style
	}
	for _, field := range [...]string{"textDecorationThickness", "textUnderlineOffset"} {
		if length, ok := fields[field].(map[string]any); ok {
			layer[field] = length["value"]
		}
	}
	if paints, ok := fields["textDecorationFillPaints"].([]any); ok && len(paints) != 0 {
		fills, err := p.textRunFills(ctx, paints)
		if err != nil {
			return err
		}
		layer["textDecorationFills"] = fills
	}
	return nil
}
