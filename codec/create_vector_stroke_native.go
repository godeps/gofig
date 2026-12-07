//go:build gofig_native && cgo

package codec

/*
#cgo CXXFLAGS: -std=c++20
#include <stdint.h>
#include <stdlib.h>

int peek_create_stroke_outline(const uint8_t* commands, size_t length, float weight,
    int cap, int join, const float* dashes, size_t dash_count,
    uint8_t** result, size_t* result_length, int* even_odd);
*/
import "C"

import (
	"context"
	"errors"
	"math"
	"unsafe"

	figrender "github.com/godeps/gofig/render"
)

func createdStrokeOutlines(ctx context.Context, network *VectorNetwork, regions []GeometryPath, stroke LayerStroke) ([]GeometryPath, error) {
	if len(network.Segments) == 0 {
		return nil, nil
	}
	// 一条开放中心线可以直接描绘，并在后续修改线宽时保持可编辑。
	if len(regions) == 0 {
		center, err := network.openStrokePath(ctx)
		if err != nil || len(center) != 0 {
			return nil, err
		}
	}
	if !supportsStrokeCap(stroke.Cap) {
		return nil, errors.New("新矢量网络的描边端点尚未支持")
	}
	dashes, err := normalizeDashPattern(stroke.Dashes)
	if err != nil {
		return nil, err
	}
	if err := limitCreatedDashWork(network, dashes); err != nil {
		return nil, err
	}
	var outlines []GeometryPath
	for _, region := range regions {
		if len(region.Commands) == 0 {
			continue
		}
		weight := stroke.Weight
		side := stroke.Align == "INSIDE" || stroke.Align == "OUTSIDE"
		if side {
			weight *= 2
		}
		outline, err := createStrokeOutline(ctx, region.Commands, weight, stroke, dashes)
		if err != nil {
			return nil, err
		}
		if side && len(outline.Commands) != 0 && (len(regions) > 1 || network.hasOpenEdges()) {
			// 开放边不应被裁掉。分开烘焙闭合区域的描边侧，再保留开放中心线的整宽。
			outline, err = clipCreatedStroke(ctx, outline, region, stroke.Align)
			if err != nil {
				return nil, err
			}
		}
		if len(outline.Commands) != 0 {
			outlines = append(outlines, outline)
		}
	}
	free := createdFreeStrokeCommands(network)
	if len(free) != 0 {
		outline, err := createStrokeOutline(ctx, free, stroke.Weight, stroke, dashes)
		if err != nil {
			return nil, err
		}
		if len(outline.Commands) != 0 {
			outlines = append(outlines, outline)
		}
	}
	return outlines, nil
}

func limitCreatedDashWork(network *VectorNetwork, dashes []float32) error {
	if len(dashes) == 0 {
		return nil
	}
	period := float64(0)
	for _, dash := range dashes {
		period += float64(dash)
	}
	length := float64(0)
	distance := func(a, b VectorPoint) float64 { return math.Hypot(a.X-b.X, a.Y-b.Y) }
	for _, edge := range network.Segments {
		a, b := network.Vertices[edge.Start].VectorPoint, network.Vertices[edge.End].VectorPoint
		p := VectorPoint{X: a.X + edge.TangentStart.X, Y: a.Y + edge.TangentStart.Y}
		q := VectorPoint{X: b.X + edge.TangentEnd.X, Y: b.Y + edge.TangentEnd.Y}
		length += distance(a, p) + distance(p, q) + distance(q, b)
	}
	if length/period*float64(len(dashes)) > 100_000 {
		return errors.New("新矢量虚线的轮廓复杂度超限")
	}
	return nil
}

func createdFreeStrokeCommands(network *VectorNetwork) []byte {
	regionEdges := make([]bool, len(network.Segments))
	for _, region := range network.Regions {
		for _, loop := range region.Loops {
			for _, edge := range loop {
				regionEdges[edge] = true
			}
		}
	}
	var commands []byte
	var first, last uint32
	contour := false
	closeContour := func() {
		if contour && first == last {
			commands = append(commands, 0)
		}
	}
	for i, edge := range network.Segments {
		if regionEdges[i] {
			closeContour()
			contour = false
			continue
		}
		a, b := network.Vertices[edge.Start].VectorPoint, network.Vertices[edge.End].VectorPoint
		if !contour || edge.Start != last {
			closeContour()
			commands = pathPoints(commands, 1, a)
			first, contour = edge.Start, true
		}
		if edge.TangentStart == (VectorPoint{}) && edge.TangentEnd == (VectorPoint{}) {
			commands = pathPoints(commands, 2, b)
		} else {
			p := VectorPoint{X: a.X + edge.TangentStart.X, Y: a.Y + edge.TangentStart.Y}
			q := VectorPoint{X: b.X + edge.TangentEnd.X, Y: b.Y + edge.TangentEnd.Y}
			commands = pathPoints(commands, 4, p, q, b)
		}
		last = edge.End
	}
	closeContour()
	return commands
}

func clipCreatedStroke(ctx context.Context, outline, region GeometryPath, alignment string) (GeometryPath, error) {
	op := figrender.PathIntersect
	if alignment == "OUTSIDE" {
		op = figrender.PathSubtract
	}
	identity := [6]float32{1, 0, 0, 0, 1, 0}
	result, err := figrender.CombinePaths(ctx, op, []figrender.PathOperand{
		{Shape: figrender.Path, Matrix: identity, Data: outline.Commands, EvenOdd: outline.WindingRule == "EVENODD"},
		{Shape: figrender.Path, Matrix: identity, Data: region.Commands, EvenOdd: region.WindingRule == "EVENODD"},
	})
	rule := "NONZERO"
	if result.EvenOdd {
		rule = "EVENODD"
	}
	return GeometryPath{Commands: result.Data, WindingRule: rule}, err
}

func createStrokeOutline(ctx context.Context, commands []byte, weight float32, stroke LayerStroke, dashes []float32) (GeometryPath, error) {
	if err := validatePath(ctx, commands); err != nil {
		return GeometryPath{}, err
	}
	cap := map[string]C.int{"ROUND": 1, "SQUARE": 2}[stroke.Cap]
	join := map[string]C.int{"ROUND": 1, "BEVEL": 2}[stroke.Join]
	var data *C.uint8_t
	var size C.size_t
	var odd C.int
	ok := C.peek_create_stroke_outline(
		(*C.uint8_t)(unsafe.Pointer(unsafe.SliceData(commands))), C.size_t(len(commands)), C.float(weight), cap, join,
		(*C.float)(unsafe.Pointer(unsafe.SliceData(dashes))), C.size_t(len(dashes)), &data, &size, &odd,
	)
	defer C.free(unsafe.Pointer(data))
	if ok == 0 || size > 16<<20 {
		return GeometryPath{}, errors.New("Skia 无法保存新矢量描边的轮廓")
	}
	path := GeometryPath{WindingRule: "NONZERO", Commands: C.GoBytes(unsafe.Pointer(data), C.int(size))}
	if odd != 0 {
		path.WindingRule = "EVENODD"
	}
	return path, validatePath(ctx, path.Commands)
}
