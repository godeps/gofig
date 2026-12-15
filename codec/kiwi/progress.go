package kiwi

import "io"

// Only the single scanning goroutine extends its view. Nested visitors and
// worker decoders receive already validated spans, never the producer buffer.
type scanProgress struct {
	data      []byte
	available <-chan int
}

// extend is only called at a boundary. Reaching the actual end of input
// preserves the ordinary reader's unexpected-EOF and read accounting.
func (r *cursor) extend(size int) error {
	p := r.progress
	if p == nil || size > len(p.data)-r.offset {
		return io.ErrUnexpectedEOF
	}
	for size > len(r.data)-r.offset {
		select {
		case <-r.ctx.Done():
			return r.ctx.Err()
		case end, ok := <-p.available:
			if !ok || end <= len(r.data) || end > len(p.data) {
				return io.ErrUnexpectedEOF
			}
			r.data = p.data[:end:end]
		}
	}
	return nil
}
