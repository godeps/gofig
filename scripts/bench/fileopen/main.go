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
	f, e := os.Open(os.Args[1])
	if e != nil {
		panic(e)
	}
	defer f.Close()
	st, e := f.Stat()
	if e != nil {
		panic(e)
	}
	start := time.Now()
	doc, e := fig.Open(context.Background(), f, st.Size())
	if e != nil {
		panic(e)
	}
	elapsed := time.Since(start)
	pages := doc.Pages()
	if len(pages) == 0 {
		panic("no pages")
	}
	if e = json.NewEncoder(os.Stdout).Encode(map[string]any{"elapsedNs": elapsed.Nanoseconds(), "pages": len(pages)}); e != nil {
		panic(e)
	}
	runtime.KeepAlive(doc)
}
