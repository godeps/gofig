package codec

import "testing"

func TestSaturatedInstanceCornerShape(t *testing.T) {
	with := func(value float32) Node {
		return Node{Kind: "FRAME", Width: 20, Height: 20, IndependentCorners: true,
			CornerRadiiSet: [4]bool{true, true, true, true}, CornerRadii: [4]float32{value, value, value, value}}
	}
	placed, bound := with(832.50006), with(999)
	if !placed.SameCornerShape(bound) || !placed.SameCornerShape(with(10)) || placed.SameCornerShape(with(9)) {
		t.Fatal("20×20 avatar must saturate exactly at radius 10")
	}
	unequal := with(999)
	unequal.CornerRadii[1] = 998
	if placed.SameCornerShape(unequal) {
		t.Fatal("independent radii allocate different proportions on each shared edge")
	}
	placed.Kind, bound.Kind = "VECTOR", "VECTOR"
	if placed.SameCornerShape(bound) {
		t.Fatal("a vector network has independent corner geometry")
	}
}
