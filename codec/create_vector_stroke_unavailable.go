//go:build !gofig_native || !cgo

package codec

import "context"

// 纯 Go 构建保存可编辑网络与描边参数。Skia 轮廓缓存仅在原生构建中生成。
func createdStrokeOutlines(context.Context, *VectorNetwork, []GeometryPath, LayerStroke) ([]GeometryPath, error) {
	return nil, nil
}
