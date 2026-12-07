//go:build gofig_native && cgo

package render

/*
#include <stdlib.h>
#include "bridge.h"
*/
import "C"

import (
	"context"
	"fmt"
	"unsafe"
)

// CombinePaths 使用 Skia PathOps 合并已放置的轮廓，并返回 FIG 路径命令。
func CombinePaths(ctx context.Context, operation PathOperation, paths []PathOperand) (PathResult, error) {
	if operation < PathUnion || operation > PathXOR || len(paths) > 4096 {
		return PathResult{}, fmt.Errorf("FIG 布尔运算类型或操作数数量无效")
	}
	if err := ctx.Err(); err != nil || len(paths) == 0 {
		return PathResult{}, err
	}
	var payload []byte
	operands := make([]C.PeekPathOperand, len(paths))
	for i, path := range paths {
		if err := ctx.Err(); err != nil {
			return PathResult{}, err
		}
		if len(path.Data) > 16<<20 || len(payload)+len(path.Data) > 32<<20 ||
			!length(path.Width) || !length(path.Height) || !length(path.Radius) || !length(path.StrokeWidth) {
			return PathResult{}, fmt.Errorf("FIG 布尔操作数几何超限")
		}
		item := &operands[i]
		for j, value := range path.Matrix {
			if !finite(value) {
				return PathResult{}, fmt.Errorf("FIG 布尔操作数变换无效")
			}
			item.matrix[j] = C.float(value)
		}
		item.shape = C.uint32_t(path.Shape)
		item.stroke_width = C.float(path.StrokeWidth)
		switch path.StrokeAlign {
		case "", "CENTER":
		case "INSIDE":
			item.stroke_align = 1
		case "OUTSIDE":
			item.stroke_align = 2
		default:
			return PathResult{}, fmt.Errorf("FIG 布尔操作数描边对齐无效: %q", path.StrokeAlign)
		}
		if path.IncludeFill {
			item.include_fill = 1
		}
		item.width, item.height, item.radius = C.float(path.Width), C.float(path.Height), C.float(path.Radius)
		if path.EvenOdd {
			item.even_odd = 1
		}
		item.data = C.PeekSpan{offset: C.uint32_t(len(payload)), size: C.uint32_t(len(path.Data))}
		payload = append(payload, path.Data...)
	}
	var result C.PeekPNG
	var odd C.uint8_t
	var bounds [4]C.float
	if C.peek_path_op(C.uint32_t(operation), unsafe.SliceData(operands), C.size_t(len(operands)),
		(*C.uint8_t)(unsafe.Pointer(unsafe.SliceData(payload))), C.size_t(len(payload)), &result, &odd, &bounds[0]) == 0 {
		return PathResult{}, fmt.Errorf("Skia 无法计算 FIG 布尔路径")
	}
	if result.data != nil {
		defer C.free(unsafe.Pointer(result.data))
	}
	if err := ctx.Err(); err != nil || result.size == 0 {
		return PathResult{}, err
	}
	return PathResult{
		Data: C.GoBytes(unsafe.Pointer(result.data), C.int(result.size)), EvenOdd: odd != 0,
		Bounds: [4]float32{float32(bounds[0]), float32(bounds[1]), float32(bounds[2]), float32(bounds[3])},
	}, nil
}
