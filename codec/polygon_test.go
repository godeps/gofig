package codec

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"math"
	"testing"
)

func TestPolygonCommandsMatchSceneGraph(t *testing.T) {
	// 仓库 scene-graph 的 polygonOutline 独立产生整条路径。将每点量化到 1/1024 像素，
	// 保留操作码、次序和所有贝塞尔控制点，排除数学库末位差异。
	for _, test := range []struct {
		node   Node
		digest string
	}{
		{Node{Kind: "REGULAR_POLYGON", Width: 83, Height: 51, PointCount: 7, StarInnerRadius: .38}, "35fa59dcbce9266afd86c26a7e72cab0b7c407be42c1e3f149d52f740c39a83d"},
		{Node{Kind: "STAR", Width: 80, Height: 57, PointCount: 5, StarInnerRadius: .375, Radius: 5, CornerSmoothing: .625}, "b287323815d022e4f7e5cb39958caf2428f892c02c32e05ef5c1fa8266f5f62a"},
		{Node{Kind: "REGULAR_POLYGON", Width: 16, Height: 73, PointCount: 3, StarInnerRadius: .38, Radius: 20, CornerSmoothing: 1}, "485f58296325aacb17b066195753e0b59cf6bfffd5f9bf385c0e699b9097492e"},
	} {
		path, err := test.node.PolygonOutline()
		if err != nil {
			t.Fatal(err)
		}
		stream := path.Commands
		var quantized []byte
		for len(stream) > 0 {
			op := stream[0]
			stream = stream[1:]
			quantized = append(quantized, op)
			for range [...]int{0, 2, 2, 4, 6}[op] {
				value := math.Float32frombits(binary.LittleEndian.Uint32(stream))
				stream = stream[4:]
				quantized = binary.LittleEndian.AppendUint32(quantized, uint32(int32(math.Floor(float64(value)*1024+.5))))
			}
		}
		if got := fmt.Sprintf("%x", sha256.Sum256(quantized)); got != test.digest {
			t.Errorf("%s 的 %d 角轮廓和 TS 不同: %s", test.node.Kind, test.node.PointCount, got)
		}
	}
}
