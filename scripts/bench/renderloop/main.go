//go:build gofig_native && cgo

// Measure same-session native rendering after a real editable text change.
package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"runtime"
	"sort"
	"time"

	fig "github.com/godeps/gofig"
	"github.com/godeps/gofig/render"
)

func main() {
	if len(os.Args) != 3 && len(os.Args) != 4 {
		panic("fixture and font paths required")
	}
	ctx := context.Background()
	f, e := os.Open(os.Args[1])
	if e != nil {
		panic(e)
	}
	defer f.Close()
	s, e := f.Stat()
	if e != nil {
		panic(e)
	}
	doc, e := fig.Open(ctx, f, s.Size())
	if e != nil {
		panic(e)
	}
	r, e := render.NewRenderer([]string{os.Args[2]})
	if e != nil {
		panic(e)
	}
	defer r.Close()
	id, e := fig.ParseID("1:1")
	if e != nil {
		panic(e)
	}
	text, e := fig.ParseID("1:11")
	if e != nil {
		panic(e)
	}
	layer, ok := doc.Layer(text)
	if !ok || layer.Kind != "TEXT" {
		panic("expected editable text node")
	}
	viewport := fig.Viewport{Bounds: fig.Bounds{Width: 560, Height: 560}, Width: 512, Height: 512}
	method := "same session, text edit + full selected 100-layer frame projection + 512px PNG"
	if len(os.Args) == 4 {
		if os.Args[3] != "local" {
			panic("unknown render scope")
		}
		id = text
		viewport.Bounds = fig.Bounds{X: layer.Transform[2], Y: layer.Transform[5], Width: layer.Width, Height: layer.Height}
		method = "same session, text edit + affected text layer projection + 512px PNG"
	}
	samples := make([]float64, 0, 100)
	hashes := map[string]string{}
	for i := 0; i < 103; i++ {
		label := fmt.Sprintf("Text %d", i%2)
		start := time.Now()
		if e = doc.SetText(ctx, text, label); e != nil {
			panic(e)
		}
		frame, e := doc.PreviewWithRenderer(ctx, id, viewport, r)
		if e != nil {
			panic(e)
		}
		png, e := r.PNG(ctx, frame)
		if e != nil {
			panic(e)
		}
		elapsed := float64(time.Since(start).Nanoseconds()) / 1e6
		sum := sha256.Sum256(png)
		digest := hex.EncodeToString(sum[:])
		if previous, ok := hashes[label]; ok && previous != digest {
			panic("unstable render hash")
		}
		hashes[label] = digest
		if i >= 3 {
			samples = append(samples, elapsed)
		}
	}
	if len(hashes) != 2 || hashes["Text 0"] == hashes["Text 1"] {
		panic("text edit did not change rendered image")
	}
	sorted := append([]float64(nil), samples...)
	sort.Float64s(sorted)
	if e = json.NewEncoder(os.Stdout).Encode(map[string]any{"schemaVersion": 1, "method": method + "; 100 samples, 3 warmups, two alternating image digests verified", "samplesMs": samples, "p50Ms": (sorted[49] + sorted[50]) / 2, "p95Ms": sorted[94], "hashes": hashes}); e != nil {
		panic(e)
	}
	runtime.KeepAlive(doc)
}
