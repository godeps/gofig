// Measure compact overlay reclamation in a dedicated benchmark process.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	fig "github.com/godeps/gofig"
	"os"
	"runtime"
	"strconv"
	"time"
)

func main() {
	if len(os.Args) != 3 {
		panic("usage: recompact FIG EDIT_COUNT")
	}
	count, e := strconv.Atoi(os.Args[2])
	if e != nil || count < 1 || count > 100000 {
		panic("invalid edit count")
	}
	f, e := os.Open(os.Args[1])
	if e != nil {
		panic(e)
	}
	defer f.Close()
	st, e := f.Stat()
	if e != nil {
		panic(e)
	}
	ctx := context.Background()
	doc, e := fig.OpenCompact(ctx, f, st.Size())
	if e != nil {
		panic(e)
	}
	ids := doc.Nodes()
	if len(ids) < count+2 {
		panic("fixture has too few nodes")
	}
	for i, id := range ids[2 : count+2] {
		if e := doc.Rename(ctx, id, fmt.Sprintf("Benchmark edited %d", i)); e != nil {
			panic(e)
		}
	}
	before := doc.CompactStats()
	// Explicit GC is only for comparable retained-heap measurement in this
	// isolated executable. Recompact itself does not trigger GC.
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	beforeHeap := m.HeapAlloc
	start := time.Now()
	changed, e := doc.Recompact(ctx)
	if e != nil || !changed {
		panic("recompact failed")
	}
	elapsed := time.Since(start)
	runtime.GC()
	runtime.ReadMemStats(&m)
	afterHeap := m.HeapAlloc
	after := doc.CompactStats()
	for i, id := range ids[2 : count+2] {
		n, ok := doc.Layer(id)
		if !ok || n.Name != fmt.Sprintf("Benchmark edited %d", i) {
			panic("edited record differs")
		}
	}
	if e = json.NewEncoder(os.Stdout).Encode(map[string]any{"fixtureBytes": st.Size(), "edits": count, "before": before, "after": after, "beforeHeapBytes": beforeHeap, "afterHeapBytes": afterHeap, "recompactMs": float64(elapsed.Nanoseconds()) / 1e6}); e != nil {
		panic(e)
	}
	runtime.KeepAlive(doc)
}
