package codec

import (
	"math"
	"testing"
)

func TestSceneAffineTransformEligibility(t *testing.T) {
	original := [6]float32{1, .5, 10, 0, 1, 20}
	for name, n := range map[string]Node{
		"mask":        {Kind: "RECTANGLE", IsMask: true, Transform: original},
		"auto-layout": {Kind: "GROUP", Stack: StackLayout{Direction: "HORIZONTAL"}, Transform: original},
		"frame":       {Kind: "FRAME", Transform: original},
		"singular":    {Kind: "TEXT", Transform: [6]float32{0, 1, 10, 0, 1, 20}},
		"nonfinite":   {Kind: "VECTOR", Transform: [6]float32{1, .5, float32(math.Inf(1)), 0, 1, 20}},
		"rigid":       {Kind: "INSTANCE", Transform: [6]float32{0, -1, 10, 1, 0, 20}},
	} {
		if got, ok := n.SceneAffineTransform(); ok || got != n.Transform {
			t.Errorf("%s: returned %v, %t", name, got, ok)
		}
	}
}
