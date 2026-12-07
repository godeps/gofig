package canvas

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"

	figcodec "github.com/godeps/gofig/codec"
)

type svgPoint = figcodec.VectorPoint

func vectorLayer(spec *figcodec.LayerSpec, props map[string]any) error {
	data, hasData, err := optionalString(props, "d")
	if err != nil {
		return err
	}
	rawPaths, hasPaths := props["paths"]
	if hasData && hasPaths {
		return errors.New("A Vector takes either d or paths.")
	}
	rule, err := designEnum(props, "fillRule", "NONZERO", "EVENODD")
	if err != nil {
		return err
	}
	if rule == "" {
		rule = "NONZERO"
	}
	if !hasData && !hasPaths {
		return nil
	}
	network := new(figcodec.VectorNetwork)
	if hasData {
		if strings.TrimSpace(data) == "" {
			return errors.New("Vector d must contain SVG path commands.")
		}
		fillOpen := hasVisibleDesignPaint(spec.Visual.Fills) && !hasVisibleDesignPaint(spec.Visual.Strokes)
		if err := appendSVGPath(network, data, rule, fillOpen, false); err != nil {
			return fmt.Errorf("Invalid Vector d: %w", err)
		}
	} else {
		paths, ok := rawPaths.([]any)
		if !ok {
			return errors.New("Vector paths must be an array of path objects.")
		}
		for i, entry := range paths {
			path, ok := entry.(map[string]any)
			if !ok || len(path) != 2 {
				return fmt.Errorf("Vector paths[%d] needs data and windingRule.", i)
			}
			data, ok := path["data"].(string)
			rule, hasRule := path["windingRule"].(string)
			if !ok || !hasRule || rule != "NONZERO" && rule != "EVENODD" && rule != "NONE" {
				return fmt.Errorf("Invalid Vector paths[%d] data or windingRule.", i)
			}
			if err := appendSVGPath(network, data, rule, rule != "NONE", true); err != nil {
				return fmt.Errorf("Invalid Vector paths[%d]: %w", i, err)
			}
		}
	}
	spec.Vector = network
	bounds := svgNetworkBounds(network)
	var dx, dy float64
	if _, explicit := props["w"]; !explicit {
		dx = bounds[0]
		spec.Bounds.X += float32(dx)
		spec.Bounds.Width = float32(bounds[2] - dx)
	}
	if _, explicit := props["h"]; !explicit {
		dy = bounds[1]
		spec.Bounds.Y += float32(dy)
		spec.Bounds.Height = float32(bounds[3] - dy)
	}
	for i := range network.Vertices {
		network.Vertices[i].X -= dx
		network.Vertices[i].Y -= dy
	}
	return nil
}

func hasVisibleDesignPaint(paints []figcodec.LayerPaint) bool {
	for _, paint := range paints {
		if paint.Visible {
			return true
		}
	}
	return false
}

type svgPathReader struct {
	input string
	pos   int
}

func (p *svgPathReader) peek() byte {
	if p.pos == len(p.input) {
		return 0
	}
	return p.input[p.pos]
}

func (p *svgPathReader) space() {
	for strings.ContainsRune(" \r\n\t", rune(p.peek())) {
		p.pos++
	}
}

func (p *svgPathReader) number(separated, flag bool) (float64, bool) {
	p.space()
	if separated && p.peek() == ',' {
		p.pos++
		p.space()
	}
	if flag {
		switch p.peek() {
		case '0', '1':
			value := p.peek() - '0'
			p.pos++
			return float64(value), true
		default:
			return 0, false
		}
	}
	start := p.pos
	if p.peek() == '-' || p.peek() == '+' {
		p.pos++
	}
	before := p.digits()
	after := 0
	if p.peek() == '.' {
		p.pos++
		after = p.digits()
	}
	if before+after == 0 {
		return 0, false
	}
	if p.peek() == 'e' || p.peek() == 'E' {
		p.pos++
		if p.peek() == '-' || p.peek() == '+' {
			p.pos++
		}
		if p.digits() == 0 {
			return 0, false
		}
	}
	value, err := strconv.ParseFloat(p.input[start:p.pos], 64)
	return value, err == nil && math.Abs(value) <= 1e9
}

func (p *svgPathReader) digits() int {
	start := p.pos
	for p.peek() >= '0' && p.peek() <= '9' {
		p.pos++
	}
	return p.pos - start
}

type svgSubpath struct {
	edges  []uint32
	closed bool
}

type svgPathBuilder struct {
	network  *figcodec.VectorNetwork
	indices  map[svgPoint]uint32
	subpaths []svgSubpath
	current  svgPoint
	start    svgPoint
	control  svgPoint
	previous byte
}

