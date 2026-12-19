package render

import "testing"

func TestReviewSamplingWithinSurfaceAndLayerBudgets(t *testing.T) {
	ctx := t.Context()
	for _, tc := range []struct {
		name                                  string
		width, height, groups, review, normal int
	}{
		{"small", 720, 440, 0, 2, 1},
		{"large page", 3000, 3000, 0, 1, 1},
		{"review-only natural size", 5000, 1600, 0, 1, 0},
		{"too many output pixels", 8000, 4001, 0, 0, 0},
		{"too wide", 8193, 1, 0, 0, 0},
		{"downsample would exhaust layers", 2000, 2000, 3, 1, 1},
		{"native-size layers exceed budget", 2000, 2000, 9, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			frame := Frame{Width: tc.width, Height: tc.height}
			for range tc.groups {
				frame.Draws = append(frame.Draws, Draw{Op: BeginOpacityGroup, ARGB: 0x80000000})
			}
			for range tc.groups {
				frame.Draws = append(frame.Draws, Draw{Op: EndGroup})
			}
			for _, review := range []bool{false, true} {
				want := tc.normal
				if review {
					want = tc.review
				}
				got, err := frame.rasterSampling(ctx, review)
				if got != want || (err != nil) != (want == 0) {
					t.Fatalf("review=%v: sampling %d, err %v, wanted %d", review, got, err, want)
				}
			}
		})
	}
}

func TestForegroundPrecisionBudget(t *testing.T) {
	f := Frame{Width: 88, Height: 58, Draws: []Draw{{Op: BeginEffectGroup, Transform: [6]float32{1, 0, 0, 0, 1, 0}, Effect: &Effect{Mode: EffectBlur, Sigma: 2.58}}, {Op: EndGroup}}}
	var precise bool
	if _, e := f.rasterPlan(t.Context(), false, &precise); e != nil || !precise {
		t.Fatal(precise, e)
	}
	f.Width, f.Height = 4096, 4096
	if _, e := f.rasterPlan(t.Context(), false, &precise); e != nil || precise {
		t.Fatal(precise, e)
	}
	f.Width, f.Height = 88, 58
	f.Draws = nil
	if _, e := f.rasterPlan(t.Context(), false, &precise); e != nil || precise {
		t.Fatal(precise, e)
	}
}
