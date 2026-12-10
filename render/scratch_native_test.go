//go:build gofig_native && cgo

package render

import (
	"bytes"
	"reflect"
	"testing"
)

func TestNativeScratchReencodesEveryField(t *testing.T) {
	var scratch nativeScratch
	frames := []Frame{
		{Width: 64, Height: 64, Draws: []Draw{{Op: Rectangle, Width: 20, Height: 30, ARGB: 0xff00ff00, Transform: [6]float32{1, 0, 0, 0, 1, 0}, StrokeWidth: 2, StrokeDashes: []float32{2, 3}, StrokeAlign: "OUTSIDE", IndependentCorners: true, CornerRadii: [4]float32{1, 2, 3, 4}}}},
		{Width: 64, Height: 64, Draws: []Draw{{Op: Text, Width: 40, Height: 20, ARGB: 0xff111111, Transform: [6]float32{1, 0, 0, 0, 1, 0}, Characters: "edited", FontFamily: "DejaVu Sans", FontSize: 16, FontWeight: 400}}},
		{Width: 64, Height: 64, Draws: []Draw{{Op: Ellipse, Width: 10, Height: 10, ARGB: 0xff00ffff, Transform: [6]float32{1, 0, 0, 0, 1, 0}}, {Op: Rectangle, Width: 7, Height: 7, ARGB: 0xffff0000, Transform: [6]float32{1, 0, 12, 0, 1, 0}}}},
	}
	for i := 0; i < 30; i++ {
		f := frames[i%len(frames)]
		got, buf, stops := scratch.encode(f)
		want, wbuf, wstops := encodeFrame(f)
		if !reflect.DeepEqual(got, want) || !bytes.Equal(buf, wbuf) || !reflect.DeepEqual(stops, wstops) {
			t.Fatalf("scratch retained prior draw state at iteration %d", i)
		}
		scratch.trim()
	}
	scratch.buffer = make([]byte, 3<<20)
	scratch.trim()
	if scratch.buffer != nil {
		t.Fatal("oversized scratch retained")
	}
}
func BenchmarkNativeEncodeScratch(b *testing.B) {
	frame := Frame{Width: 512, Height: 512}
	for i := 0; i < 1000; i++ {
		frame.Draws = append(frame.Draws, Draw{Op: Text, Width: 80, Height: 24, ARGB: 0xff111111, Transform: [6]float32{1, 0, float32(i%10) * 10, 0, 1, float32(i/10) * 10}, Characters: "Editable text", FontFamily: "DejaVu Sans", FontSize: 16, FontWeight: 400})
	}
	b.Run("fresh", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			encodeFrame(frame)
		}
	})
	b.Run("reuse", func(b *testing.B) {
		var s nativeScratch
		b.ReportAllocs()
		for b.Loop() {
			s.encode(frame)
			s.trim()
		}
	})
}