func appendSVGPath(network *figcodec.VectorNetwork, data, rule string, fillOpen, strict bool) error {
	p := svgPathReader{input: data}
	b := svgPathBuilder{network: network, indices: make(map[svgPoint]uint32)}
	var command byte
	for {
		p.space()
		if p.pos == len(data) {
			break
		}
		next := p.peek()
		explicit := next >= 'A' && next <= 'Z' || next >= 'a' && next <= 'z'
		if explicit {
			command = next
			p.pos++
		}
		upper := command &^ 0x20
		if command == 0 || len(b.subpaths) == 0 && upper != 'M' ||
			strict && (command != upper || !strings.ContainsRune("MLQCZ", rune(upper))) {
			return fmt.Errorf("unexpected path command at byte %d", p.pos+1)
		}
		if upper == 'Z' {
			b.close()
			b.previous, command = 'Z', 0
			continue
		}
		count := svgArity(upper)
		if count == 0 {
			return fmt.Errorf("unknown path command %q", command)
		}
		var args [7]float64
		for i := range count {
			value, ok := p.number(i > 0 || !explicit, upper == 'A' && (i == 3 || i == 4))
			if !ok {
				return fmt.Errorf("invalid %c coordinate at byte %d", command, p.pos+1)
			}
			args[i] = value
		}
		b.draw(upper, upper != command, args)
		b.previous = upper
		if upper == 'M' {
			command = 'L' | command&0x20
		}
		if len(network.Segments) > 20_000 || len(network.Vertices) > 20_000 {
			return errors.New("Vector path complexity limit exceeded")
		}
	}
	if rule != "NONE" {
		region := figcodec.VectorRegion{WindingRule: rule}
		for _, subpath := range b.subpaths {
			if len(subpath.edges) != 0 && (subpath.closed || fillOpen) {
				region.Loops = append(region.Loops, subpath.edges)
			}
		}
		if len(region.Loops) != 0 {
			network.Regions = append(network.Regions, region)
		}
	}
	return nil
}

func svgArity(command byte) int {
	switch command {
	case 'H', 'V':
		return 1
	case 'M', 'L', 'T':
		return 2
	case 'Q', 'S':
		return 4
	case 'C':
		return 6
	case 'A':
		return 7
	}
	return 0
}

func (b *svgPathBuilder) vertex(point svgPoint) uint32 {
	if index, found := b.indices[point]; found {
		return index
	}
	index := uint32(len(b.network.Vertices))
	b.indices[point] = index
	b.network.Vertices = append(b.network.Vertices, figcodec.VectorVertex{VectorPoint: point})
	return index
}

func (b *svgPathBuilder) cubic(c1, c2, end svgPoint) {
	edge := figcodec.VectorSegment{
		Start: b.vertex(b.current), End: b.vertex(end),
		TangentStart: svgSub(c1, b.current), TangentEnd: svgSub(c2, end),
	}
	subpath := &b.subpaths[len(b.subpaths)-1]
	subpath.edges = append(subpath.edges, uint32(len(b.network.Segments)))
	b.network.Segments = append(b.network.Segments, edge)
	b.current = end
}

func (b *svgPathBuilder) line(end svgPoint) { b.cubic(b.current, end, end) }

func (b *svgPathBuilder) close() {
	if b.current != b.start {
		b.line(b.start)
	}
	b.subpaths[len(b.subpaths)-1].closed = true
}

func (b *svgPathBuilder) draw(command byte, relative bool, args [7]float64) {
	origin := svgPoint{}
	if relative {
		origin = b.current
	}
	point := func(i int) svgPoint { return svgPoint{X: origin.X + args[i], Y: origin.Y + args[i+1]} }
	if command != 'M' && b.previous == 'Z' {
		b.start = b.current
		b.subpaths = append(b.subpaths, svgSubpath{})
	}
	switch command {
	case 'M':
		b.current, b.start = point(0), point(0)
		b.vertex(b.current)
		b.subpaths = append(b.subpaths, svgSubpath{})
	case 'L':
		b.line(point(0))
	case 'H':
		b.line(svgPoint{X: origin.X + args[0], Y: b.current.Y})
	case 'V':
		b.line(svgPoint{X: b.current.X, Y: origin.Y + args[0]})
	case 'C':
		b.control = point(2)
		b.cubic(point(0), b.control, point(4))
	case 'S':
		c1 := b.current
		if b.previous == 'C' || b.previous == 'S' {
			c1 = svgLerp(b.control, b.current, 2)
		}
		b.control = point(0)
		b.cubic(c1, b.control, point(2))
	case 'Q', 'T':
		control, end := point(0), point(2)
		if command == 'T' {
			control, end = b.current, point(0)
			if b.previous == 'Q' || b.previous == 'T' {
				control = svgLerp(b.control, b.current, 2)
			}
		}
		b.control = control
		b.cubic(svgLerp(b.current, control, 2.0/3), svgLerp(end, control, 2.0/3), end)
	case 'A':
		b.arc(point(5), math.Abs(args[0]), math.Abs(args[1]), args[2], args[3] == 1, args[4] == 1)
	}
}

