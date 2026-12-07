package canvas

import (
	"encoding/binary"
	"errors"
	"math"
	"slices"

	figcodec "github.com/godeps/gofig/codec"
)

// 路径属性采用 OpenPencil 的 vectorNetworkPaths 格式，保留每个区域的绕行规则，
// 并把剩余边作为开放子路径输出。格式来源见 design/packages/scene-graph/src/vector-network.ts。
// Copyright (c) 2026 Danila Poyarkov and OpenPencil contributors，MIT 见 design/LICENSE。
// 本仓导入的上游版本为 05bd7c6b0329ffaca387240ba9a82dbdc26bdf0a。
func (e *nativeJSXExport) geometry(node, source figcodec.Node, placed *nativeJSXOccurrence) error {
	out := &e.out
	switch node.Kind {
	case "ELLIPSE":
		if arc := node.Arc; arc != nil {
			out.write(" startAngle={")
			out.number(nativeJSXDegrees(arc.Start), 64)
			out.write("} endAngle={")
			out.number(nativeJSXDegrees(arc.End), 64)
			out.write("}")
			out.numAttr("innerRadius", arc.Inner)
		}
	case "STAR", "REGULAR_POLYGON":
		if node.IndependentCorners || node.PointCount < 3 || node.PointCount > 60 {
			return errors.New("JSX export cannot represent this polygon's corners or point count.")
		}
		out.numAttr("points", float32(node.PointCount))
		if node.Kind == "STAR" {
			out.numAttr("innerRadius", node.StarInnerRadius)
		}
	case "LINE":
		network, err := e.session.doc.VectorNetwork(e.session.ctx, node.ID)
		if err != nil {
			return err
		}
		if network != nil && len(network.Segments) != 0 {
			style, err := e.strokeStyle(source, placed)
			if err != nil {
				return err
			}
			if !isNativeJSXFittedLine(source, network, style) {
				return errors.New("JSX export cannot represent a line with custom vector geometry as a Line.")
			}
		}
	case "VECTOR":
		return e.vectorPaths(node, source, placed)
	}
	return out.err
}

// 旧稿也会将常规线段的描边中心线保存为网络。保留 Line 语义前先确认这条网络
// 与按尺寸、宽度和端点重建的中心线相同。
func isNativeJSXFittedLine(node figcodec.Node, network *figcodec.VectorNetwork, style nativeJSXStrokeStyle) bool {
	if !network.IsStraightSegment() || network.HasActiveStrokeStyles() || len(style.dash) != 0 {
		return false
	}
	width, height := float64(node.Width), float64(node.Height)
	length := math.Hypot(width, height)
	if length == 0 {
		return false
	}
	half := float64(node.StrokeWeight) / 2
	x, y := width/length, height/length
	inset := 0.0
	if style.cap != "" && style.cap != "none" && style.cap != "arrow_equilateral" {
		inset = min(half, length/2)
	}
	start := figcodec.VectorPoint{X: x*inset + y*half, Y: y*inset - x*half}
	end := figcodec.VectorPoint{X: width - x*inset + y*half, Y: height - y*inset - x*half}
	edge := network.Segments[0]
	matches := func(index uint32, expected figcodec.VectorPoint) bool {
		v := network.Vertices[index]
		return v.StrokeCap == "" && v.StrokeJoin == "" && v.CornerRadius == nil &&
			float32(v.X) == float32(expected.X) && float32(v.Y) == float32(expected.Y)
	}
	return matches(edge.Start, start) && matches(edge.End, end)
}

