// Measure in-process small FIG query/edit and 1024px raster local updates.
// Source bytes, operation policy and sample counts are fixed. This is a
// synthetic latency benchmark, not whole large-FIG performance evidence.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"time"

	fig "github.com/godeps/gofig"
	"github.com/godeps/gofig/render"
	"github.com/godeps/gofig/render/raster"
)

type result struct {
	Samples []int64 `json:"samplesNs"`
	P50Ms   float64 `json:"p50Ms"`
	P95Ms   float64 `json:"p95Ms"`
}

func measure(count, warmup int, action func(int) error) result {
	raw := make([]int64, 0, count)
	for i := 0; i < count+warmup; i++ {
		start := time.Now()
		if err := action(i); err != nil {
			panic(err)
		}
		if i >= warmup {
			raw = append(raw, time.Since(start).Nanoseconds())
		}
	}
	sorted := slices.Clone(raw)
	slices.Sort(sorted)
	p50 := float64(sorted[(count-1)/2])
	if count%2 == 0 {
		p50 = (p50 + float64(sorted[count/2])) / 2
	}
	return result{Samples: raw, P50Ms: p50 / 1e6, P95Ms: float64(sorted[(count*95+99)/100-1]) / 1e6}
}
func main() {
	ctx := context.Background()
	d, err := fig.New(ctx, "Page")
	if err != nil {
		panic(err)
	}
	var last fig.ID
	for i := 0; i < 1000; i++ {
		last, err = d.AddLayer(ctx, fig.LayerSpec{Parent: d.Pages()[0], Kind: "RECTANGLE", Name: fmt.Sprintf("shape-%d", i), Bounds: fig.Bounds{Width: 16, Height: 16}})
		if err != nil {
			panic(err)
		}
	}
	var encoded bytes.Buffer
	if err = d.Write(ctx, &encoded); err != nil {
		panic(err)
	}
	d, err = fig.Open(ctx, bytes.NewReader(encoded.Bytes()), int64(encoded.Len()))
	if err != nil {
		panic(err)
	}
	query := measure(1000, 20, func(_ int) error {
		n, ok := d.Layer(last)
		if !ok || n.Kind != "RECTANGLE" {
			return fmt.Errorf("query mismatch")
		}
		return nil
	})
	edit := measure(200, 20, func(i int) error {
		name := fmt.Sprintf("changed-%d", i)
		if err := d.Edit(func(draft *fig.Document) error { return draft.Rename(ctx, last, name) }); err != nil {
			return err
		}
		n, ok := d.Layer(last)
		if !ok || n.Name != name {
			return fmt.Errorf("edit mismatch")
		}
		return nil
	})
	// This workload is identical in size and tiling policy to the earlier
	// 5000-rectangle benchmark; only one local color changes each time.
	f := render.Frame{Width: 1024, Height: 1024, BackgroundARGB: 0xffffffff}
	for i := 0; i < 5000; i++ {
		f.Draws = append(f.Draws, render.Draw{Op: render.Rectangle, Transform: [6]float32{1, 0, float32(i % 100 * 10), 0, 1, float32(i / 100 * 20)}, Width: 8, Height: 16, ARGB: 0xff445566})
	}
	r := &raster.Renderer{}
	s, err := raster.NewTileSession(r, 128)
	if err != nil {
		panic(err)
	}
	if _, err = s.Render(ctx, f); err != nil {
		panic(err)
	}
	local := measure(100, 10, func(i int) error {
		f.Draws[10].ARGB = 0xff000000 | uint32(i)
		u, err := s.Render(ctx, f)
		if err != nil {
			return err
		}
		if u.Full || len(u.Tiles) != 1 {
			return fmt.Errorf("expected one local replacement tile")
		}
		return nil
	})
	if err = json.NewEncoder(os.Stdout).Encode(map[string]any{"query": query, "edit": edit, "localUpdate": local, "smallLayers": 1000, "localShapes": 5000, "tileSize": 128}); err != nil {
		panic(err)
	}
}
