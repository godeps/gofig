package codec

// 路由算法改编自 design/packages/scene-graph/src/connectors（上游提交 05bd7c6b0329ffaca387240ba9a82dbdc26bdf0a）。
// Go 版输出连续中心线及解析包围盒。
// Copyright (c) 2026 Danila Poyarkov and OpenPencil contributors
// SPDX-License-Identifier: MIT
// 上游 MIT 许可全文见 design/LICENSE。

import (
	"errors"
	"math"
	"slices"
)

const (
	connectorEpsilon = 1e-6
	connectorStub    = 48
)

type connectorSide int

const (
	connectorTop connectorSide = iota
	connectorRight
	connectorBottom
	connectorLeft
)

var connectorOutward = [...]VectorPoint{{Y: -1}, {X: 1}, {Y: 1}, {X: -1}}

func (s connectorSide) opposite() connectorSide { return (s + 2) % 4 }
func (s connectorSide) horizontal() bool        { return s == connectorRight || s == connectorLeft }

type connectorBox struct {
	min, max VectorPoint
}

func connectorBoxFromPoints(first VectorPoint, rest ...VectorPoint) connectorBox {
	box := connectorBox{min: first, max: first}
	for _, p := range rest {
		box.min = VectorPoint{X: min(box.min.X, p.X), Y: min(box.min.Y, p.Y)}
		box.max = VectorPoint{X: max(box.max.X, p.X), Y: max(box.max.Y, p.Y)}
	}
	return box
}

func (box connectorBox) center() VectorPoint {
	return VectorPoint{X: (box.min.X + box.max.X) / 2, Y: (box.min.Y + box.max.Y) / 2}
}

func (box connectorBox) side(side connectorSide) VectorPoint {
	p := box.center()
	switch side {
	case connectorTop:
		p.Y = box.min.Y
	case connectorRight:
		p.X = box.max.X
	case connectorBottom:
		p.Y = box.max.Y
	case connectorLeft:
		p.X = box.min.X
	}
	return p
}

func (box connectorBox) touches(b connectorBox) bool {
	x := min(box.max.X, b.max.X) - max(box.min.X, b.min.X)
	y := min(box.max.Y, b.max.Y) - max(box.min.Y, b.min.Y)
	return x >= 0 && y >= 0 && (x > 0 || y > 0)
}

func (box connectorBox) exit(from, to VectorPoint) VectorPoint {
	delta := connectorDelta(from, to)
	tx, ty := math.Inf(1), math.Inf(1)
	switch {
	case delta.X > 0:
		tx = (box.max.X - from.X) / delta.X
	case delta.X < 0:
		tx = (box.min.X - from.X) / delta.X
	}
	switch {
	case delta.Y > 0:
		ty = (box.max.Y - from.Y) / delta.Y
	case delta.Y < 0:
		ty = (box.min.Y - from.Y) / delta.Y
	}
	return connectorAlong(from, delta, max(0, min(tx, ty, 1)))
}

type connectorRouteEnd struct {
	box     *connectorBox
	point   VectorPoint
	magnet  string
	outline float64
}

func (end connectorRouteEnd) attachment(side connectorSide) VectorPoint {
	if end.box == nil {
		return end.point
	}
	return end.box.side(side)
}

func (end connectorRouteEnd) sides() []connectorSide {
	if end.box != nil {
		switch end.magnet {
		case "AUTO_HORIZONTAL":
			return []connectorSide{connectorRight, connectorLeft}
		case "TOP":
			return []connectorSide{connectorTop}
		case "RIGHT":
			return []connectorSide{connectorRight}
		case "BOTTOM":
			return []connectorSide{connectorBottom}
		case "LEFT":
			return []connectorSide{connectorLeft}
		}
	}
	return []connectorSide{connectorTop, connectorRight, connectorBottom, connectorLeft}
}

func (end connectorRouteEnd) straightAnchor() VectorPoint {
	if end.box == nil {
		return end.point
	}
	sides := end.sides()
	if len(sides) == 1 {
		return end.box.side(sides[0])
	}
	return end.box.center()
}

func connectorFacing(point, other VectorPoint) connectorSide {
	d := connectorDelta(point, other)
	if math.Abs(d.X) >= math.Abs(d.Y) {
		if d.X <= 0 {
			return connectorLeft
		}
		return connectorRight
	}
	if d.Y <= 0 {
		return connectorTop
	}
	return connectorBottom
}