func (e *nativeJSXExport) vectorPaths(node, source figcodec.Node, placed *nativeJSXOccurrence) error {
	s := e.session
	if source.Text != "" || source.FontFamily != "" {
		return errors.New("JSX export cannot represent text on a vector path.")
	}
	network, err := s.doc.VectorNetwork(s.ctx, node.ID)
	if err != nil {
		return err
	}
	saved, err := s.doc.Geometry(s.ctx, node.ID, false)
	if err != nil {
		return err
	}
	scale := figcodec.GeometryScale([2]float32{source.Width, source.Height}, [2]float32{node.Width, node.Height})
	if placed != nil && placed.layer.FillOutline.Paths != nil {
		// 路径覆盖的可见轮廓优先于主组件的可编辑路径。
		saved, scale = placed.layer.FillOutline.Paths, placed.layer.FillOutline.Scale
		network = nil
	}
	for _, path := range saved {
		if path.Style != 0 {
			e.warn("JSX paths use the layer fill instead of individual vector region paints.")
		}
	}
	out := &e.out
	if network == nil || len(network.Segments) == 0 {
		if len(saved) == 0 {
			return errors.New("JSX export found no editable vector geometry.")
		}
		out.write(" paths={[")
		for i, path := range saved {
			if err := e.encodedVectorPath(path, scale, i > 0); err != nil {
				return err
			}
		}
		out.write("]}")
		return out.err
	}

	// vectorNetworkPaths emits centerline coordinates and winding rules. It
	// preserves uniform rounding through the node props, never per-vertex props.
	for _, v := range network.Vertices {
		if r := v.CornerRadius; r != nil && !(*r >= 0 && *r <= 1e7) {
			return errors.New("JSX export found an invalid vector vertex radius.")
		}
	}
	if network.HasActiveStrokeStyles() || slices.ContainsFunc(network.Vertices, func(v figcodec.VectorVertex) bool {
		return v.CornerRadius != nil && *v.CornerRadius != 0 || v.StrokeCap != "" && v.StrokeCap != "NONE" || v.StrokeJoin != "" && v.StrokeJoin != "MITER"
	}) {
		e.warn("JSX paths omit vertex-specific rounding, caps, joins and stroke paints.")
	}

	out.write(" paths={[")
	used := make([]bool, len(network.Segments))
	count := 0
	var hasOpenRegion bool
	for _, region := range network.Regions {
		if region.Paints != nil || region.FillStyle != nil {
			e.warn("JSX paths use the layer fill instead of individual vector region paints.")
		}
		started := false
		for _, loop := range region.Loops {
			if len(loop) == 0 {
				continue
			}
			start := firstVectorVertex(network, loop)
			closed, err := e.closedVectorLoop(network, start, loop)
			if err != nil {
				return err
			}
			if !closed {
				hasOpenRegion = true
				continue
			}
			if !started {
				if err := e.openVectorPath(region.WindingRule, count > 0); err != nil {
					return err
				}
				started = true
			}
			if err := e.traceVectorPath(network, scale, start, loop); err != nil {
				return err
			}
			for _, index := range loop {
				used[index] = true
			}
		}
		if started {
			out.write(`"}`)
			count++
		}
	}
	if hasOpenRegion {
		paints, err := e.resolvedPaints(node.ID, false, placed)
		if err != nil {
			return err
		}
		if slices.ContainsFunc(paints, func(paint figcodec.Paint) bool { return paint.Visible && paint.Opacity > 0 }) {
			return errors.New("JSX export cannot represent an open vector region with a fill.")
		}
	}

	// 用邻接表沿一条连续边链前进，保留开放描边的端点、连接及虚线相位。
	adjacent := make([][]uint32, len(network.Vertices))
	for i, edge := range network.Segments {
		if !used[i] {
			adjacent[edge.Start] = append(adjacent[edge.Start], uint32(i))
			adjacent[edge.End] = append(adjacent[edge.End], uint32(i))
		}
	}
	open := false
	line := make([]uint32, 0)
	for i, edge := range network.Segments {
		if used[i] {
			continue
		}
		if !open {
			if err := e.openVectorPath("NONE", count > 0); err != nil {
				return err
			}
			open = true
		}
		line = line[:0]
		used[i] = true
		start := edge.Start
		for {
			next, ok := nextJSXEdge(adjacent, used, start)
			if !ok {
				break
			}
			line = append(line, next)
			used[next] = true
			start = otherJSXVertex(network.Segments[next], start)
		}
		slices.Reverse(line)
		line = append(line, uint32(i))
		for vertex := edge.End; ; {
			next, ok := nextJSXEdge(adjacent, used, vertex)
			if !ok {
				break
			}
			line = append(line, next)
			used[next] = true
			vertex = otherJSXVertex(network.Segments[next], vertex)
		}
		if err := e.traceVectorPath(network, scale, start, line); err != nil {
			return err
		}
	}
	if open {
		out.write(`"}`)
	}
	out.write("]}")
	return out.err
}

func (e *nativeJSXExport) openVectorPath(winding string, comma bool) error {
	switch winding {
	case "NONZERO", "EVENODD", "NONE":
	default:
		return errors.New("JSX export cannot represent this vector winding rule.")
	}
	if comma {
		e.out.write(",")
	}
	e.out.write(`{windingRule:"` + winding + `",data:"`)
	return nil
}

