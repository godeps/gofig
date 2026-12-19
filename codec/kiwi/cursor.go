// Package kiwi 读取 FIG 中携带 schema 的 Kiwi 二进制数据。
package kiwi

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"math/bits"
)

const (
	maxDepth         = 256
	maxItems         = 16 << 20
	maxDocumentItems = 32 << 20
	maxStringBytes   = 16 << 20
)

// MaxNodeRecords 限制归档中的源记录数。准备场景的实例展开有独立预算。
const MaxNodeRecords = 400_000

// ErrLimit 表示输入超出了 Kiwi 读取预算。
var ErrLimit = errors.New("Kiwi 数据超过处理上限")

type cursor struct {
	ctx        context.Context
	data       []byte
	offset     int
	items      uint32
	containers int
	reads      uint32
	document   bool
	progress   *scanProgress
}

func (r *cursor) take(size int) ([]byte, error) {
	r.reads++
	if r.reads&1023 == 1 {
		if err := r.ctx.Err(); err != nil {
			return nil, err
		}
	}
	if size < 0 {
		return nil, io.ErrUnexpectedEOF
	}
	if size > len(r.data)-r.offset {
		if err := r.extend(size); err != nil {
			return nil, err
		}
	}
	start := r.offset
	r.offset += size
	return r.data[start:r.offset], nil
}

func (r *cursor) byte() (byte, error) {
	// The scanner consumes many single-byte field tags. Avoid constructing a
	// one-byte slice on each read while retaining the same cancellation cadence.
	r.reads++
	if r.reads&1023 == 1 {
		if err := r.ctx.Err(); err != nil {
			return 0, err
		}
	}
	if r.offset >= len(r.data) {
		if err := r.extend(1); err != nil {
			return 0, err
		}
	}
	value := r.data[r.offset]
	r.offset++
	return value, nil
}

// Most wire tags fit in one byte. Stay within the published prefix and
// leave the first read of each cancellation interval to the checked reader.
func (r *cursor) shortTag() (uint32, bool) {
	if r.reads&1023 != 0 && r.offset < len(r.data) {
		if v := r.data[r.offset]; v < 128 {
			r.reads++
			r.offset++
			return uint32(v), true
		}
	}
	return 0, false
}
func (r *cursor) uint32() (uint32, error) {
	if id, ok := r.shortTag(); ok {
		return id, nil
	}
	return r.checkedUint32()
}
func (r *cursor) checkedUint32() (uint32, error) {
	r.reads++
	if r.reads&1023 == 1 {
		if err := r.ctx.Err(); err != nil {
			return 0, err
		}
	}
	if r.offset >= len(r.data) {
		if err := r.extend(1); err != nil {
			return 0, err
		}
	}
	value := r.data[r.offset]
	r.offset++
	if value < 128 {
		return uint32(value), nil
	}
	return r.uint32Tail(value)
}
func (r *cursor) uint32Tail(value byte) (uint32, error) {
	result := uint32(value & 127)
	for shift := uint(7); shift < 28; shift += 7 {
		b, err := r.byte()
		if err != nil {
			return 0, err
		}
		result |= uint32(b&127) << shift
		if b < 128 {
			return result, nil
		}
	}
	b, err := r.byte()
	if err != nil {
		return 0, err
	}
	if b > 15 {
		return 0, errors.New("无效的 Kiwi uint32")
	}
	return result | uint32(b)<<28, nil
}

// Kiwi 的 uint64 前八字节各占 7 位，第九字节可以占满 8 位。
func (r *cursor) uint64() (uint64, error) {
	var result uint64
	for shift := uint(0); shift < 56; shift += 7 {
		value, err := r.byte()
		if err != nil {
			return 0, err
		}
		result |= uint64(value&127) << shift
		if value < 128 {
			return result, nil
		}
	}
	value, err := r.byte()
	return result | uint64(value)<<56, err
}

func (r *cursor) float32() (float32, error) {
	first, err := r.byte()
	if err != nil || first == 0 {
		return 0, err
	}
	if _, err := r.take(3); err != nil {
		return 0, err
	}
	raw := r.data[r.offset-4 : r.offset]
	return math.Float32frombits(bits.RotateLeft32(binary.LittleEndian.Uint32(raw), -9)), nil
}

