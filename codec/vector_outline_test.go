package codec

import (
	"bytes"
	"testing"
)

func TestNetworkOutlineRetainsOpenRoundedContour(t *testing.T) {
	node := &VectorNetwork{
		Vertices: []VectorVertex{{VectorPoint: VectorPoint{X: 0, Y: 0}}, {VectorPoint: VectorPoint{X: 10, Y: 0}}, {VectorPoint: VectorPoint{X: 10, Y: 10}}, {VectorPoint: VectorPoint{X: 20, Y: 10}}},
		Segments: []VectorSegment{{Start: 1, End: 0}, {Start: 1, End: 2}, {Start: 3, End: 2}},
	}
	paths, err := node.OutlinePaths(t.Context(), 2)
	if err != nil || len(paths) != 1 {
		t.Fatalf("轮廓 %v, %v", paths, err)
	}
	straight := pathPoints(nil, 1, node.Vertices[0].VectorPoint)
	straight = pathPoints(straight, 2, VectorPoint{X: 8, Y: 0})
	if !bytes.HasPrefix(paths[0].Commands, straight) || paths[0].Commands[len(straight)] != 4 {
		t.Fatalf("圆角路径起点错误: %x", paths[0].Commands)
	}
	open, _ := node.OutlinePaths(t.Context(), 0)
	if bytes.Equal(paths[0].Commands, open[0].Commands) {
		t.Fatal("半径未改变轮廓")
	}
	node.Segments = append(node.Segments, VectorSegment{Start: 2, End: 0})
	node.Regions = []VectorRegion{{WindingRule: "EVENODD", Loops: [][]uint32{{0, 1, 3}}}}
	mixed, err := node.OutlinePaths(t.Context(), 2)
	if err != nil || len(mixed) != 2 || mixed[0].WindingRule != "EVENODD" || len(mixed[1].Commands) != 18 {
		t.Fatalf("独立区域和开放边: %v, %v", mixed, err)
	}
}
