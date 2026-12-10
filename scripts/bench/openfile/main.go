// Measure file-backed SDK Open with the source file kept open.
package main

import (
	"context"
	"encoding/json"
	fig "github.com/godeps/gofig"
	"os"
	"runtime"
	"time"
)

func main() {
	if len(os.Args) != 2 {
		panic("fixture path required")
	}
	f, e := os.Open(os.Args[1])
	if e != nil {
		panic(e)
	}
	defer f.Close()
	s, e := f.Stat()
	if e != nil {
		panic(e)
	}
	start := time.Now()
	doc, e := fig.Open(context.Background(), f, s.Size())
	if e != nil {
		panic(e)
	}
	elapsed := time.Since(start)
	pages := doc.Pages()
	if len(pages) == 0 {
		panic("missing pages")
	}
	if e = json.NewEncoder(os.Stdout).Encode(map[string]any{"elapsedNs": elapsed.Nanoseconds(), "pages": len(pages)}); e != nil {
		panic(e)
	}
	runtime.KeepAlive(doc)
}