func selectConnectorSides(start, end connectorRouteEnd) (connectorSide, connectorSide) {
	if start.box == nil && end.box == nil {
		side := connectorFacing(end.point, start.point)
		return side.opposite(), side
	}
	best := math.Inf(1)
	var first, last connectorSide
	var from, to VectorPoint
	for _, a := range start.sides() {
		for _, b := range end.sides() {
			p, q := start.attachment(a), end.attachment(b)
			distance := math.Hypot(p.X-q.X, p.Y-q.Y)
			if distance < best-connectorEpsilon {
				best, first, last, from, to = distance, a, b, p, q
			}
		}
	}
	if start.box == nil {
		first = connectorFacing(from, to)
	}
	if end.box == nil {
		last = connectorFacing(to, from)
	}
	return first, last
}

func connectorGapTable(cap string, index int) [][2]float64 {
	switch cap {
	case "NONE", "ROUND", "SQUARE":
		return [][2]float64{{1, 3}, {2, 3.5}, {4, 6}, {8, 10.5}}
	case "ARROW_LINES":
		return [][2]float64{{1, 3}, {2, 3.5}, {4, 6.5}, {8, 10.5}}
	case "ARROW_EQUILATERAL":
		if index == 0 {
			return [][2]float64{{1, 3.25}}
		}
		return [][2]float64{{1, 2.75}, {4, 3.34}, {8, 3.39}}
	case "TRIANGLE_FILLED":
		return [][2]float64{{1, 3}, {4, 4.5}, {8, 6.5}}
	case "DIAMOND_FILLED", "CIRCLE_FILLED":
		return [][2]float64{{1, 0}}
	}
	return nil
}

func (end connectorRouteEnd) gap(cap string, weight float64, index int) float64 {
	if end.magnet == "NONE" {
		return 0
	}
	table := connectorGapTable(cap, index)
	previous := table[0]
	for _, point := range table[1:] {
		if weight <= point[0] {
			gap := previous[1] + (point[1]-previous[1])*max(0, weight-previous[0])/(point[0]-previous[0])
			return gap + end.outline
		}
		previous = point
	}
	if previous[1] == 0 {
		return 0
	}
	return previous[1] + end.outline
}

type connectorControl struct {
	point      VectorPoint
	horizontal bool
}

type connectorRoute struct {
	points   []VectorPoint
	tangents [2]VectorPoint // 仅用于单段三次曲线，切线相对各自端点。
}

func routeLiveConnector(source liveConnectorSource, ends [2]connectorRouteEnd) (connectorRoute, error) {
	a, b := ends[0], ends[1]
	gapA, gapB := a.gap(source.caps[0], source.weight, 0), b.gap(source.caps[1], source.weight, 1)
	if source.line == "STRAIGHT" {
		from, to := a.straightAnchor(), b.straightAnchor()
		start, end := from, to
		if a.box != nil {
			start = a.box.exit(from, to)
		}
		if b.box != nil {
			end = b.box.exit(to, from)
		}
		direction := connectorUnit(start, end, 0)
		return connectorRoute{points: []VectorPoint{connectorAlong(start, direction, gapA), connectorAlong(end, direction, -gapB)}}, nil
	}
	sideA, sideB := selectConnectorSides(a, b)
	from, to := a.attachment(sideA), b.attachment(sideB)
	if a.box != nil && b.box != nil && a.box.touches(*b.box) {
		return connectorRoute{points: []VectorPoint{from}}, nil
	}
	if source.line == "CURVED" {
		if len(source.bezier) == 2 {
			h1, h2 := source.bezier[0].point, source.bezier[1].point
			from = connectorAlong(from, connectorUnit(from, h1, connectorEpsilon), gapA)
			to = connectorAlong(to, connectorUnit(to, h2, connectorEpsilon), gapB)
			return connectorRoute{points: []VectorPoint{from, to}, tangents: [2]VectorPoint{connectorDelta(from, h1), connectorDelta(to, h2)}}, nil
		}
		if b.box == nil && a.box != nil {
			sideB = sideA.opposite()
		}
		handle := 0.42667 * math.Hypot(to.X-from.X, to.Y-from.Y)
		dirA, dirB := connectorOutward[sideA], connectorOutward[sideB]
		from, to = connectorAlong(from, dirA, gapA), connectorAlong(to, dirB, gapB)
		route := connectorRoute{points: []VectorPoint{from, to}}
		offset := from.X - to.X
		if sideA.horizontal() {
			offset = from.Y - to.Y
		}
		if math.Abs(offset) >= connectorEpsilon || sideB != sideA.opposite() {
			route.tangents = [2]VectorPoint{
				connectorAlong(VectorPoint{}, dirA, max(0, handle-gapA)),
				connectorAlong(VectorPoint{}, dirB, max(0, handle-gapB)),
			}
		}
		return route, nil
	}
	if len(source.elbow) > 0 {
		return connectorRoute{points: controlledConnectorElbow(a, b, sideA, sideB, gapA, gapB, source.elbow)}, nil
	}
	points := routeConnectorElbow(a, b, sideA, sideB, gapA, gapB)
	if len(points) == 0 {
		return connectorRoute{}, errors.New("无法找到避开两端目标的正交路由")
	}
	return connectorRoute{points: points}, nil
}

