// FigJam connector caps follow design/packages/scene-graph/src/arrow-caps.ts (MIT).
package preview

import (
	"cmp"
	"context"
	"fmt"
	"math"

	"github.com/godeps/gofig/codec"
	"github.com/godeps/gofig/render"
)

type jamSegment struct{ a, b, c, d jamPoint }

func jamDistance(a, b jamPoint) float32 {
	return float32(math.Hypot(float64(a.x-b.x), float64(a.y-b.y)))
}
func jamMix(a, b jamPoint, t float32) jamPoint { return jamPoint{a.x + (b.x-a.x)*t, a.y + (b.y-a.y)*t} }
func (s jamSegment) point(t float32) jamPoint {
	if s.a == s.b && s.c == s.d {
		return jamMix(s.a, s.d, t)
	}
	ab, bc, cd := jamMix(s.a, s.b, t), jamMix(s.b, s.c, t), jamMix(s.c, s.d, t)
	return jamMix(jamMix(ab, bc, t), jamMix(bc, cd, t), t)
}

func jamSegments(n *codec.VectorNetwork) ([]jamSegment, error) {
	if n == nil || len(n.Segments) > 200_000 {
		return nil, fmt.Errorf("invalid FigJam connector route")
	}
	segments := make([]jamSegment, 0, len(n.Segments))
	for _, s := range n.Segments {
		if int(s.Start) >= len(n.Vertices) || int(s.End) >= len(n.Vertices) {
			return nil, fmt.Errorf("missing connector vertex")
		}
		a, d := n.Vertices[s.Start], n.Vertices[s.End]
		segments = append(segments, jamSegment{jamPoint{float32(a.X), float32(a.Y)}, jamPoint{float32(a.X + s.TangentStart.X), float32(a.Y + s.TangentStart.Y)}, jamPoint{float32(d.X + s.TangentEnd.X), float32(d.Y + s.TangentEnd.Y)}, jamPoint{float32(d.X), float32(d.Y)}})
	}
	return segments, nil
}

func jamLabelPosition(segments []jamSegment, position map[string]any, size codec.Bounds) (jamPoint, int, float32, bool) {
	if len(segments) == 0 {
		return jamPoint{}, 0, 0, false
	}
	if len(position) == 0 {
		longest := 0
		for i := 1; i < len(segments); i++ {
			if jamDistance(segments[i].a, segments[i].d) > jamDistance(segments[longest].a, segments[longest].d)+1e-6 {
				longest = i
			}
		}
		return segments[longest].point(.5), longest, .5, true
	}
	lens := make([]float32, len(segments))
	var total float32
	for i, p := range segments {
		pt := p.a
		for j := 1; j <= 32; j++ {
			next := p.point(float32(j) / 32)
			lens[i] += jamDistance(pt, next)
			pt = next
		}
		total += lens[i]
	}
	offset, _ := position["offset"].(float32)
	if position["section"] == "MIDDLE_TO_START" {
		offset = -offset
	}
	left := max(0, total*(1+offset)/2)
	for i, seg := range segments {
		if left <= lens[i] || i == len(segments)-1 {
			t := float32(0)
			if lens[i] > 0 {
				t = min(1, left/lens[i])
			}
			pt := seg.point(t)
			side := position["offAxisOffset"]
			if side == "ABOVE" || side == "BELOW" {
				a, c := seg.point(max(0, t-.001)), seg.point(min(1, t+.001))
				len := jamDistance(a, c)
				if len > 0 {
					dx, dy := (c.x-a.x)/len, (c.y-a.y)/len
					dist := .7*(float32(math.Abs(float64(dy)))*size.Width+float32(math.Abs(float64(dx)))*size.Height) + 12.3
					if side == "BELOW" {
						dist = -dist
					}
					pt.x += dy * dist
					pt.y -= dx * dist
				}
			}
			return pt, i, t, side != "ABOVE" && side != "BELOW"
		}
		left -= lens[i]
	}
	return jamPoint{}, 0, 0, false
}

// split preserves Bézier control points when the label interrupts a curved route.
func (s jamSegment) split(t float32) (jamSegment, jamSegment) {
	if s.a == s.b && s.c == s.d {
		p := s.point(t)
		return jamSegment{s.a, s.a, p, p}, jamSegment{p, p, s.d, s.d}
	}
	ab, bc, cd := jamMix(s.a, s.b, t), jamMix(s.b, s.c, t), jamMix(s.c, s.d, t)
	e, f := jamMix(ab, bc, t), jamMix(bc, cd, t)
	p := jamMix(e, f, t)
	return jamSegment{s.a, ab, e, p}, jamSegment{p, f, cd, s.d}
}

