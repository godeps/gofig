package codec

import (
	"math"
	"slices"
)

// 网格包括端点引出线、两盒中线和目标外侧的候选线。
type connectorGrid struct {
	x, y       []float64
	midX, midY float64
	from, to   VectorPoint
	obstacles  [2]*connectorBox
}

func newConnectorGrid(a, b connectorRouteEnd, sideA, sideB connectorSide) connectorGrid {
	boxA, boxB := connectorBoxFromPoints(a.point), connectorBoxFromPoints(b.point)
	if a.box != nil {
		boxA = *a.box
	}
	if b.box != nil {
		boxB = *b.box
	}
	g := connectorGrid{
		from:      connectorGridStub(a, boxA, boxB, sideA),
		to:        connectorGridStub(b, boxB, boxA, sideB),
		midX:      connectorMidline(boxA.min.X, boxA.max.X, boxB.min.X, boxB.max.X),
		midY:      connectorMidline(boxA.min.Y, boxA.max.Y, boxB.min.Y, boxB.max.Y),
		obstacles: [2]*connectorBox{a.box, b.box},
	}
	g.x, g.y = []float64{g.from.X, g.to.X}, []float64{g.from.Y, g.to.Y}
	for _, box := range g.obstacles {
		if box != nil {
			mid := box.center()
			g.x = append(g.x, box.min.X-connectorStub, box.max.X+connectorStub, mid.X)
			g.y = append(g.y, box.min.Y-connectorStub, box.max.Y+connectorStub, mid.Y)
		}
	}
	if !math.IsNaN(g.midX) {
		g.x = append(g.x, g.midX)
	}
	if !math.IsNaN(g.midY) {
		g.y = append(g.y, g.midY)
	}
	slices.Sort(g.x)
	slices.Sort(g.y)
	g.x, g.y = slices.Compact(g.x), slices.Compact(g.y)
	return g
}

func connectorGridStub(end connectorRouteEnd, box, other connectorBox, side connectorSide) VectorPoint {
	at := end.attachment(side)
	if end.box == nil {
		return at
	}
	var gap float64
	switch side {
	case connectorTop:
		gap = box.min.Y - other.max.Y
	case connectorRight:
		gap = other.min.X - box.max.X
	case connectorBottom:
		gap = other.min.Y - box.max.Y
	case connectorLeft:
		gap = box.min.X - other.max.X
	}
	length := float64(connectorStub)
	if gap > 0 {
		length = min(length, gap/2)
	}
	return connectorAlong(at, connectorOutward[side], length)
}

func connectorMidline(a0, a1, b0, b1 float64) float64 {
	if a1 < b0 {
		return (a1 + b0) / 2
	}
	if b1 < a0 {
		return (b1 + a0) / 2
	}
	return math.NaN()
}

func (g connectorGrid) crossesBox(p, q VectorPoint) bool {
	x0, x1 := min(p.X, q.X), max(p.X, q.X)
	y0, y1 := min(p.Y, q.Y), max(p.Y, q.Y)
	for _, box := range g.obstacles {
		if box != nil && x1 > box.min.X && x0 < box.max.X && y1 > box.min.Y && y0 < box.max.Y {
			return true
		}
	}
	return false
}

type connectorGridPosition struct {
	x, y      int
	direction connectorSide
}

type connectorGridStep struct {
	position  connectorGridPosition
	cost, tie float64
	previous  *connectorGridStep
}

func (a *connectorGridStep) cheaper(b *connectorGridStep) bool {
	return b == nil || a.cost < b.cost-connectorEpsilon ||
		math.Abs(a.cost-b.cost) <= connectorEpsilon && a.tie < b.tie
}

func (g connectorGrid) cheapestWalk(start, arrival connectorSide) *connectorGridStep {
	targetX, targetY := slices.Index(g.x, g.to.X), slices.Index(g.y, g.to.Y)
	var open []*connectorGridStep
	best := make(map[connectorGridPosition]*connectorGridStep)
	offer := func(step *connectorGridStep) {
		if step.cheaper(best[step.position]) {
			best[step.position] = step
			open = append(open, step)
		}
	}
	offer(&connectorGridStep{position: connectorGridPosition{
		x: slices.Index(g.x, g.from.X), y: slices.Index(g.y, g.from.Y), direction: start,
	}})
	var done *connectorGridStep
	for len(open) != 0 {
		cheapest := 0
		for i, step := range open[1:] {
			if step.cheaper(open[cheapest]) {
				cheapest = i + 1
			}
		}
		step := open[cheapest]
		open = slices.Delete(open, cheapest, cheapest+1)
		at := step.position
		if best[at] != step {
			continue
		}
		if done != nil && step.cost > done.cost+connectorEpsilon {
			break
		}
		if at.x == targetX && at.y == targetY {
			finished := *step
			if at.direction != arrival {
				finished.cost++
			}
			if finished.cheaper(done) {
				done = &finished
			}
			continue
		}
		p := VectorPoint{X: g.x[at.x], Y: g.y[at.y]}
		for index, direction := range connectorOutward {
			side := connectorSide(index)
			if side == at.direction.opposite() {
				continue
			}
			x, y := at.x+int(direction.X), at.y+int(direction.Y)
			if x < 0 || y < 0 || x >= len(g.x) || y >= len(g.y) {
				continue
			}
			q := VectorPoint{X: g.x[x], Y: g.y[y]}
			if g.crossesBox(p, q) {
				continue
			}
			length := math.Abs(q.X-p.X) + math.Abs(q.Y-p.Y)
			coordinate, midline := q.X, g.midX
			if side.horizontal() {
				coordinate, midline = q.Y, g.midY
			}
			cost := step.cost + length
			if at.direction != side {
				cost++
			}
			if coordinate != midline {
				cost += 0.01
			}
			offer(&connectorGridStep{
				position: connectorGridPosition{x: x, y: y, direction: side},
				cost:     cost, tie: step.tie - coordinate*length, previous: step,
			})
		}
	}
	return done
}

func routeConnectorElbow(a, b connectorRouteEnd, sideA, sideB connectorSide, gapA, gapB float64) []VectorPoint {
	grid := newConnectorGrid(a, b, sideA, sideB)
	last := grid.cheapestWalk(sideA, sideB.opposite())
	if last == nil {
		return nil
	}
	points := []VectorPoint{connectorAlong(b.attachment(sideB), connectorOutward[sideB], gapB)}
	for step := last; step != nil; step = step.previous {
		points = append(points, VectorPoint{X: grid.x[step.position.x], Y: grid.y[step.position.y]})
	}
	points = append(points, connectorAlong(a.attachment(sideA), connectorOutward[sideA], gapA))
	slices.Reverse(points)
	return simplifyConnectorPoints(points)
}
