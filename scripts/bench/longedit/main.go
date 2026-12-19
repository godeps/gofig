package main

import (
	"context"
	"encoding/json"
	"fmt"
	fig "github.com/godeps/gofig"
	"os"
	"runtime"
	"time"
)

func main() {
	if len(os.Args) != 2 {
		panic("usage: longedit INPUT.fig")
	}
	ctx := context.Background()
	f, e := os.Open(os.Args[1])
	if e != nil {
		panic(e)
	}
	defer f.Close()
	st, e := f.Stat()
	if e != nil {
		panic(e)
	}
	d, e := fig.OpenCompact(ctx, f, st.Size())
	if e != nil {
		panic(e)
	}
	ids := d.Nodes()
	const count = 100000
	const budget = 4096
	if len(ids) < count+2 {
		panic("insufficient records")
	}
	var m runtime.MemStats
	sample := func(i int, compactions int) {
		runtime.GC()
		runtime.ReadMemStats(&m)
		s := d.CompactStats()
		if s.OverlayEntries >= budget {
			panic("overlay budget violated")
		}
		e := json.NewEncoder(os.Stdout).Encode(map[string]any{"edits": i, "heapBytes": m.HeapAlloc, "overlay": s, "compactions": compactions})
		if e != nil {
			panic(e)
		}
	}
	compactions := 0
	sample(0, 0)
	start := time.Now()
	for i, id := range ids[2 : count+2] {
		if e = d.Rename(ctx, id, fmt.Sprintf("v1 edit %06d", i)); e != nil {
			panic(e)
		}
		changed, e := d.RecompactIfNeeded(ctx, budget)
		if e != nil {
			panic(e)
		}
		if changed {
			compactions++
		}
		if i+1 == count {
			if changed, err := d.RepackSource(ctx); err != nil || !changed {
				panic(fmt.Sprintf("repack failed: %v", err))
			}
		}
		if (i+1)%10000 == 0 {
			sample(i+1, compactions)
		}
	}
	for i, id := range ids[2 : count+2] {
		n, ok := d.Layer(id)
		if !ok || n.Name != fmt.Sprintf("v1 edit %06d", i) {
			panic("edit mismatch")
		}
	}
	out, e := os.CreateTemp("", "gofig-longedit-*.fig")
	if e != nil {
		panic(e)
	}
	defer os.Remove(out.Name())
	defer out.Close()
	if e = d.Write(ctx, out); e != nil {
		panic(e)
	}
	stats, e := out.Stat()
	if e != nil {
		panic(e)
	}
	reopened, e := fig.Open(ctx, out, stats.Size())
	if e != nil {
		panic(e)
	}
	if reopened.NodeCount() != d.NodeCount() {
		panic("node count changed")
	}
	for i, id := range ids[2 : count+2] {
		n, ok := reopened.Layer(id)
		if !ok || n.Name != fmt.Sprintf("v1 edit %06d", i) {
			panic("reopen mismatch")
		}
	}
	fmt.Printf("LONG_EDIT_OK edits=%d compactions=%d elapsed=%s fixtureBytes=%d outputBytes=%d\n", count, compactions, time.Since(start), st.Size(), stats.Size())
	runtime.KeepAlive(d)
}
