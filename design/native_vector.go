package design

import (
	"context"
	"errors"
	"math"

	"github.com/godeps/gofig/codec"
)

const VectorExtension = "gofig.vector/v1"

type VectorPoint struct {
	X float32 `json:"x"`
	Y float32 `json:"y"`
}
type VectorEdge struct {
	Start        uint32      `json:"start"`
	End          uint32      `json:"end"`
	TangentStart VectorPoint `json:"tangentStart"`
	TangentEnd   VectorPoint `json:"tangentEnd"`
}

// Vector retains an editable closed-region network in a reference
// rectangle. Changing the node dimensions scales its points and handles.
// Open edges, region style overrides and vertex corner overrides are not
// represented. A region may contain several closed loops.
type Vector struct {
	Width    float32       `json:"width"`
	Height   float32       `json:"height"`
	Vertices []VectorPoint `json:"vertices"`
	Edges    []VectorEdge  `json:"edges"`
	Loops    [][]uint32    `json:"loops"`
	Winding  string        `json:"winding"`
}

func checkVector(n Node, v Vector) error {
	if n.Type != "VECTOR" || n.Image != "" || !layoutLength(v.Width) || !layoutLength(v.Height) || v.Width == 0 || v.Height == 0 ||
		!layoutLength(n.Width) || !layoutLength(n.Height) || n.Width == 0 || n.Height == 0 ||
		len(v.Vertices) < 3 || len(v.Vertices) > 2048 || len(v.Edges) < 3 || len(v.Edges) > 2048 || len(v.Loops) == 0 || len(v.Loops) > 64 {
		return errors.New("invalid native closed vector dimensions or counts")
	}
	if v.Winding != "NONZERO" && v.Winding != "EVENODD" {
		return errors.New("invalid vector winding rule")
	}
	point := func(p VectorPoint) bool {
		return finite(p.X) && finite(p.Y) && math.Abs(float64(p.X)) <= 1e7 && math.Abs(float64(p.Y)) <= 1e7
	}
	usedVertices := make([]bool, len(v.Vertices))
	for _, p := range v.Vertices {
		if !point(p) {
			return errors.New("invalid vector point")
		}
	}
	for _, e := range v.Edges {
		if int(e.Start) >= len(v.Vertices) || int(e.End) >= len(v.Vertices) || e.Start == e.End || !point(e.TangentStart) || !point(e.TangentEnd) {
			return errors.New("invalid vector edge")
		}
		usedVertices[e.Start], usedVertices[e.End] = true, true
	}
	for _, used := range usedVertices {
		if !used {
			return errors.New("unreferenced vector vertex")
		}
	}
	usedEdges := make([]bool, len(v.Edges))
	for _, loop := range v.Loops {
		if len(loop) < 3 || len(loop) > len(v.Edges) {
			return errors.New("invalid vector loop")
		}
		for _, i := range loop {
			if int(i) >= len(v.Edges) || usedEdges[i] {
				return errors.New("invalid or repeated vector edge reference")
			}
			usedEdges[i] = true
		}
		first, second := v.Edges[loop[0]], v.Edges[loop[1]]
		start := first.Start
		if first.End != second.Start && first.End != second.End {
			start = first.End
		}
		at := start
		for _, i := range loop {
			e := v.Edges[i]
			switch at {
			case e.Start:
				at = e.End
			case e.End:
				at = e.Start
			default:
				return errors.New("disconnected vector loop")
			}
		}
		if at != start {
			return errors.New("open vector loop")
		}
	}
	for _, used := range usedEdges {
		if !used {
			return errors.New("unfilled vector edge")
		}
	}
	// Validate scaled vertices and both control points, not only the
	// stored reference values.
	sx, sy := float64(n.Width)/float64(v.Width), float64(n.Height)/float64(v.Height)
	scaled := func(x, y float64) bool { return math.Abs(x*sx) <= 1e7 && math.Abs(y*sy) <= 1e7 }
	for _, e := range v.Edges {
		a, b := v.Vertices[e.Start], v.Vertices[e.End]
		if !scaled(float64(a.X), float64(a.Y)) || !scaled(float64(b.X), float64(b.Y)) ||
			!scaled(float64(a.X)+float64(e.TangentStart.X), float64(a.Y)+float64(e.TangentStart.Y)) ||
			!scaled(float64(b.X)+float64(e.TangentEnd.X), float64(b.Y)+float64(e.TangentEnd.Y)) {
			return errors.New("scaled vector exceeds geometry budget")
		}
	}
	return nil
}
func (n Node) Vector() (Vector, error) {
	v, e := decodeResource[Vector](n, VectorExtension, 1<<20)
	if e == nil {
		e = checkVector(n, v)
	}
	return v, e
}
func (n *Node) SetVector(v Vector) error {
	if n == nil {
		return errors.New("node required")
	}
	if e := checkVector(*n, v); e != nil {
		return e
	}
	return setResource(n, VectorExtension, v, false, 1<<20)
}
func (d *Document) SetVector(ctx context.Context, id string, v Vector) error {
	return d.editResource(ctx, id, func(n *Node) error { return n.SetVector(v) })
}

// CodecNetwork returns the scaled literal network used by the independent
// scene and FIG authoring adapter. Round to the FIG float32 wire precision
// before computing its derived paths.
func (v Vector) CodecNetwork(width, height float32) *codec.VectorNetwork {
	sx, sy := float64(width)/float64(v.Width), float64(height)/float64(v.Height)
	point := func(p VectorPoint) codec.VectorPoint {
		return codec.VectorPoint{X: float64(float32(float64(p.X) * sx)), Y: float64(float32(float64(p.Y) * sy))}
	}
	out := &codec.VectorNetwork{}
	for _, p := range v.Vertices {
		out.Vertices = append(out.Vertices, codec.VectorVertex{VectorPoint: point(p), HandleMirroring: "NONE"})
	}
	for _, e := range v.Edges {
		out.Segments = append(out.Segments, codec.VectorSegment{Start: e.Start, End: e.End, TangentStart: point(e.TangentStart), TangentEnd: point(e.TangentEnd)})
	}
	region := codec.VectorRegion{WindingRule: v.Winding}
	for _, loop := range v.Loops {
		region.Loops = append(region.Loops, append([]uint32(nil), loop...))
	}
	out.Regions = []codec.VectorRegion{region}
	return out
}
