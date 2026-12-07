package render

import (
	"math"
	"slices"
	"testing"
)

func TestNoiseSamplingBudget(t *testing.T) {
	noise := Draw{Op: Noise, Width: 10000, Height: 10000, Noise: &NoiseParameters{Color: [4]float32{0, 0, 0, 1}, Density: .3, Size: .5}}
	if n := noise.noiseSamples(); n < 11000 || n > 12500 {
		t.Fatalf("10k square did not select an area-bounded grid: %d samples", n)
	}
	f := Frame{Width: 32, Height: 32, Draws: []Draw{noise}}
	if err := f.validate(t.Context()); err != nil {
		t.Fatal(err)
	}
	f.Draws = slices.Repeat(f.Draws, 400)
	if err := f.validate(t.Context()); err == nil {
		t.Fatal("excessive cumulative native sampling was allowed")
	}
	noise.Width, noise.Height = 10000000, 1
	if validDraw(noise) {
		t.Fatal("pathological per-node sampling was accepted")
	}
	noise.Width, noise.Height = 32, 32
	noise.Noise.Size = float32(math.NaN())
	if validDraw(noise) {
		t.Fatal("nonfinite noise grid was accepted")
	}
}