func firstVectorVertex(network *figcodec.VectorNetwork, loop []uint32) uint32 {
	edge := network.Segments[loop[0]]
	if len(loop) > 1 {
		next := network.Segments[loop[1]]
		if edge.End != next.Start && edge.End != next.End {
			return edge.End
		}
	}
	return edge.Start
}

func nextJSXEdge(adjacent [][]uint32, used []bool, vertex uint32) (uint32, bool) {
	edges := adjacent[vertex]
	for len(edges) > 0 {
		edge := edges[0]
		edges = edges[1:]
		adjacent[vertex] = edges
		if !used[edge] {
			return edge, true
		}
	}
	return 0, false
}

func otherJSXVertex(edge figcodec.VectorSegment, vertex uint32) uint32 {
	if edge.Start == vertex {
		return edge.End
	}
	return edge.Start
}

func (e *nativeJSXExport) closedVectorLoop(network *figcodec.VectorNetwork, start uint32, loop []uint32) (bool, error) {
	current := start
	for i, index := range loop {
		if i%1024 == 0 {
			if err := e.session.ctx.Err(); err != nil {
				return false, err
			}
		}
		edge := network.Segments[index]
		if current != edge.Start && current != edge.End {
			return false, errors.New("JSX export found a disconnected vector loop.")
		}
		current = otherJSXVertex(edge, current)
	}
	return current == start, nil
}

func (e *nativeJSXExport) traceVectorPath(network *figcodec.VectorNetwork, scale [2]float64, start uint32, indices []uint32) error {
	out := &e.out
	out.vectorPoint("M", network.Vertices[start].VectorPoint, scale)
	current := start
	for i, index := range indices {
		if i%1024 == 0 {
			if err := e.session.ctx.Err(); err != nil {
				return err
			}
		}
		edge := network.Segments[index]
		if current != edge.Start {
			if current != edge.End {
				return errors.New("JSX export found a disconnected vector loop.")
			}
			edge.Start, edge.End = edge.End, edge.Start
			edge.TangentStart, edge.TangentEnd = edge.TangentEnd, edge.TangentStart
		}
		from, to := network.Vertices[current].VectorPoint, network.Vertices[edge.End].VectorPoint
		if edge.TangentStart == (figcodec.VectorPoint{}) && edge.TangentEnd == (figcodec.VectorPoint{}) {
			out.vectorPoint("L", to, scale)
		} else {
			out.vectorPoint("C", figcodec.VectorPoint{X: from.X + edge.TangentStart.X, Y: from.Y + edge.TangentStart.Y}, scale)
			out.vectorPoint(" ", figcodec.VectorPoint{X: to.X + edge.TangentEnd.X, Y: to.Y + edge.TangentEnd.Y}, scale)
			out.vectorPoint(" ", to, scale)
		}
		current = edge.End
	}
	if current == start {
		out.write("Z")
	}
	return out.err
}

func (w *nativeJSXWriter) vectorPoint(command string, point figcodec.VectorPoint, scale [2]float64) {
	w.write(command)
	w.number(point.X*scale[0], 64)
	w.write(" ")
	w.number(point.Y*scale[1], 64)
}

func (e *nativeJSXExport) encodedVectorPath(path figcodec.GeometryPath, scale [2]float64, comma bool) error {
	if err := e.openVectorPath(path.WindingRule, comma); err != nil {
		return err
	}
	out := &e.out
	for commands, count := path.Commands, 0; len(commands) != 0; count++ {
		if count%1024 == 0 {
			if err := e.session.ctx.Err(); err != nil {
				return err
			}
		}
		var op string
		var points int
		switch commands[0] {
		case 0:
			op = "Z"
		case 1:
			op, points = "M", 1
		case 2:
			op, points = "L", 1
		case 3:
			op, points = "Q", 2
		case 4:
			op, points = "C", 3
		default:
			return errors.New("JSX export found an invalid vector command.")
		}
		commands = commands[1:]
		if len(commands) < points*8 {
			return errors.New("JSX export found an incomplete vector command.")
		}
		if points == 0 {
			out.write(op)
		}
		for range points {
			point := figcodec.VectorPoint{
				X: float64(math.Float32frombits(binary.LittleEndian.Uint32(commands))),
				Y: float64(math.Float32frombits(binary.LittleEndian.Uint32(commands[4:]))),
			}
			out.vectorPoint(op, point, scale)
			op = " "
			commands = commands[8:]
		}
	}
	out.write(`"}`)
	return out.err
}

func nativeJSXDegrees(radians float32) float64 {
	return float64(radians) * (180 / math.Pi)
}
