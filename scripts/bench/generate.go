// Generate deterministic synthetic FIG fixtures for performance comparisons.
// Compilation and fixture generation are intentionally outside timed tests.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"

	"github.com/godeps/gofig/codec"
)

func main() {
	count := flag.Int("layers", 1000, "number of synthetic editable layers")
	dest := flag.String("output", "", "new FIG path")
	flag.Parse()
	if *count < 1 || *count > 100000 || *dest == "" {
		fmt.Fprintln(os.Stderr, "layers 1..100000 and output required")
		os.Exit(2)
	}
	ctx := context.Background()
	d, e := codec.NewDocument(ctx, "Benchmark")
	if e != nil {
		fail(e)
	}
	page := d.Pages()[0]
	var parent = page
	var target codec.ID
	for i := 0; i < *count; i++ {
		if i%100 == 0 {
			parent, e = d.AddLayer(ctx, codec.LayerSpec{Parent: page, Kind: "FRAME", Name: fmt.Sprintf("Container %d", i/100), Bounds: codec.Bounds{X: float32((i/100)%10) * 600, Y: float32(i/100/10) * 600, Width: 560, Height: 560}})
			if e != nil {
				fail(e)
			}
			if i == 0 {
				target = parent
			}
			continue
		}
		spec := codec.LayerSpec{Parent: parent, Kind: "RECTANGLE", Name: fmt.Sprintf("Node %06d", i), Bounds: codec.Bounds{X: float32(i%10) * 50, Y: float32((i%100)/10) * 50, Width: 40, Height: 40}, Solid: &codec.Color{R: float32(i%5) / 5, G: .4, B: .6, A: 1}}
		if i%10 == 0 {
			spec.Kind = "TEXT"
			spec.Text = fmt.Sprintf("Editable %06d", i)
			spec.FontFamily = "DejaVu Sans"
			spec.FontStyle = "Regular"
			spec.FontSize = 16
		}
		if _, e = d.AddLayer(ctx, spec); e != nil {
			fail(e)
		}
	}
	f, e := os.OpenFile(*dest, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		fail(e)
	}
	e = d.Write(ctx, f)
	closeErr := f.Close()
	if e != nil || closeErr != nil {
		_ = os.Remove(*dest)
		if e != nil {
			fail(e)
		}
		fail(closeErr)
	}
	fmt.Printf("nodes=%d rename_target=%s\n", d.NodeCount(), target.String())
}
func fail(e error) { fmt.Fprintln(os.Stderr, e); os.Exit(1) }
