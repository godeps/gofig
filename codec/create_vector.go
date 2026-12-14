package codec

import (
	"context"
	"encoding/binary"
	"errors"
	"math"
	"slices"

	"github.com/godeps/gofig/codec/kiwi"
)

func (d *Document) createdVector(ctx context.Context, spec LayerSpec, fields map[string]any) ([][]byte, error) {
	network := spec.Vector
	if network == nil {
		return nil, nil
	}
	if spec.Kind != "VECTOR" {
		return nil, errors.New("可编辑矢量网络要求 VECTOR 图层")
	}
	var stroke *LayerStroke
	if spec.Visual.Stroke != nil &&
		slices.ContainsFunc(spec.Visual.Strokes, func(paint LayerPaint) bool { return paint.Visible && paint.Opacity > 0 }) {
		stroke = spec.Visual.Stroke
	}
	return d.encodeNewVector(ctx, network, spec.Bounds, stroke, fields)
}

func (d *Document) encodeNewVector(ctx context.Context, network *VectorNetwork, bounds Bounds, stroke *LayerStroke, fields map[string]any) ([][]byte, error) {
	blob, err := encodeCreatedNetwork(ctx, network)
	if err != nil {
		return nil, err
	}
	paths, err := createdRegionPaths(ctx, network)
	if err != nil {
		return nil, err
	}
	var strokes []GeometryPath
	if stroke != nil && stroke.Weight > 0 {
		strokes, err = createdStrokeOutlines(ctx, network, paths, *stroke)
		if err != nil {
			return nil, err
		}
	}
	if len(d.blobs)+1+len(paths)+len(strokes) > kiwi.MaxNodeRecords {
		return nil, kiwi.ErrLimit
	}
	fields["vectorData"] = map[string]any{
		"vectorNetworkBlob": uint32(len(d.blobs)),
		"normalizedSize":    map[string]any{"x": bounds.Width, "y": bounds.Height},
	}
	blobs := [][]byte{blob}
	for _, group := range []struct {
		name  string
		paths []GeometryPath
	}{{"fillGeometry", paths}, {"strokeGeometry", strokes}} {
		records := make([]any, 0, len(group.paths))
		for _, path := range group.paths {
			if len(path.Commands) == 0 {
				continue
			}
			rule := "NONZERO"
			if path.WindingRule == "EVENODD" {
				rule = "ODD"
			}
			records = append(records, map[string]any{"commandsBlob": uint32(len(d.blobs) + len(blobs)), "windingRule": rule})
			blobs = append(blobs, path.Commands)
		}
		if len(records) != 0 {
			fields[group.name] = records
		}
	}
	return blobs, nil
}