// A FigJam plate cuts only the selected segment. Other crossing segments and off-axis labels
// retain their original route, as do degenerate lines between touching shapes.
func cutJamLabel(segments []jamSegment, index int, t float32, plate codec.Bounds) []jamSegment {
	if len(segments) == 0 {
		return segments
	}
	s := segments[index]
	if jamDistance(s.a, s.d) <= 1e-6 {
		return segments
	}
	inside := func(p jamPoint) bool {
		return p.x > plate.X && p.x < plate.X+plate.Width && p.y > plate.Y && p.y < plate.Y+plate.Height
	}
	exit := func(end float32) float32 {
		if inside(s.point(end)) {
			return end
		}
		low, high := t, end
		for range 32 {
			m := (low + high) / 2
			if inside(s.point(m)) {
				low = m
			} else {
				high = m
			}
		}
		return high
	}
	lo, hi := exit(0), exit(1)
	cut := make([]jamSegment, 0, len(segments)+1)
	cut = append(cut, segments[:index]...)
	if lo > 1e-6 {
		left, _ := s.split(lo)
		cut = append(cut, left)
	}
	if hi < 1-1e-6 {
		_, right := s.split(hi)
		cut = append(cut, right)
	}
	return append(cut, segments[index+1:]...)
}

// FigJam rounds a corner only between adjacent straight segments. Clamp the tangent
// distance to half the shorter run to preserve short doglegs and the label gap.
func appendJamCorner(path *jamPath, s, next jamSegment, r float32) bool {
	if r <= 0 || s.c != s.d || s.a != s.b || s.d != next.a || next.a != next.b || next.c != next.d {
		return false
	}
	left, right := jamDistance(s.a, s.d), jamDistance(next.a, next.d)
	if left == 0 || right == 0 {
		return false
	}
	a := jamPoint{(s.d.x - s.a.x) / left, (s.d.y - s.a.y) / left}
	b := jamPoint{(next.d.x - next.a.x) / right, (next.d.y - next.a.y) / right}
	turn := math.Acos(max(-1, min(1, float64(a.x)*float64(b.x)+float64(a.y)*float64(b.y))))
	if turn <= 1e-6 || math.Pi-turn < 1e-6 {
		return false
	}
	tan := float32(math.Tan(turn / 2))
	reach := min(r*tan, left/2, right/2)
	handle := float32(4.0/3*math.Tan(turn/4)) * reach / tan
	start, end := jamPoint{s.d.x - a.x*reach, s.d.y - a.y*reach}, jamPoint{s.d.x + b.x*reach, s.d.y + b.y*reach}
	path.line(start.x, start.y)
	path.cubic(start.x+a.x*handle, start.y+a.y*handle, end.x-b.x*handle, end.y-b.y*handle, end.x, end.y)
	return true
}

func connectorHead(kind string, tip, inside jamPoint, weight float32) (shape jamPath, stroke bool, trim jamPoint) {
	trim = tip
	length := jamDistance(tip, inside)
	if length == 0 || weight <= 0 {
		return
	}
	dx, dy := (tip.x-inside.x)/length, (tip.y-inside.y)/length
	at := func(depth, side float32) jamPoint {
		return jamPoint{tip.x + weight*(dx*depth-dy*side), tip.y + weight*(dy*depth+dx*side)}
	}
	poly := func(coords ...jamPoint) jamPath {
		var p jamPath
		p.move(coords[0].x, coords[0].y)
		for _, q := range coords[1:] {
			p.line(q.x, q.y)
		}
		p.close()
		return p
	}
	const half = 5 / float32(1.7320508075688772)
	switch kind {
	case "ARROW_LINES":
		d := float32(4.5 / math.Sqrt2)
		a, b := at(-d, d), at(-d, -d)
		shape.move(a.x, a.y)
		shape.line(tip.x, tip.y)
		shape.line(b.x, b.y)
		stroke = true
	case "ARROW_EQUILATERAL":
		shape = poly(tip, at(-5, -half), at(-5, half))
		trim = at(-min(4.5, length/weight), 0)
	case "TRIANGLE_FILLED":
		shape = poly(at(-5, .5), at(0, half), at(0, -half), at(-5, -.5))
	case "DIAMOND_FILLED":
		shape = poly(at(half, 0), at(0, half), at(-half, 0), at(0, -half))
	case "SQUARE":
		shape = poly(at(.5, .5), at(-.5, .5), at(-.5, -.5), at(.5, -.5))
	case "ROUND", "CIRCLE_FILLED":
		r := weight / 2
		if kind == "CIRCLE_FILLED" {
			r = weight * 8 / 3
		}
		k := r * jamKappa
		x, y := tip.x, tip.y
		shape.move(x+r, y)
		shape.cubic(x+r, y+k, x+k, y+r, x, y+r)
		shape.cubic(x-k, y+r, x-r, y+k, x-r, y)
		shape.cubic(x-r, y-k, x-k, y-r, x, y-r)
		shape.cubic(x+k, y-r, x+r, y-k, x+r, y)
		shape.close()
	}
	return
}

