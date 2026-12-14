package codec

import (
	"context"
	"runtime"
	"sync"

	"github.com/godeps/gofig/codec/kiwi"
)

// Keep the serial wire scan and record-order commit deterministic. Only
// independent node summaries are decoded in parallel, with bounded buffering.
const parallelNodeThreshold = 16384
const decodeBatchSize = 256

type nodeDecodeRow struct {
	raw        []byte
	start, end int
	node       *Node
	packed     *compactNode
	removed    bool
	err        error
}
type nodeDecodeBatch struct {
	scratch        []Node // reused only when the commit copies compact summaries
	compactScratch []compactNode
	rows           []nodeDecodeRow
	fields         []kiwi.EncodedField
	done           chan struct{}
}
type nodeDecoder struct {
	ctx        context.Context
	jobs       chan *nodeDecodeBatch
	workers    sync.WaitGroup
	pending    []*nodeDecodeBatch
	free       []*nodeDecodeBatch
	current    *nodeDecodeBatch
	maxPending int
	reuseNodes bool
	commit     func([]byte, *Node, *compactNode, bool, error) error
}

func newNodeDecoder(ctx context.Context, count uint32, reuseNodes bool, commit func([]byte, *Node, *compactNode, bool, error) error) *nodeDecoder {
	workers := min(4, runtime.GOMAXPROCS(0)-1)
	if count < parallelNodeThreshold || workers < 1 {
		return nil
	}
	d := &nodeDecoder{ctx: ctx, jobs: make(chan *nodeDecodeBatch, workers), maxPending: workers * 2, reuseNodes: reuseNodes, commit: commit}
	for range workers {
		d.workers.Go(func() {
			// Each worker owns a bounded stack intern map. Packed values
			// contain immutable decoded state, never a pointer to scratch
			// Node storage. The commit still owns ID and record ordering.
			var stacks map[stackBits]*StackLayout
			if d.reuseNodes {
				stacks = make(map[stackBits]*StackLayout)
			}
			for b := range d.jobs {
				var nodes []Node
				if d.reuseNodes {
					if cap(b.scratch) < len(b.rows) {
						b.scratch = make([]Node, len(b.rows))
					}
					b.scratch = b.scratch[:len(b.rows)]
					nodes = b.scratch
					if cap(b.compactScratch) < len(b.rows) {
						b.compactScratch = make([]compactNode, len(b.rows))
					}
					b.compactScratch = b.compactScratch[:len(b.rows)]
				} else {
					nodes = make([]Node, len(b.rows))
				}
				for i := range b.rows {
					row := &b.rows[i]
					if e := ctx.Err(); e != nil {
						row.err = e
						break
					}
					row.node, row.removed, row.err = readNodeInto(ctx, b.fields[row.start:row.end], &nodes[i])
					if row.err != nil {
						break
					}
					if d.reuseNodes && row.node != nil && !row.removed {
						b.compactScratch[i] = packCompactNode(row.node, stacks)
						row.packed = &b.compactScratch[i]
					}
				}
				b.done <- struct{}{}
			}
		})
	}
	return d
}
func (d *nodeDecoder) acquire() *nodeDecodeBatch {
	if n := len(d.free); n > 0 {
		b := d.free[n-1]
		d.free = d.free[:n-1]
		return b
	}
	return &nodeDecodeBatch{rows: make([]nodeDecodeRow, 0, decodeBatchSize), fields: make([]kiwi.EncodedField, 0, decodeBatchSize*32), done: make(chan struct{}, 1)}
}
func (d *nodeDecoder) enqueue(raw []byte, fields []kiwi.EncodedField) error {
	if e := d.ctx.Err(); e != nil {
		return e
	}
	if d.current == nil {
		d.current = d.acquire()
	}
	b := d.current
	start := len(b.fields)
	b.fields = append(b.fields, fields...)
	b.rows = append(b.rows, nodeDecodeRow{raw: raw, start: start, end: len(b.fields)})
	// Unusually wide records cannot expand the queue without bound.
	if len(b.rows) >= decodeBatchSize || len(b.fields) >= decodeBatchSize*128 {
		return d.submit()
	}
	return nil
}
func (d *nodeDecoder) submit() error {
	if d.current == nil || len(d.current.rows) == 0 {
		return nil
	}
	b := d.current
	d.current = nil
	d.jobs <- b
	d.pending = append(d.pending, b)
	if len(d.pending) >= d.maxPending {
		return d.drain()
	}
	return nil
}
func (d *nodeDecoder) drain() error {
	b := d.pending[0]
	<-b.done
	d.pending = d.pending[1:]
	var err error
	for _, row := range b.rows {
		if err = d.commit(row.raw, row.node, row.packed, row.removed, row.err); err != nil {
			break
		}
	}
	clear(b.scratch)
	clear(b.compactScratch)
	clear(b.rows)
	b.rows = b.rows[:0]
	clear(b.fields)
	b.fields = b.fields[:0]
	d.free = append(d.free, b)
	return err
}
func (d *nodeDecoder) finish() error {
	if err := d.submit(); err != nil {
		return err
	}
	for len(d.pending) > 0 {
		if err := d.drain(); err != nil {
			return err
		}
	}
	return nil
}
func (d *nodeDecoder) close() {
	close(d.jobs)
	d.workers.Wait()
}
