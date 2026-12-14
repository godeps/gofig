package kiwi

import (
	"context"
	"math/rand"
	"testing"
)

func TestSkipFloatsMatchesScalar(t *testing.T) {
	rng := rand.New(rand.NewSource(1234))
	for n := 0; n < 1000; n++ {
		count := rng.Intn(1500)
		var data []byte
		for range count {
			if rng.Intn(3) == 0 {
				data = append(data, 0)
			} else {
				data = append(data, byte(rng.Intn(255)+1), byte(rng.Intn(256)), byte(rng.Intn(256)), byte(rng.Intn(256)))
			}
		}
		if len(data) > 0 && n%3 == 0 {
			data = data[:len(data)-rng.Intn(min(8, len(data)+1))]
		}
		// Padding exercises the sufficient-remaining-data branch.
		if n%3 == 1 {
			data = append(data, make([]byte, 4*count)...)
		}
		old, new := cursor{ctx: t.Context(), data: data}, cursor{ctx: t.Context(), data: data}
		var e error
		for range count {
			first, err := old.byte()
			if err != nil {
				e = err
				break
			}
			if first != 0 {
				if _, err = old.take(3); err != nil {
					e = err
					break
				}
			}
		}
		got := new.skipFloats(count)
		if (e == nil) != (got == nil) || e == nil && (old.offset != new.offset || old.reads != new.reads) {
			t.Fatalf("case %d: old offset %d reads %d err %v new offset %d reads %d err %v", n, old.offset, old.reads, e, new.offset, new.reads, got)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	r := cursor{ctx: ctx, data: make([]byte, 4096)}
	if err := r.skipFloats(1024); err != context.Canceled {
		t.Fatal(err)
	}
}
