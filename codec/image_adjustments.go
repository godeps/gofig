package codec

import (
	"context"
	"fmt"

	"github.com/godeps/gofig/codec/kiwi"
)

// ImageAdjustments 保存 FIG 图片的非破坏性调色参数。零值是原图。
type ImageAdjustments struct {
	Tint        float32 `json:"tint,omitzero"`
	Shadows     float32 `json:"shadows,omitzero"`
	Highlights  float32 `json:"highlights,omitzero"`
	Detail      float32 `json:"detail,omitzero"`
	Exposure    float32 `json:"exposure,omitzero"`
	Vignette    float32 `json:"vignette,omitzero"`
	Temperature float32 `json:"temperature,omitzero"`
	Vibrance    float32 `json:"vibrance,omitzero"`
	Contrast    float32 `json:"contrast,omitzero"`
	Brightness  float32 `json:"brightness,omitzero"`
}

// Grayscale 表示图片只应用了完全去饱和调整。
func (a ImageAdjustments) Grayscale() bool {
	return a == (ImageAdjustments{Vibrance: -1})
}

func (a *ImageAdjustments) controls() map[string]*float32 {
	return map[string]*float32{
		"tint": &a.Tint, "shadows": &a.Shadows, "highlights": &a.Highlights,
		"detail": &a.Detail, "exposure": &a.Exposure, "vignette": &a.Vignette,
		"temperature": &a.Temperature, "vibrance": &a.Vibrance, "contrast": &a.Contrast,
		"brightness": &a.Brightness,
	}
}

// 归档只保存实际设置过的调色值，与设计编辑器的活动参数相同。
func (a ImageAdjustments) record() (map[string]any, error) {
	fields := make(map[string]any)
	for key, value := range a.controls() {
		if !finite(*value) {
			return nil, fmt.Errorf("FIG 图片调色参数 %q 无效", key)
		}
		if *value != 0 {
			fields[key] = *value
		}
	}
	return fields, nil
}

func readImageAdjustments(ctx context.Context, field *kiwi.Field, raw []byte) (ImageAdjustments, error) {
	var result ImageAdjustments
	fields := result.controls()
	err := visitRecord(ctx, field, raw, func(item *kiwi.Field, raw []byte) error {
		target := fields[item.Name]
		if target == nil {
			return fmt.Errorf("不支持的 FIG 图片调色参数 %q", item.Name)
		}
		value, err := readScalar[float32](ctx, item, raw)
		if err == nil && !finite(value) {
			return fmt.Errorf("FIG 图片调色参数 %q 无效", item.Name)
		}
		*target = value
		return err
	})
	return result, err
}