func connectorDelta(from, to VectorPoint) VectorPoint {
	return VectorPoint{X: to.X - from.X, Y: to.Y - from.Y}
}

func connectorAlong(p, direction VectorPoint, length float64) VectorPoint {
	return VectorPoint{X: p.X + direction.X*length, Y: p.Y + direction.Y*length}
}

func connectorUnit(from, to VectorPoint, tolerance float64) VectorPoint {
	d := connectorDelta(from, to)
	length := math.Hypot(d.X, d.Y)
	if length <= tolerance {
		return VectorPoint{}
	}
	return VectorPoint{X: d.X / length, Y: d.Y / length}
}

func simplifyConnectorPoints(points []VectorPoint) []VectorPoint {
	same := func(a, b float64) bool { return math.Abs(a-b) < connectorEpsilon }
	result := points[:0]
	for _, p := range points {
		end := len(result)
		if end != 0 {
			q := result[end-1]
			if same(q.X, p.X) && same(q.Y, p.Y) {
				continue
			}
			if end >= 2 {
				r := result[end-2]
				if same(r.X, q.X) && same(q.X, p.X) || same(r.Y, q.Y) && same(q.Y, p.Y) {
					result = result[:end-1]
				}
			}
		}
		result = append(result, p)
	}
	return result
}

func connectorJoint(end connectorRouteEnd, side connectorSide) VectorPoint {
	point := end.attachment(side)
	if end.box != nil {
		point = connectorAlong(point, connectorOutward[side], connectorStub)
	}
	return point
}

func controlledConnectorElbow(a, b connectorRouteEnd, sideA, sideB connectorSide, gapA, gapB float64, controls []connectorControl) []VectorPoint {
	start, end := a.attachment(sideA), b.attachment(sideB)
	at, horizontal := start, sideA.horizontal()
	joint, endJoint := connectorJoint(a, sideA), connectorJoint(b, sideB)
	points := []VectorPoint{start}
	step := func(line float64, direction bool) {
		if horizontal == direction {
			if horizontal {
				at.X = joint.X
			} else {
				at.Y = joint.Y
			}
			points = append(points, at)
			horizontal = !horizontal
		}
		if horizontal {
			at.X = line
		} else {
			at.Y = line
		}
		points = append(points, at)
		horizontal = direction
	}
	for i, control := range controls {
		line := control.point.X
		if control.horizontal {
			line = control.point.Y
		}
		step(line, control.horizontal)
		joint = endJoint
		if i+1 < len(controls) && controls[i+1].horizontal == control.horizontal {
			joint = connectorAlong(control.point, connectorDelta(control.point, controls[i+1].point), 0.5)
		}
	}
	endLine := end.X
	if sideB.horizontal() {
		endLine = end.Y
	}
	step(endLine, sideB.horizontal())
	points = simplifyConnectorPoints(append(points, end))
	last := len(points) - 1
	if last < 1 {
		return points
	}
	inset := func(from, to VectorPoint, gap float64) VectorPoint {
		if math.Hypot(to.X-from.X, to.Y-from.Y) <= gap {
			return from
		}
		return connectorAlong(from, connectorUnit(from, to, connectorEpsilon), gap)
	}
	points[0] = inset(points[0], points[1], gapA)
	points[last] = inset(points[last], points[last-1], gapB)
	return points
}