type jamHead struct {
	path   jamPath
	stroke bool
}

func jamNetworkPaths(n codec.Node, segments []jamSegment, start, end string) (jamPath, []jamHead) {
	if len(segments) == 0 {
		return nil, nil
	}
	tangent := func(a, b, c jamPoint) jamPoint {
		if a != b {
			return b
		}
		return c
	}
	var heads []jamHead
	first, last := &segments[0], &segments[len(segments)-1]
	p, s, trim := connectorHead(start, first.a, tangent(first.a, first.b, first.d), n.StrokeWeight)
	if len(p) > 0 {
		heads = append(heads, jamHead{p, s})
	}
	if first.a == first.b {
		first.b = trim
	}
	first.a = trim
	p, s, trim = connectorHead(end, last.d, tangent(last.d, last.c, last.a), n.StrokeWeight)
	if len(p) > 0 {
		heads = append(heads, jamHead{p, s})
	}
	if last.c == last.d {
		last.c = trim
	}
	last.d = trim
	var path jamPath
	var cursor jamPoint
	for i, seg := range segments {
		if i == 0 || cursor != seg.a {
			path.move(seg.a.x, seg.a.y)
		}
		if i+1 < len(segments) && appendJamCorner(&path, seg, segments[i+1], n.Radius) {
			cursor = seg.d
			continue
		}
		if seg.a == seg.b && seg.c == seg.d {
			path.line(seg.d.x, seg.d.y)
		} else {
			path.cubic(seg.b.x, seg.b.y, seg.c.x, seg.c.y, seg.d.x, seg.d.y)
		}
		cursor = seg.d
	}
	return path, heads
}

func (b *frameBuilder) drawJamNetwork(ctx context.Context, n codec.Node, transform [6]float32, segments []jamSegment, sty []codec.Paint, start, end string, shape codec.StrokeShape) error {
	path, heads := jamNetworkPaths(n, segments, start, end)
	if len(path) == 0 {
		return nil
	}
	draw := render.Draw{Op: render.Path, Transform: transform, Width: n.Width, Height: n.Height, Encoded: path}
	n.StrokeAlign = "CENTER"
	if err := b.drawStrokeCenterline(n, draw, sty, shape); err != nil {
		return err
	}
	for _, h := range heads {
		draw.Encoded = h.path
		if h.stroke {
			if err := b.drawStrokeCenterline(n, draw, sty, codec.StrokeShape{Cap: "ROUND"}); err != nil {
				return err
			}
		} else if err := b.drawVectorPaints(ctx, n.ID, draw, sty, []codec.GeometryPath{{Commands: h.path}}, [2]float64{1, 1}); err != nil {
			return err
		}
	}
	return nil
}

type jamConnectorParts struct {
	line, label, plate codec.Node
	plateTransform     [6]float32
	segments           []jamSegment
	stroke             codec.StrokeShape
	outlines           []codec.GeometryPath
	useNetwork         bool
}

