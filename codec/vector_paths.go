package codec

import (
	"context"
	"encoding/binary"
	"errors"
	"math"
	"slices"
)

// IsStraightSegment reports a single open line with no enclosed fill, even in a VECTOR layer.
func (network *VectorNetwork) IsStraightSegment() bool {
	if network == nil || len(network.Regions) != 0 || len(network.Vertices) != 2 || len(network.Segments) != 1 {
		return false
	}
	edge := network.Segments[0]
	return edge.Start != edge.End && edge.TangentStart == (VectorPoint{}) && edge.TangentEnd == (VectorPoint{})
}

// RegionPaths 以编辑网络中的原始边重建各区域的绘制命令。
func (network *VectorNetwork) RegionPaths(ctx context.Context) ([]GeometryPath, error) {
	paths := make([]GeometryPath, 0, len(network.Regions))
	for _, region := range network.Regions {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		path := GeometryPath{WindingRule: region.WindingRule}
		for _, loop := range region.Loops {
			if len(loop) == 0 {
				continue
			}
			first := network.Segments[loop[0]]
			current := first.Start
			if len(loop) > 1 {
				second := network.Segments[loop[1]]
				if first.End != second.Start && first.End != second.End {
					current = first.End
				}
			}
			start := current
			path.Commands = pathPoints(path.Commands, 1, network.Vertices[current].VectorPoint)
			for _, index := range loop {
				segment := network.Segments[index]
				if current != segment.Start && current != segment.End {
					return nil, errors.New("FIG 区域含有不相连的边")
				}
				next := segment.End
				ts, te := segment.TangentStart, segment.TangentEnd
				if current != segment.Start {
					next, ts, te = segment.Start, te, ts
				}
				p0, p3 := network.Vertices[current].VectorPoint, network.Vertices[next].VectorPoint
				if ts == (VectorPoint{}) && te == (VectorPoint{}) {
					path.Commands = pathPoints(path.Commands, 2, p3)
				} else {
					path.Commands = pathPoints(path.Commands, 4,
						VectorPoint{X: p0.X + ts.X, Y: p0.Y + ts.Y},
						VectorPoint{X: p3.X + te.X, Y: p3.Y + te.Y}, p3)
				}
				current = next
			}
			if current != start {
				return nil, errors.New("FIG 图层填充区域未闭合")
			}
			path.Commands = append(path.Commands, 0)
			if len(path.Commands) > 16<<20 {
				return nil, errors.New("FIG 填充区域路径超限")
			}
		}
		if err := validatePath(ctx, path.Commands); err != nil {
			return nil, err
		}
		paths = append(paths, path)
	}
	return paths, nil
}

func pathPoints(dst []byte, op byte, points ...VectorPoint) []byte {
	dst = append(dst, op)
	for _, point := range points {
		dst = binary.LittleEndian.AppendUint32(dst, math.Float32bits(float32(point.X)))
		dst = binary.LittleEndian.AppendUint32(dst, math.Float32bits(float32(point.Y)))
	}
	return dst
}

// 开放的边保留存档的整条描边，闭合路径才按填充轮廓裁切对齐。
func (network *VectorNetwork) hasOpenEdges() bool {
	degrees := make([]int, len(network.Vertices))
	for _, segment := range network.Segments {
		degrees[segment.Start]++
		degrees[segment.End]++
	}
	return slices.ContainsFunc(degrees, func(degree int) bool { return degree == 1 })
}

// openStrokePath 只重建连通且无分叉的一条开放路径。端点和连接可以交给 Skia。
func (network *VectorNetwork) openStrokePath(ctx context.Context) ([]byte, error) {
	if len(network.Segments) == 0 || len(network.Segments) >= 200_000 {
		return nil, nil
	}
	type edges struct {
		index [2]int
		count int
	}
	adjacent := make([]edges, len(network.Vertices))
	for i, segment := range network.Segments {
		for _, vertex := range [...]uint32{segment.Start, segment.End} {
			entry := &adjacent[vertex]
			if entry.count == 2 {
				return nil, nil
			}
			entry.index[entry.count] = i
			entry.count++
		}
	}
	start := -1
	for i, vertex := range network.Vertices {
		if vertex.StrokeCap != "" || vertex.StrokeJoin != "" || vertex.CornerRadius != nil {
			return nil, nil
		}
		if start < 0 && adjacent[i].count == 1 {
			start = i
		}
	}
	if start < 0 {
		return nil, nil
	}
	current, previous := uint32(start), -1
	path := pathPoints(nil, 1, network.Vertices[current].VectorPoint)
	for range network.Segments {
		entry := adjacent[current]
		index := entry.index[0]
		if index == previous {
			if entry.count != 2 {
				return nil, nil
			}
			index = entry.index[1]
		}
		segment := network.Segments[index]
		next, ts, te := segment.End, segment.TangentStart, segment.TangentEnd
		if current != segment.Start {
			next, ts, te = segment.Start, te, ts
		}
		p0, p3 := network.Vertices[current].VectorPoint, network.Vertices[next].VectorPoint
		if ts == (VectorPoint{}) && te == (VectorPoint{}) {
			path = pathPoints(path, 2, p3)
		} else {
			path = pathPoints(path, 4, VectorPoint{X: p0.X + ts.X, Y: p0.Y + ts.Y}, VectorPoint{X: p3.X + te.X, Y: p3.Y + te.Y}, p3)
		}
		current, previous = next, index
	}
	return path, validatePath(ctx, path)
}