// 可编辑网络编码遵循本仓 design/packages/fig/src/node-change/vector/network.ts 的 FIG 格式。
// Copyright (c) 2026 Danila Poyarkov and OpenPencil contributors，MIT 许可见 design/LICENSE。
func encodeCreatedNetwork(ctx context.Context, network *VectorNetwork) ([]byte, error) {
	vertices, segments, regions := len(network.Vertices), len(network.Segments), len(network.Regions)
	if vertices > 200_000 || segments > 200_000 || regions > 20_000 {
		return nil, kiwi.ErrLimit
	}
	size := 12 + vertices*12 + segments*28
	for _, region := range network.Regions {
		if len(region.Loops) > 20_000 {
			return nil, kiwi.ErrLimit
		}
		size += 8
		for _, loop := range region.Loops {
			if len(loop) > 200_000 || size+4+len(loop)*4 > 16<<20 {
				return nil, kiwi.ErrLimit
			}
			size += 4 + len(loop)*4
		}
	}
	data := make([]byte, 0, size)
	word := func(v uint32) { data = binary.LittleEndian.AppendUint32(data, v) }
	point := func(v VectorPoint) {
		word(math.Float32bits(float32(v.X)))
		word(math.Float32bits(float32(v.Y)))
	}
	word(uint32(vertices))
	word(uint32(segments))
	word(uint32(regions))
	for i, vertex := range network.Vertices {
		if i%1024 == 0 && ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if !validVectorPoint(vertex.VectorPoint) || vertex.StrokeStyle != nil || vertex.StrokeCap != "" ||
			vertex.StrokeJoin != "" || vertex.CornerRadius != nil || vertex.HandleMirroring != "" && vertex.HandleMirroring != "NONE" {
			return nil, errors.New("新矢量顶点的坐标或样式无效")
		}
		word(0)
		point(vertex.VectorPoint)
	}
	for i, segment := range network.Segments {
		if i%1024 == 0 && ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if segment.Start >= uint32(vertices) || segment.End >= uint32(vertices) || segment.StrokeStyle != nil ||
			!validVectorPoint(segment.TangentStart) || !validVectorPoint(segment.TangentEnd) {
			return nil, errors.New("新矢量边的顶点、切线或样式无效")
		}
		word(0)
		word(segment.Start)
		point(segment.TangentStart)
		word(segment.End)
		point(segment.TangentEnd)
	}
	for _, region := range network.Regions {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if region.Paints != nil || region.FillStyle != nil || region.StrokeStyle != nil {
			return nil, errors.New("新矢量区域的独立样式尚未支持")
		}
		switch region.WindingRule {
		case "NONZERO":
			word(1)
		case "EVENODD":
			word(0)
		default:
			return nil, errors.New("新矢量区域的填充规则无效")
		}
		word(uint32(len(region.Loops)))
		for _, loop := range region.Loops {
			word(uint32(len(loop)))
			for _, index := range loop {
				if index >= uint32(segments) {
					return nil, errors.New("新矢量区域引用了不存在的边")
				}
				word(index)
			}
		}
	}
	return data, nil
}

// FIG 的可编辑网络保留开放边。按 SVG 的填充规则只在保存的轮廓中隐式闭合。
func createdRegionPaths(ctx context.Context, network *VectorNetwork) ([]GeometryPath, error) {
	closed := *network
	closed.Regions = slices.Clone(network.Regions)
	for i, region := range network.Regions {
		cloned := false
		for j, loop := range region.Loops {
			if len(loop) == 0 {
				continue
			}
			first := network.Segments[loop[0]]
			start := first.Start
			if len(loop) > 1 {
				next := network.Segments[loop[1]]
				if first.End != next.Start && first.End != next.End {
					start = first.End
				}
			}
			end := start
			for k, index := range loop {
				edge := network.Segments[index]
				switch end {
				case edge.Start:
					end = edge.End
				case edge.End:
					end = edge.Start
				default:
					return nil, errors.New("新矢量区域含有不相连的边")
				}
				if k%1024 == 0 && ctx.Err() != nil {
					return nil, ctx.Err()
				}
			}
			if end == start {
				continue
			}
			if len(closed.Segments) == len(network.Segments) {
				closed.Segments = slices.Clone(network.Segments)
			}
			if !cloned {
				closed.Regions[i].Loops = slices.Clone(region.Loops)
				cloned = true
			}
			closeIndex := uint32(len(closed.Segments))
			closed.Segments = append(closed.Segments, VectorSegment{Start: end, End: start})
			closed.Regions[i].Loops[j] = append(slices.Clone(loop), closeIndex)
		}
	}
	return closed.RegionPaths(ctx)
}

// AuthoredVectorGeometry validates a literal editable vector network and
// returns its encoded network and canonical region geometry. This is the
// same representation used by AddLayer for new VECTOR records.
func AuthoredVectorGeometry(ctx context.Context, network *VectorNetwork) ([]byte, []GeometryPath, error) {
	if network == nil {
		return nil, nil, errors.New("vector network required")
	}
	raw, err := encodeCreatedNetwork(ctx, network)
	if err != nil {
		return nil, nil, err
	}
	paths, err := createdRegionPaths(ctx, network)
	return raw, paths, err
}
