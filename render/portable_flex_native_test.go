//go:build gofig_native && cgo

package render

import (
	"math"
	"math/rand"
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

func TestPortableWrapYogaAgreement(t *testing.T) {
	for _, dir := range []FlexDirection{Row, Column} {
		for _, rtl := range []bool{false, true} {
			for _, distribute := range []bool{false, true} {
				for _, hugCross := range []bool{false, true} {
					for _, justify := range []string{"MIN", "CENTER", "MAX", "SPACE_BETWEEN"} {
						for _, align := range []string{"MIN", "CENTER", "MAX"} {
							f := FlexFrame{Direction: dir, Width: 120, Height: 110, Gap: 6, CrossGap: 4, Padding: [4]float32{3, 7, 5, 11}, Justify: justify, Align: align, Wrap: true, RTL: rtl, DistributeLines: distribute}
							if dir == Row {
								f.HugHeight = hugCross
							} else {
								f.HugWidth = hugCross
							}
							items := []FlexItem{{Width: 60, Height: 28}, {Width: 45, Height: 35}, {Width: 40, Height: 55}, {Width: 35, Height: 24}, {Width: 15, Height: 17}}
							a, ap, e := MeasurePortableFlex(t.Context(), f, items)
							if e != nil {
								t.Fatal(e)
							}
							b, bp, e := MeasureFlex(t.Context(), f, items)
							if e != nil {
								t.Fatal(e)
							}
							same := func(a, b Layout) bool {
								for _, p := range [][2]float32{{a.X, b.X}, {a.Y, b.Y}, {a.Width, b.Width}, {a.Height, b.Height}} {
									if math.Abs(float64(p[0]-p[1])) > .002 {
										return false
									}
								}
								return true
							}
							if !same(a, b) {
								t.Fatalf("root %+v: %+v vs %+v", f, a, b)
							}
							for i := range ap {
								if !same(ap[i], bp[i]) {
									t.Fatalf("frame %+v, child %d: %+v vs %+v", f, i, ap[i], bp[i])
								}
							}
						}
					}
				}
			}
		}
	}
}

func TestPortableWrapYogaRandom(t *testing.T) {
	rng := rand.New(rand.NewSource(20261214))
	for i := 0; i < 300; i++ {
		dir := Row
		if i%2 == 1 {
			dir = Column
		}
		f := FlexFrame{Direction: dir, Width: float32(60 + rng.Intn(150)), Height: float32(60 + rng.Intn(150)), Gap: float32(rng.Intn(12)), CrossGap: float32(rng.Intn(12)), Padding: [4]float32{3, 7, 5, 11}, Justify: []string{"MIN", "CENTER", "MAX", "SPACE_BETWEEN"}[rng.Intn(4)], Align: []string{"MIN", "CENTER", "MAX"}[rng.Intn(3)], Wrap: true, RTL: i%3 == 0, DistributeLines: i%4 == 0}
		if dir == Row {
			f.HugHeight = i%5 == 0
		} else {
			f.HugWidth = i%5 == 0
		}
		var items []FlexItem
		for range rng.Intn(9) {
			items = append(items, FlexItem{Width: float32(rng.Intn(160)), Height: float32(rng.Intn(120))})
		}
		a, ap, e := MeasurePortableFlex(t.Context(), f, items)
		if e != nil {
			t.Fatal(e)
		}
		b, bp, e := MeasureFlex(t.Context(), f, items)
		if e != nil {
			t.Fatal(e)
		}
		same := func(a, b Layout) bool {
			for _, p := range [][2]float32{{a.X, b.X}, {a.Y, b.Y}, {a.Width, b.Width}, {a.Height, b.Height}} {
				if math.Abs(float64(p[0]-p[1])) > .002 {
					return false
				}
			}
			return true
		}
		if !same(a, b) {
			t.Fatalf("case %d root %+v items %+v: %+v vs %+v", i, f, items, a, b)
		}
		for j := range ap {
			if !same(ap[j], bp[j]) {
				t.Fatalf("case %d frame %+v items %+v child %d: %+v vs %+v", i, f, items, j, ap[j], bp[j])
			}
		}
	}
}
