package codec

// 多边形和星形的圆角算法来自本仓 design/packages/scene-graph/src/polygon.ts。
// Copyright (c) 2026 Danila Poyarkov and OpenPencil contributors，MIT 许可见 design/LICENSE。

import (
	"fmt"
	"math"
)

func (n Node) IsPolygon() bool { return n.Kind == "REGULAR_POLYGON" || n.Kind == "STAR" }

type polygonPoint struct{ x, y float64 }

func (p polygonPoint) delta(q polygonPoint) polygonPoint { return polygonPoint{p.x - q.x, p.y - q.y} }
func (p polygonPoint) along(dir polygonPoint, distance float64) polygonPoint {
	return polygonPoint{p.x + dir.x*distance, p.y + dir.y*distance}
}
func (p polygonPoint) unit() polygonPoint {
	l := math.Hypot(p.x, p.y)
	if l == 0 {
		return polygonPoint{}
	}
	return polygonPoint{p.x / l, p.y / l}
}
func (p polygonPoint) normal(towards polygonPoint) polygonPoint {
	n := polygonPoint{-p.y, p.x}
	if n.x*towards.x+n.y*towards.y < 0 {
		return polygonPoint{-n.x, -n.y}
	}
	return n
}
func (p polygonPoint) rotate(towards polygonPoint, angle float64) polygonPoint {
	n := p.normal(towards)
	s, c := math.Sincos(angle)
	return polygonPoint{p.x*c + n.x*s, p.y*c + n.y*s}
}
func (p polygonPoint) vector() VectorPoint { return VectorPoint{X: p.x, Y: p.y} }

type polygonCorner struct {
	vertex, incoming, outgoing   polygonPoint
	turn, factor, radius, extent float64
}

// PolygonOutline 根据角数、内半径、尺寸、圆角与平滑度重算可编辑轮廓。
func (n Node) PolygonOutline() (GeometryPath, error) {
	if !n.IsPolygon() || n.IndependentCorners || n.PointCount < 3 || n.PointCount > 60 ||
		!finite(n.StarInnerRadius) || n.StarInnerRadius < 0 || n.StarInnerRadius > 1 ||
		!strokeLength(n.Width) || !strokeLength(n.Height) || !strokeLength(n.Radius) ||
		!finite(n.CornerSmoothing) || n.CornerSmoothing < 0 || n.CornerSmoothing > 1 {
		return GeometryPath{}, fmt.Errorf("图层 %s 的多边形参数无效", n.ID)
	}
	count := int(n.PointCount)
	if n.Kind == "STAR" {
		count *= 2
	}
	corners := make([]polygonCorner, count)
	w, h := float64(n.Width)/2, float64(n.Height)/2
	for i := range corners {
		r := 1.0
		if n.Kind == "STAR" && i%2 == 1 {
			r = float64(n.StarInnerRadius)
		}
		s, c := math.Sincos(-math.Pi/2 + 2*math.Pi*float64(i)/float64(count))
		corners[i].vertex = polygonPoint{w + w*r*c, h + h*r*s}
	}
	for i := range corners {
		c := &corners[i]
		c.incoming = c.vertex.delta(corners[(i+count-1)%count].vertex).unit()
		c.outgoing = corners[(i+1)%count].vertex.delta(c.vertex).unit()
		dot := c.incoming.x*c.outgoing.x + c.incoming.y*c.outgoing.y
		c.turn = math.Acos(min(1, max(-1, dot)))
		c.factor = math.Tan(c.turn / 2)
	}
	// 相邻两角分用同一条边，对每个角分别限制半径，整条轮廓共用能容纳的平滑度。
	smoothing := float64(n.CornerSmoothing)
	for i := range corners {
		c := &corners[i]
		c.radius = float64(n.Radius)
		for _, neighbor := range [2]int{(i + count - 1) % count, (i + 1) % count} {
			q := corners[neighbor]
			d := q.vertex.delta(c.vertex)
			if sum := c.factor + q.factor; sum > 0 {
				c.radius = min(c.radius, math.Hypot(d.x, d.y)/sum)
			}
		}
		c.extent = c.radius * c.factor
	}
	for i, c := range corners {
		if c.extent == 0 {
			continue
		}
		for _, neighbor := range [2]int{(i + count - 1) % count, (i + 1) % count} {
			q := corners[neighbor]
			d := q.vertex.delta(c.vertex)
			budget := math.Hypot(d.x, d.y) * c.extent / (c.extent + q.extent)
			smoothing = min(smoothing, budget/c.extent-1)
		}
	}
	// A saturated edge has no space for transition curves. Rounding a
	// shared edge budget on ARM64 can leave a positive sub-ULP residue.
	if smoothing < 1e-12 {
		smoothing = 0
	}
	path := GeometryPath{WindingRule: "NONZERO"}
	var position polygonPoint
	line := func(p polygonPoint) {
		op := byte(2)
		if len(path.Commands) == 0 {
			op = 1
		} else if d := p.delta(position); math.Hypot(d.x, d.y) < 1e-6 {
			return
		}
		path.Commands = pathPoints(path.Commands, op, p.vector())
		position = p
	}
	cubic := func(a, b, end polygonPoint) {
		path.Commands = pathPoints(path.Commands, 4, a.vector(), b.vector(), end.vector())
		position = end
	}
	for _, c := range corners {
		if c.radius == 0 || c.turn == 0 {
			line(c.vertex)
			continue
		}
		p := (1 + smoothing) * c.extent
		ease := c.turn * smoothing / 2
		sin, cos := math.Sincos(ease)
		toEase := c.radius * math.Tan(ease/2)
		run, rise := toEase*cos, toEase*sin
		arcStart := c.extent - c.radius*sin - rise
		b := (p - arcStart - run - rise) / 3
		a := 2 * b
		in, out := c.incoming, c.outgoing
		start, end := c.vertex.along(in, -p), c.vertex.along(out, p)
		from := start.along(in, a+b+run).along(in.normal(out), rise)
		to := end.along(out, -(a+b+run)).along(out.normal(polygonPoint{-in.x, -in.y}), rise)
		line(start)
		if ease > 0 {
			cubic(start.along(in, a), start.along(in, a+b), from)
		}
		if sweep := c.turn - 2*ease; sweep > 0 {
			handle := 4.0 / 3 * math.Tan(sweep/4) * c.radius
			cubic(from.along(in.rotate(out, ease), handle), to.along(out.rotate(in, ease), -handle), to)
		}
		if ease > 0 {
			cubic(end.along(out, -(a+b)), end.along(out, -a), end)
		}
	}
	path.Commands = append(path.Commands, 0)
	return path, nil
}