func (r connectorRoute) network(transform [6]float32) (*VectorNetwork, Bounds, error) {
	inverse, ok := inverseTransform(transform)
	if !ok {
		return nil, Bounds{}, errors.New("连接线局部坐标变换不可逆")
	}
	if len(r.points) == 0 {
		return nil, Bounds{}, errors.New("连接线没有可编辑路径")
	}
	bounds := r.bounds()
	if !validBounds(bounds) {
		return nil, Bounds{}, errors.New("连接线路径包围盒无效")
	}
	network := &VectorNetwork{
		Vertices: make([]VectorVertex, 0, len(r.points)),
		Segments: make([]VectorSegment, 0, len(r.points)-1),
		Regions:  []VectorRegion{},
	}
	startTangent, endTangent := connectorMapTangent(inverse, r.tangents[0]), connectorMapTangent(inverse, r.tangents[1])
	if !validConnectorPoint(startTangent) || !validConnectorPoint(endTangent) {
		return nil, Bounds{}, errors.New("连接线局部切线超出有效范围")
	}
	for i, point := range r.points {
		local := connectorMapTangent(inverse, VectorPoint{X: point.X - float64(transform[2]), Y: point.Y - float64(transform[5])})
		if !validConnectorPoint(local) {
			return nil, Bounds{}, errors.New("连接线局部顶点超出有效范围")
		}
		if i > 0 && point == r.points[i-1] && r.tangents == ([2]VectorPoint{}) {
			continue
		}
		network.Vertices = append(network.Vertices, VectorVertex{VectorPoint: local})
		index := len(network.Vertices) - 1
		if index > 0 {
			network.Segments = append(network.Segments, VectorSegment{
				Start: uint32(index - 1), End: uint32(index),
				TangentStart: startTangent, TangentEnd: endTangent,
			})
		}
	}
	return network, bounds, nil
}

func validConnectorPoint(point VectorPoint) bool {
	return finite(float32(point.X)) && finite(float32(point.Y))
}

func (r connectorRoute) bounds() Bounds {
	box := connectorBoxFromPoints(r.points[0], r.points[1:]...)
	if r.tangents != ([2]VectorPoint{}) {
		a, b := r.points[0], r.points[1]
		c := connectorAlong(a, r.tangents[0], 1)
		d := connectorAlong(b, r.tangents[1], 1)
		lowX, highX := connectorCubicBounds(a.X, c.X, d.X, b.X)
		lowY, highY := connectorCubicBounds(a.Y, c.Y, d.Y, b.Y)
		box = connectorBox{min: VectorPoint{X: lowX, Y: lowY}, max: VectorPoint{X: highX, Y: highY}}
	}
	return Bounds{X: float32(box.min.X), Y: float32(box.min.Y),
		Width: float32(box.max.X - box.min.X), Height: float32(box.max.Y - box.min.Y)}
}

func connectorCubicBounds(p0, p1, p2, p3 float64) (float64, float64) {
	low, high := min(p0, p3), max(p0, p3)
	// 计算导数的零点，避免用采样的近似范围保存尺寸。
	a := -p0 + 3*p1 - 3*p2 + p3
	b := 2 * (p0 - 2*p1 + p2)
	c := p1 - p0
	var roots []float64
	if a == 0 {
		if b != 0 {
			roots = []float64{-c / b}
		}
	} else if discriminant := b*b - 4*a*c; discriminant >= 0 {
		q := -0.5 * (b + math.Copysign(math.Sqrt(discriminant), b))
		if q == 0 {
			roots = []float64{-b / (2 * a)}
		} else {
			roots = []float64{q / a, c / q}
		}
	}
	for _, t := range roots {
		if t > 0 && t < 1 {
			u := 1 - t
			at := u*u*u*p0 + 3*u*u*t*p1 + 3*u*t*t*p2 + t*t*t*p3
			low, high = min(low, at), max(high, at)
		}
	}
	return low, high
}

func sameConnectorRoute(a, b connectorRoute) bool {
	return a.tangents == b.tangents && slices.Equal(a.points, b.points)
}
