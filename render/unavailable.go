//go:build !gofig_native || !cgo

package render

import (
	"context"
	"errors"
)

// Renderer 是独立的画布渲染上下文。
type Renderer struct{}

// NewRenderer 创建渲染上下文并加载指定字体。
func NewRenderer(_ []string) (*Renderer, error) { return nil, ErrUnavailable }

// HasFontFamily reports a loaded offline family.
func (r *Renderer) HasFontFamily(string) bool { return false }

// UnderlineMetrics needs a loaded OpenType face.
func (r *Renderer) UnderlineMetrics(string, int, bool) (float32, float32, bool) { return 0, 0, false }

// EmojiImage needs a loaded color emoji face.
func (r *Renderer) EmojiImage(context.Context, string) ([]byte, error) { return nil, ErrUnavailable }

// Close 释放画布渲染资源。
func (r *Renderer) Close() {}

// CombinePaths 在未链接原生库的构建中只能返回零操作数的空结果。
func CombinePaths(ctx context.Context, _ PathOperation, paths []PathOperand) (PathResult, error) {
	if err := ctx.Err(); err != nil || len(paths) == 0 {
		return PathResult{}, err
	}
	return PathResult{}, ErrUnavailable
}

// PNG 渲染一帧预览。
func (r *Renderer) PNG(_ context.Context, _ Frame) ([]byte, error) { return nil, ErrUnavailable }

// ReviewPNG needs the linked native renderer.
func (r *Renderer) ReviewPNG(context.Context, Frame) ([]byte, error) { return nil, ErrUnavailable }

// ExportRaster 需要链接原生渲染器。
func (r *Renderer) ExportRaster(context.Context, Frame, RasterFormat) ([]byte, error) {
	return nil, ErrUnavailable
}

// Raster 渲染一帧并使用指定格式编码。
func (r *Renderer) Raster(_ context.Context, _ Frame, _ RasterFormat) ([]byte, error) {
	return nil, ErrUnavailable
}

// MeasureText 使用实际渲染字体测量一行文本。
func (r *Renderer) MeasureText(_ context.Context, _ Draw) (float32, float32, bool) {
	return 0, 0, false
}

// MeasureTextBox 在未链接原生库的构建中不可用。
func (r *Renderer) MeasureTextBox(_ context.Context, _ Draw, _ float32) (float32, float32, bool) {
	return 0, 0, false
}

// MeasureFlex 在纯 Go 构建中使用可移植布局引擎。
func MeasureFlex(ctx context.Context, frame FlexFrame, items []FlexItem) (Layout, []Layout, error) {
	size, layout, err := MeasurePortableFlex(ctx, frame, items)
	if errors.Is(err, ErrPortableFlexUnsupported) {
		err = errors.Join(ErrUnavailable, err)
	}
	return size, layout, err
}

// MeasureParagraph 在未链接原生渲染器时无法测量段落。
func (r *Renderer) MeasureParagraph(context.Context, Draw, float32) (ParagraphMetrics, bool) {
	return ParagraphMetrics{}, false
}