func svgSub(a, b svgPoint) svgPoint { return svgPoint{X: a.X - b.X, Y: a.Y - b.Y} }

func svgLerp(a, b svgPoint, t float64) svgPoint {
	return svgPoint{X: a.X + t*(b.X-a.X), Y: a.Y + t*(b.Y-a.Y)}
}

// 按 SVG 的端点参数换算椭圆弧，每个至多四分之一圆的弧段用一条三次贝塞尔保存。
func (b *svgPathBuilder) arc(end svgPoint, rx, ry, angle float64, large, sweep bool) {
	start := b.current
	if start == end {
		return
	}
	if rx == 0 || ry == 0 {
		b.line(end)
		return
	}
	sin, cos := math.Sincos(math.Mod(angle, 360) * math.Pi / 180)
	dx, dy := (start.X-end.X)/2, (start.Y-end.Y)/2
	x, y := (cos*dx+sin*dy)/rx, (-sin*dx+cos*dy)/ry
	norm := math.Hypot(x, y)
	if norm > 1 {
		rx, ry, x, y, norm = rx*norm, ry*norm, x/norm, y/norm, 1
	}
	multiplier := math.Sqrt(max(0, 1-norm*norm))
	if large == sweep {
		multiplier = -multiplier
	}
	cx, cy := multiplier*y/norm, -multiplier*x/norm
	startAngle := math.Atan2(y-cy, x-cx)
	endAngle := math.Atan2(-y-cy, -x-cx)
	delta := endAngle - startAngle
	if !sweep && delta > 0 {
		delta -= 2 * math.Pi
	} else if sweep && delta < 0 {
		delta += 2 * math.Pi
	}
	count := max(1, int(math.Ceil(math.Abs(delta)/(math.Pi/2))))
	step := delta / float64(count)
	centerX := (start.X+end.X)/2 + cos*rx*cx - sin*ry*cy
	centerY := (start.Y+end.Y)/2 + sin*rx*cx + cos*ry*cy
	mapPoint := func(x, y float64) svgPoint {
		return svgPoint{X: centerX + cos*rx*x - sin*ry*y, Y: centerY + sin*rx*x + cos*ry*y}
	}
	handle := 4.0 / 3 * math.Tan(step/4)
	for i := range count {
		s0, c0 := math.Sincos(startAngle + float64(i)*step)
		s1, c1 := math.Sincos(startAngle + float64(i+1)*step)
		last := mapPoint(c1, s1)
		if i == count-1 {
			last = end
		}
		b.cubic(mapPoint(c0-handle*s0, s0+handle*c0), mapPoint(c1+handle*s1, s1-handle*c1), last)
	}
}

// 计算实际曲线的极值，控制柄本身不属于可见边界。
func svgNetworkBounds(network *figcodec.VectorNetwork) [4]float64 {
	if len(network.Vertices) == 0 {
		return [4]float64{}
	}
	bounds := [4]float64{math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)}
	include := func(axis int, value float64) {
		bounds[axis] = min(bounds[axis], value)
		bounds[axis+2] = max(bounds[axis+2], value)
	}
	for _, vertex := range network.Vertices {
		include(0, vertex.X)
		include(1, vertex.Y)
	}
	for _, edge := range network.Segments {
		if edge.TangentStart == (svgPoint{}) && edge.TangentEnd == (svgPoint{}) {
			continue
		}
		start, end := network.Vertices[edge.Start], network.Vertices[edge.End]
		svgCubicExtremes(start.X, start.X+edge.TangentStart.X, end.X+edge.TangentEnd.X, end.X, func(v float64) { include(0, v) })
		svgCubicExtremes(start.Y, start.Y+edge.TangentStart.Y, end.Y+edge.TangentEnd.Y, end.Y, func(v float64) { include(1, v) })
	}
	return bounds
}

func svgCubicExtremes(p0, p1, p2, p3 float64, include func(float64)) {
	a, b, c := -p0+3*p1-3*p2+p3, 2*(p0-2*p1+p2), p1-p0
	at := func(t float64) {
		if t > 0 && t < 1 {
			s := 1 - t
			include(s*s*s*p0 + 3*s*s*t*p1 + 3*s*t*t*p2 + t*t*t*p3)
		}
	}
	if a == 0 {
		if b != 0 {
			at(-c / b)
		}
		return
	}
	if discriminant := b*b - 4*a*c; discriminant >= 0 {
		root := math.Sqrt(discriminant)
		at((-b + root) / (2 * a))
		at((-b - root) / (2 * a))
	}
}
