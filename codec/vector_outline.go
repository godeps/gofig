package codec

import (
	"context"
	"fmt"
	"math"
)

// OutlinePaths 从原稿区域及余下的边重建轮廓，保留圆角和开放子路径。
func (network *VectorNetwork) OutlinePaths(ctx context.Context, radius float32) ([]GeometryPath, error) {
	paths, err := network.RegionPaths(ctx)
	if err != nil {
		return nil, err
	}
	used := make([]bool, len(network.Segments))
	for _, region := range network.Regions {
		for _, loop := range region.Loops {
			for _, index := range loop {
				used[index] = true
			}
		}
	}
	adjacent := make([][]int, len(network.Vertices))
	var order []uint32
	for i, edge := range network.Segments {
		if used[i] {
			continue
		}
		for _, vertex := range [2]uint32{edge.Start, edge.End} {
			if len(adjacent[vertex]) == 0 {
				order = append(order, vertex)
			}
			adjacent[vertex] = append(adjacent[vertex], i)
		}
	}
	if len(order) == 0 {
		return paths, nil
	}
	var starts []uint32
	for _, vertex := range order {
		if len(adjacent[vertex]) == 1 {
			starts = append(starts, vertex)
		}
	}
	if len(starts) == 0 {
		starts = append(starts, order[0])
	}
	path := GeometryPath{WindingRule: "NONZERO"}
	// 每个顶点单独记录已访问的边，在高分支度的路径上也只遍历一次。
	cursor := make([]int, len(adjacent))
	for _, start := range starts {
		var chain []int
		current := start
		for cursor[current] < len(adjacent[current]) {
			index := adjacent[current][cursor[current]]
			cursor[current]++
			if used[index] {
				continue
			}
			used[index] = true
			chain = append(chain, index)
			edge := network.Segments[index]
			if edge.Start == current {
				current = edge.End
			} else {
				current = edge.Start
			}
		}
		if len(chain) > 0 {
			path.Commands = network.appendOutlineChain(path.Commands, chain, radius)
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if len(path.Commands) > 16<<20 {
			return nil, fmt.Errorf("FIG outline path exceeds 16 MiB")
		}
	}
	for i, edge := range network.Segments {
		if used[i] {
			continue
		}
		path.Commands = pathPoints(path.Commands, 1, network.Vertices[edge.Start].VectorPoint)
		path.Commands = network.appendOutlineEdge(path.Commands, edge, edge.Start)
		if len(path.Commands) > 16<<20 {
			return nil, fmt.Errorf("FIG outline path exceeds 16 MiB")
		}
	}
	if err := validatePath(ctx, path.Commands); err != nil {
		return nil, err
	}
	return append(paths, path), nil
}

func (network *VectorNetwork) appendOutlineEdge(path []byte, edge VectorSegment, from uint32) []byte {
	start, end := edge.Start, edge.End
	a, b := edge.TangentStart, edge.TangentEnd
	if from != start {
		start, end = end, start
		a, b = b, a
	}
	p, q := network.Vertices[start].VectorPoint, network.Vertices[end].VectorPoint
	if a == (VectorPoint{}) && b == (VectorPoint{}) {
		return pathPoints(path, 2, q)
	}
	return pathPoints(path, 4, VectorPoint{X: p.X + a.X, Y: p.Y + a.Y}, VectorPoint{X: q.X + b.X, Y: q.Y + b.Y}, q)
}

type outlineCorner struct{ start, control1, control2, end VectorPoint }

func makeOutlineCorner(before, vertex, after VectorPoint, radius float64) (c outlineCorner, ok bool) {
	ix, iy := vertex.X-before.X, vertex.Y-before.Y
	ox, oy := after.X-vertex.X, after.Y-vertex.Y
	l, r := math.Hypot(ix, iy), math.Hypot(ox, oy)
	if radius <= 0 || l == 0 || r == 0 {
		return c, false
	}
	ix, iy, ox, oy = ix/l, iy/l, ox/r, oy/r
	angle := math.Acos(max(-1, min(1, ix*ox+iy*oy)))
	if angle <= 1e-6 {
		return c, false
	}
	tangent := math.Tan(angle / 2)
	reach := min(radius*tangent, l/2, r/2)
	handle := 4.0 / 3 * math.Tan(angle/4) * reach / tangent
	c.start = VectorPoint{X: vertex.X - ix*reach, Y: vertex.Y - iy*reach}
	c.end = VectorPoint{X: vertex.X + ox*reach, Y: vertex.Y + oy*reach}
	c.control1 = VectorPoint{X: c.start.X + ix*handle, Y: c.start.Y + iy*handle}
	c.control2 = VectorPoint{X: c.end.X - ox*handle, Y: c.end.Y - oy*handle}
	return c, true
}

func (network *VectorNetwork) appendOutlineChain(path []byte, chain []int, radius float32) []byte {
	first := network.Segments[chain[0]]
	current := first.Start
	if len(chain) > 1 {
		second := network.Segments[chain[1]]
		if first.Start == second.Start || first.Start == second.End {
			current = first.End
		}
	}
	order := []uint32{current}
	for _, i := range chain {
		edge := network.Segments[i]
		if edge.Start == current {
			current = edge.End
		} else {
			current = edge.Start
		}
		order = append(order, current)
	}
	closed := len(chain) > 2 && order[0] == current
	cornerAt := func(i int) (outlineCorner, bool) {
		left, right := network.Segments[chain[i-1]], network.Segments[chain[i%len(chain)]]
		if left.TangentStart != (VectorPoint{}) || left.TangentEnd != (VectorPoint{}) || right.TangentStart != (VectorPoint{}) || right.TangentEnd != (VectorPoint{}) {
			return outlineCorner{}, false
		}
		vertex := network.Vertices[order[i]]
		r := radius
		if vertex.CornerRadius != nil {
			r = *vertex.CornerRadius
		}
		return makeOutlineCorner(network.Vertices[order[i-1]].VectorPoint, vertex.VectorPoint, network.Vertices[order[i%len(chain)+1]].VectorPoint, float64(r))
	}
	begin := network.Vertices[order[0]].VectorPoint
	if closed {
		if c, ok := cornerAt(len(chain)); ok {
			begin = c.end
		}
	}
	path = pathPoints(path, 1, begin)
	for j, index := range chain {
		if j+1 < len(chain) || closed {
			if c, ok := cornerAt(j + 1); ok {
				path = pathPoints(path, 2, c.start)
				path = pathPoints(path, 4, c.control1, c.control2, c.end)
				continue
			}
		}
		path = network.appendOutlineEdge(path, network.Segments[index], order[j])
	}
	if closed {
		path = append(path, 0)
	}
	return path
}
