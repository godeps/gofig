package fontfallback

import (
	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"
	"math"
	"path/filepath"
	"testing"
)

func TestOutlineAdvanceMatchesMeasurement(t *testing.T) {
	p, err := filepath.Abs("../../testdata/fonts/InterVariable.ttf")
	if err != nil {
		t.Fatal(err)
	}
	c, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	text := "AV vector"
	want, err := c.MeasureLine(text, 24, "Inter")
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	got, err := c.WalkLineOutlines(t.Context(), text, fixed.P(10, 30), 24, "Inter", func(_ fixed.Point26_6, s sfnt.Segments) error { count += len(s); return nil })
	if err != nil || math.Abs(got-want) > 1.0/64 || count < 10 {
		t.Fatal(got, want, count, err)
	}
}
