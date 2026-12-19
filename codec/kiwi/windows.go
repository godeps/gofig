package kiwi

import (
	"bytes"
	"encoding/binary"
	"errors"
	"runtime"
	"sync"
)

// Record lengths are implicit. A common FIG guid + phase + parent prefix
// is only a scheduling hint. A window must parse exactly to its proposed
// boundary from the previous proven boundary before any visitor can run.
func candidate(data []byte) int {
	for pos := 0; pos < len(data); {
		i := bytes.Index(data[pos:], []byte{0, 1})
		if i < 0 {
			break
		}
		pos += i + 1
		rest := data[pos+1:]
		_, a := binary.Uvarint(rest)
		if a < 1 || a > 5 {
			continue
		}
		_, b := binary.Uvarint(rest[a:])
		if b > 0 && b <= 5 && bytes.HasPrefix(rest[a+b:], []byte{2, 0, 3}) {
			return pos
		}
	}
	return -1
}

type windowRow struct{ end, fields int }
type scanWindow struct {
	input  cursor
	fields []EncodedField
	rows   []windowRow
	done   chan struct{}
	ok     bool
}

var windowEnd = errors.New("window boundary")

func (w *scanWindow) scan(def *Definition) {
	w.fields = w.fields[:0]
	w.rows = w.rows[:0]
	c := &w.input
	err := c.scanRecords(def, 1024, func(_ *Definition, _ []byte, f []EncodedField) error {
		if len(w.fields)+len(f) > 32768 {
			return ErrLimit
		}
		w.fields = append(w.fields, f...)
		w.rows = append(w.rows, windowRow{c.offset, len(w.fields)})
		if c.offset == len(c.data) {
			return windowEnd
		}
		return nil
	})
	w.ok = err == windowEnd
}

func (r *cursor) scanWindowed(def *Definition, count uint32, visit func(*Definition, []byte, []EncodedField) error) error {
	workers := min(4, runtime.GOMAXPROCS(0)/2)
	if workers < 2 || count < 65536 || !r.document || def.kind != kindMessage {
		return r.scanRecords(def, count, visit)
	}
	const block = 96 << 10
	jobs := make(chan *scanWindow, workers*2)
	var wg sync.WaitGroup
	for range workers {
		wg.Go(func() {
			for w := range jobs {
				w.scan(def)
				w.done <- struct{}{}
			}
		})
	}
	defer func() { close(jobs); wg.Wait() }()
	ring := make([]scanWindow, workers*2)
	next := r.offset
	total := len(r.data)
	if r.progress != nil {
		total = len(r.progress.data)
	}
	head, pending := 0, 0
	retries := 0
	for {
		for pending < len(ring) && next+block+131072 <= total {
			end := next + block + 131072
			if end > len(r.data) && r.extend(end-r.offset) != nil {
				break
			}
			delta := candidate(r.data[next+block : end])
			if delta < 0 {
				break
			}
			end = next + block + delta
			w := &ring[(head+pending)%len(ring)]
			if w.done == nil {
				w.done = make(chan struct{}, 1)
			}
			w.input = cursor{ctx: r.ctx, data: r.data[next:end:end], document: true}
			jobs <- w
			next = end
			pending++
		}
		if pending == 0 {
			break
		}
		w := &ring[head]
		<-w.done
		if !w.ok || uint32(len(w.rows)) > count {
			// A byte pattern inside a blob can resemble a record prefix. Resume
			// from the last proven boundary and limit speculative retries.
			if retries >= 8 || count < 256 {
				break
			}
			retries++
			for i := 1; i < pending; i++ {
				<-ring[(head+i)%len(ring)].done
			}
			if err := r.scanRecords(def, 256, visit); err != nil {
				return err
			}
			count -= 256
			next, pending = r.offset, 0
			continue
		}
		if r.items+w.input.items > maxDocumentItems || r.containers+w.input.containers > maxDocumentItems {
			return ErrLimit
		}
		r.items += w.input.items
		r.containers += w.input.containers
		start, first := 0, 0
		for _, row := range w.rows {
			if err := r.ctx.Err(); err != nil {
				return err
			}
			if err := visit(def, w.input.data[start:row.end], w.fields[first:row.fields:row.fields]); err != nil {
				return err
			}
			start, first = row.end, row.fields
		}
		r.offset += start
		count -= uint32(len(w.rows))
		head = (head + 1) % len(ring)
		pending--
	}
	return r.scanRecords(def, count, visit)
}
