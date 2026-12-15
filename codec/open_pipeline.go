package codec

import (
	"context"
	"runtime"
)

// The producer sends at most one notification per block plus a final
// short block. A malformed message can stop the consumer immediately
// without blocking the producer's checksum and EOF checks.
const openBlockSize = 512 << 10

type openPipeline struct {
	ctx       context.Context
	archive   *Archive
	mode      nodeStorage
	available chan int
	done      chan struct{}
	size      int
	doc       *Document
	err       error
}

func (p *openPipeline) start(schema, data []byte) {
	p.available = make(chan int, len(data)/openBlockSize+1)
	p.size = len(data)
	p.done = make(chan struct{})
	// Keep producer-owned canvas fields private until EOF and CRC validation.
	go func() {
		defer close(p.done)
		p.doc, p.err = decodeDocument(p.ctx, p.archive, &Canvas{Schema: schema, Data: data}, p.mode, p.available)
	}()
}

func openDocument(ctx context.Context, a *Archive, mode nodeStorage) (*Document, error) {
	var p *openPipeline
	if runtime.GOMAXPROCS(0) >= 3 && a.sourceCanvas == nil {
		p = &openPipeline{ctx: ctx, archive: a, mode: mode}
	}
	c, err := a.readCanvas(ctx, p)
	if p != nil && p.done != nil {
		<-p.done
	}
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if p == nil || p.done == nil || len(c.Data) != p.size {
		// Concatenated frames may end part way through a record. Discard the
		// provisional parse and decode the complete bounded stream once.
		return decodeDocument(ctx, a, c, mode, nil)
	}
	if p.err != nil {
		return nil, p.err
	}
	p.doc.canvas = c
	return p.doc, nil
}
