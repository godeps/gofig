package kiwi

import (
	"context"
	"fmt"
	"math/rand"
	"testing"
)

func TestSkipUintsMatchesScalar(t *testing.T) {
	rng := rand.New(rand.NewSource(42))
	for i := 0; i < 12000; i++ {
		count := rng.Intn(650)
		data := make([]byte, rng.Intn(2000))
		for j := range data {
			data[j] = byte(rng.Intn(256))
		}
		// Include predominantly valid short varints, long valid arrays
		// and randomized truncation/overflow cases.
		if i%3 == 0 {
			data = data[:0]
			for range count {
				x := rng.Uint32()
				if i%2 == 0 {
					x &= 127
				}
				for x >= 128 {
					data = append(data, byte(x)|128)
					x >>= 7
				}
				data = append(data, byte(x))
			}
		}
		ctx := context.Background()
		if i%7 == 0 {
			c, cancel := context.WithCancel(ctx)
			cancel()
			ctx = c
		}
		reads := uint32(rng.Intn(4096))
		a, b := cursor{ctx: ctx, data: data, reads: reads}, cursor{ctx: ctx, data: data, reads: reads}
		var err error
		for range count {
			if _, err = a.uint32(); err != nil {
				break
			}
		}
		got := b.skipUints(count)
		estr := func(e error) string {
			if e == nil {
				return ""
			}
			return e.Error()
		}
		if estr(err) != estr(got) || a.offset != b.offset || a.reads != b.reads {
			t.Fatalf("case %d count=%d initial=%d: expected (%v,%d,%d), got (%v,%d,%d)", i, count, reads, err, a.offset, a.reads, got, b.offset, b.reads)
		}
	}
}

func TestSkipUintsProgressiveBoundaries(t *testing.T) {
	data := []byte{0, 128, 1, 255, 255, 255, 255, 15, 127, 1, 2, 3, 4, 5}
	for split := 1; split < len(data); split++ {
		ch := make(chan int, 1)
		ch <- len(data)
		close(ch)
		r := cursor{ctx: t.Context(), data: data[:split:split], progress: &scanProgress{data: data, available: ch}}
		if err := r.skipUints(9); err != nil || r.offset != len(data) || int(r.reads) != len(data) {
			t.Fatalf("split %d: offset=%d reads=%d err=%v", split, r.offset, r.reads, err)
		}
	}
}

func TestUint32FastPathMatchesChecked(t *testing.T) {
	for _, start := range []uint32{0, 1, 1023, 1024, 1025, ^uint32(0)} {
		for _, data := range [][]byte{nil, {0}, {127}, {128}, {255, 255, 255, 255, 15}, {255, 255, 255, 255, 16}} {
			for _, cancelled := range []bool{false, true} {
				ctx, cancel := context.WithCancel(t.Context())
				if cancelled {
					cancel()
				}
				a := cursor{data: data, ctx: ctx, reads: start}
				b := a
				x, e := a.uint32()
				y, f := b.checkedUint32()
				cancel()
				if x != y || a.reads != b.reads || a.offset != b.offset || fmt.Sprint(e) != fmt.Sprint(f) {
					t.Fatalf("start=%d bytes=%x cancelled=%t: %v/%v vs %v/%v", start, data, cancelled, x, e, y, f)
				}
			}
		}
	}
}
