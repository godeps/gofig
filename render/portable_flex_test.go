package render

import (
	"errors"
	"testing"
)

func TestPortableFlexFixedHugAndGrow(t *testing.T) {
	ctx := t.Context()
	frame := FlexFrame{Direction: Row, Width: 200, Height: 60, Gap: 10, Padding: [4]float32{5, 10, 5, 10}, Align: "CENTER"}
	items := []FlexItem{{Width: 40, Height: 20}, {Width: 123, Height: 10, Grow: 1, AutoWidth: true}, {Width: 50, Height: 30, Grow: 2, AutoWidth: true, AlignSelf: "STRETCH", Stretch: true}}
	root, p, err := MeasurePortableFlex(ctx, frame, items)
	if err != nil {
		t.Fatal(err)
	}
	if root.Width != 200 || root.Height != 60 || p[0] != (Layout{X: 10, Y: 20, Width: 40, Height: 20}) || p[1] != (Layout{X: 60, Y: 25, Width: 40, Height: 10}) || p[2] != (Layout{X: 110, Y: 5, Width: 80, Height: 50}) {
		t.Fatal(root, p)
	}
	frame = FlexFrame{Direction: Column, HugWidth: true, HugHeight: true, Gap: 8, Padding: [4]float32{2, 3, 4, 5}, Align: "MAX"}
	root, p, err = MeasurePortableFlex(ctx, frame, []FlexItem{{Width: 20, Height: 10}, {Width: 30, Height: 15}})
	if err != nil || root.Width != 38 || root.Height != 39 || p[0].X != 15 || p[1].Y != 20 {
		t.Fatal(root, p, err)
	}
	frame.Wrap = true
	if _, _, err = MeasurePortableFlex(ctx, frame, nil); !errors.Is(err, ErrPortableFlexUnsupported) {
		t.Fatal("wrap should reject", err)
	}
}
