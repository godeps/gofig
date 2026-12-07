package codec

import "testing"

func TestRectangleVectorUsesOnlyItsAuthoredPerVertexRadii(t *testing.T) {
	n := Node{Width: 100, Height: 60, IndependentCorners: true, CornerRadii: [4]float32{1, 2, 3, 4}, CornerRadiiSet: [4]bool{true, true, true, true}}
	net := VectorNetwork{Regions: []VectorRegion{{Loops: [][]uint32{{0, 1, 2, 3}}}}}
	for i, p := range [4]VectorPoint{{}, {X: 100}, {X: 100, Y: 60}, {Y: 60}} {
		net.Vertices = append(net.Vertices, VectorVertex{VectorPoint: p, CornerRadius: new(n.CornerRadii[i])})
		net.Segments = append(net.Segments, VectorSegment{Start: uint32(i), End: uint32((i + 1) % 4)})
	}
	if !net.savedRectangleRadii(n, n) {
		t.Fatal("four matching corner records rejected")
	}
	edit := n
	edit.CornerRadii[0] = 3
	if net.savedRectangleRadii(n, edit) {
		t.Fatal("a changed radius reused an old outline")
	}
	net.Vertices[0].CornerRadius = nil
	if net.savedRectangleRadii(n, n) {
		t.Fatal("missing vertex radius was treated as an authored corner")
	}
	net.Vertices[0].CornerRadius = new(n.CornerRadii[0])
	net.Segments[0].End = 2
	if net.savedRectangleRadii(n, n) {
		t.Fatal("diagonal was mistaken for an edge")
	}
}
