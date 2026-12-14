package raster

import (
	"testing"

	"github.com/godeps/gofig/render"
)

// A synthetic 1024px canvas containing clipped, translucent cards. Each edit
// changes one leaf inside a group. Both modes encode their actual PNG output.
func benchmarkGroupedUpdate(b *testing.B, incremental bool) {
	r := &Renderer{}
	f := render.Frame{Width: 1024, Height: 1024, BackgroundARGB: 0xffeeeeee}
	for i := 0; i < 64; i++ {
		x, y := float32(i%8*128), float32(i/8*128)
		f.Draws = append(f.Draws, shape(render.BeginClip, x, y, 120, 120, 0), render.Draw{Op: render.BeginOpacityGroup, ARGB: 0xb0000000})
		for j := 0; j < 64; j++ {
			f.Draws = append(f.Draws, shape(render.Rectangle, x+float32(j%8*15), y+float32(j/8*15), 13, 13, 0x88aabbcc))
		}
		f.Draws = append(f.Draws, render.Draw{Op: render.EndGroup}, render.Draw{Op: render.EndGroup})
	}
	s, err := NewTileSession(r, 128)
	if err != nil {
		b.Fatal(err)
	}
	if _, err = s.Render(b.Context(), f); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		f.Draws[3].ARGB = 0xff000000 | uint32(i%65536)
		if incremental {
			u, e := s.Render(b.Context(), f)
			if e != nil || u.Full || len(u.Tiles) != 1 {
				b.Fatal(e, u.Full, len(u.Tiles))
			}
		} else if _, e := r.PNG(b.Context(), f); e != nil {
			b.Fatal(e)
		}
	}
}
func BenchmarkGroupedFullRaster(b *testing.B) { benchmarkGroupedUpdate(b, false) }
func BenchmarkGroupedTileRaster(b *testing.B) { benchmarkGroupedUpdate(b, true) }