func (v *LayoutView) jamConnectorParts(ctx context.Context, n codec.Node, g *codec.GeneratedFrame, editable bool) (jamConnectorParts, error) {
	var p jamConnectorParts
	doc := v.document
	line := g.Slots[0]
	var err error
	p.outlines, err = doc.GeneratedGeometry(ctx, line, true)
	if err != nil {
		return p, err
	}
	p.line, err = doc.GeneratedNode(ctx, n.ID, line, "VECTOR")
	if err != nil {
		return p, err
	}
	if !p.line.HasSize {
		p.line.Width, p.line.Height = n.Width, n.Height
	}
	dashes, _ := line.Authored["dashPattern"].([]any)
	p.stroke.Cap, _ = line.Authored["strokeCap"].(string)
	for _, v := range dashes {
		dash, ok := v.(float32)
		if !ok || math.IsNaN(float64(dash)) || math.IsInf(float64(dash), 0) || dash < 0 {
			return p, fmt.Errorf("invalid FigJam connector dash")
		}
		p.stroke.Dashes = append(p.stroke.Dashes, dash)
	}
	p.useNetwork = len(p.outlines) == 0 || len(dashes) > 0
	var live bool
	if p.useNetwork || editable {
		net, err := doc.GeneratedNetwork(ctx, line, p.line.Width, p.line.Height)
		if err != nil {
			return p, err
		}
		if net == nil {
			var bounds codec.Bounds
			net, bounds, err = doc.LiveConnectorNetwork(ctx, n.ID)
			if err != nil {
				return p, err
			}
			p.line.Transform = [6]float32{1, 0, 0, 0, 1, 0}
			p.line.Width, p.line.Height = bounds.Width, bounds.Height
			live = true
		}
		p.segments, err = jamSegments(net)
		if err != nil {
			return p, err
		}
	}
	p.label, err = doc.GeneratedNode(ctx, n.ID, g.Slots[1], "TEXT")
	if err != nil {
		return p, err
	}
	p.plate, err = doc.GeneratedNode(ctx, n.ID, g.Slots[2], "RECTANGLE")
	if err != nil {
		return p, err
	}
	p.plateTransform = p.plate.Transform
	showLabel := p.label.Visible && p.label.Text != ""
	if (showLabel || editable) && (!p.label.HasSize || !p.plate.HasSize) {
		if g.Slots[1].Authored["textAutoResize"] == nil {
			p.label.TextFormat.AutoResize = "WIDTH_AND_HEIGHT"
		}
		if showLabel && (!p.label.HasSize || p.label.TextFormat.AutoResize == "HEIGHT") {
			p.label, err = v.measureJamLabel(ctx, p.label, g.Slots[1])
			if err != nil {
				return p, err
			}
		} else if !p.label.HasSize {
			p.label.Width, p.label.Height = 100, 24
		}
		p.plate.Width, p.plate.Height = float32(math.Round(float64(p.label.Width)))+17, p.label.Height+17
		p.label.Width = float32(math.Ceil(float64(p.label.Width)))
		position, _ := g.Fields["connectorTextMidpoint"].(map[string]any)
		pt, index, t, onLine := jamLabelPosition(p.segments, position, codec.Bounds{Width: p.plate.Width, Height: p.plate.Height})
		x, y := pt.x-p.plate.Width/2, pt.y-p.plate.Height/2
		p.plateTransform = multiply(p.line.Transform, [6]float32{1, 0, x, 0, 1, y})
		p.label.Transform = [6]float32{1, 0, 8.5, 0, 1, 8.5}
		if live && onLine && showLabel {
			p.segments = cutJamLabel(p.segments, index, t, codec.Bounds{X: x, Y: y, Width: p.plate.Width, Height: p.plate.Height})
		}
	}
	return p, nil
}

func jamConnectorCaps(g *codec.GeneratedFrame) (string, string) {
	start, _ := g.Fields["connectorStartCap"].(string)
	end, _ := g.Fields["connectorEndCap"].(string)
	return cmp.Or(start, "ROUND"), cmp.Or(end, "ARROW_LINES")
}

func (b *frameBuilder) drawJamConnector(ctx context.Context, n codec.Node, transform [6]float32, g *codec.GeneratedFrame, scope *codec.VariableScope) error {
	p, err := b.layout.jamConnectorParts(ctx, n, g, false)
	if err != nil {
		return err
	}
	sty, err := b.jamPaints(ctx, n.ID, g.Slots[0], true, scope)
	if err != nil {
		return err
	}
	pose := multiply(transform, p.line.Transform)
	if p.useNetwork {
		start, end := jamConnectorCaps(g)
		err = b.drawJamNetwork(ctx, p.line, pose, p.segments, sty, start, end, p.stroke)
	} else {
		err = b.drawVectorPaints(ctx, n.ID, render.Draw{Op: render.Path, Transform: pose, Width: p.line.Width, Height: p.line.Height}, sty, p.outlines, [2]float64{1, 1})
	}
	if err != nil || !p.label.Visible || p.label.Text == "" {
		return err
	}
	tx := multiply(transform, p.plateTransform)
	if p.plate.Visible {
		if err := b.drawJamSurface(ctx, p.plate, tx, g.Slots[2], "SQUARE", scope); err != nil {
			return err
		}
	}
	return b.drawJamLabel(ctx, p.label, multiply(tx, p.label.Transform), g.Slots[1], scope)
}