func (r *cursor) stringBytes() ([]byte, error) {
	for scanned := 0; ; {
		remaining := r.data[r.offset:]
		end := bytes.IndexByte(remaining[scanned:min(len(remaining), maxStringBytes+1)], 0)
		if end >= 0 {
			end += scanned
			value, err := r.take(end + 1)
			if err != nil {
				return nil, err
			}
			return value[:end], nil
		}
		scanned = len(remaining)
		if scanned > maxStringBytes {
			return nil, ErrLimit
		}
		if err := r.extend(scanned + 1); err != nil {
			return nil, err
		}
	}
}

func (r *cursor) count(limit uint32) (uint32, error) {
	count, err := r.uint32()
	if err != nil {
		return 0, err
	}
	if count > limit {
		return 0, fmt.Errorf("%w: 数组有 %d 项，单数组上限 %d", ErrLimit, count, limit)
	}
	budget := uint32(maxItems)
	if r.document {
		budget = maxDocumentItems
	}
	if count > budget-r.items {
		return 0, fmt.Errorf("%w: 数组累计有 %d 项，上限 %d", ErrLimit, count+r.items, budget)
	}
	r.items += count
	return count, nil
}

func zigzag(value uint32) int32 {
	return int32(value>>1) ^ -int32(value&1)
}

// skipFloats validates the exact 1-or-4-byte Kiwi float representation.
// Retain the cursor's read accounting and periodically check cancellation.
// The fast path consumes at most 512 values before checking the context;
// no float contents or source bytes are changed.
func (r *cursor) skipFloats(count int) error {
	for count > 0 {
		if err := r.ctx.Err(); err != nil {
			return err
		}
		n := min(count, 512)
		data := r.data[r.offset:]
		if len(data) >= 4*n {
			at := 0
			reads := uint32(n)
			for range n {
				if data[at] == 0 {
					at++
				} else {
					at += 4
					reads++
				}
			}
			r.offset += at
			r.reads += reads
		} else {
			for range n {
				first, e := r.byte()
				if e != nil {
					return e
				}
				if first != 0 {
					if _, e = r.take(3); e != nil {
						return e
					}
				}
			}
		}
		count -= n
	}
	return nil
}

// skipFloat retains the scalar reader's accounting and cancellation
// semantics, using a single bounds check when both reads can succeed.
func (r *cursor) skipFloat() error {
	if r.reads&1023 != 0 && r.reads&1023 != 1023 && len(r.data)-r.offset >= 4 {
		if r.data[r.offset] == 0 {
			r.offset++
			r.reads++
		} else {
			r.offset += 4
			r.reads += 2
		}
		return nil
	}
	first, err := r.byte()
	if err != nil || first == 0 {
		return err
	}
	_, err = r.take(3)
	return err
}

// skipUints traverses repeated 32-bit varints (including zigzag and enum
// wire values) without decoding their numeric values. It preserves the
// uint32 reader's byte accounting, cancellation boundaries and invalid
// fifth-byte checks. Commit consumed bytes even on failure.
func (r *cursor) skipUints(count int) error {
	data := r.data[r.offset:]
	at := 0
	reads := r.reads
	for count > 0 {
		// The local fast loop cannot cross the next cancellation check.
		budget := int((1024 - (reads & 1023)) & 1023)
		n := min(count, budget/5, (len(data)-at)/5)
		for range n {
			start := at
			b := data[at]
			at++
			if b >= 128 {
				b = data[at]
				at++
				if b >= 128 {
					b = data[at]
					at++
					if b >= 128 {
						b = data[at]
						at++
						if b >= 128 {
							b = data[at]
							at++
							if b > 15 {
								r.offset += at
								r.reads = reads + uint32(at-start)
								return errors.New("无效的 Kiwi uint32")
							}
						}
					}
				}
			}
			reads += uint32(at - start)
		}
		count -= n
		if count == 0 {
			break
		}
		// Slow-path one element near the cancellation boundary or EOF.
		r.offset += at
		r.reads = reads
		if _, err := r.uint32(); err != nil {
			return err
		}
		data = r.data[r.offset:]
		at = 0
		reads = r.reads
		count--
	}
	r.offset += at
	r.reads = reads
	return nil
}
