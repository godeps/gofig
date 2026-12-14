//go:build gofig_native && cgo

package render

import (
	"math"
	"testing"
)

func TestPortableFlexYogaAgreement(t *testing.T) {
	ctx := t.Context()
	for _, dir := range []FlexDirection{Row, Column} {
		for _, justify := range []string{"MIN", "CENTER", "MAX", "SPACE_BETWEEN"} {
			for _, align := range []string{"MIN", "CENTER", "MAX"} {
				for _, hug := range [][2]bool{{false, false}, {true, false}, {false, true}, {true, true}} {
					f := FlexFrame{Direction: dir, Width: 180, Height: 90, Gap: 7, Padding: [4]float32{3, 8, 4, 5}, Justify: justify, Align: align, HugWidth: hug[0], HugHeight: hug[1]}
					items := []FlexItem{{Width: 27, Height: 13}, {Width: 45, Height: 21}, {Width: 8, Height: 32}}
					a, ap, err := MeasurePortableFlex(ctx, f, items)
					if err != nil {
						t.Fatal(err)
					}
					b, bp, err := MeasureFlex(ctx, f, items)
					if err != nil {
						t.Fatal(err)
					}
					compare := func(a, b Layout) {
						t.Helper()
						for _, pair := range [][2]float32{{a.X, b.X}, {a.Y, b.Y}, {a.Width, b.Width}, {a.Height, b.Height}} {
							if math.Abs(float64(pair[0]-pair[1])) > .002 {
								t.Fatalf("frame %+v: %+v != %+v", f, a, b)
							}
						}
					}
					compare(a, b)
					for i := range ap {
						compare(ap[i], bp[i])
					}
				}
			}
		}
	}
	f := FlexFrame{Direction: Row, Width: 200, Height: 60, Gap: 10, Padding: [4]float32{5, 10, 5, 10}, Align: "CENTER"}
	items := []FlexItem{{Width: 40, Height: 20}, {Width: 123, Height: 10, Grow: 1, AutoWidth: true}, {Width: 50, Height: 30, Grow: 2, AutoWidth: true, AlignSelf: "STRETCH", Stretch: true}}
	a, ap, err := MeasurePortableFlex(ctx, f, items)
	if err != nil {
		t.Fatal(err)
	}
	b, bp, err := MeasureFlex(ctx, f, items)
	if err != nil {
		t.Fatal(err)
	}
	if a != b {
		t.Fatal(a, b)
	}
	for i := range ap {
		if ap[i] != bp[i] {
			t.Fatalf("grow child %d: %+v != %+v", i, ap[i], bp[i])
		}
	}
}
