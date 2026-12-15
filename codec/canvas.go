package codec

import (
	"bufio"
	"bytes"
	"compress/flate"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/klauspost/compress/zstd"
)

const (
	maxChunks      = 100_000
	maxSchemaBytes = 16 << 20
	maxDataBytes   = 512 << 20
)

var zstdMagic = []byte{0x28, 0xb5, 0x2f, 0xfd}

// Kind 区分 FIG 设计与 FigJam。
type Kind string

const (
	// Design 是可编辑的设计画布。
	Design Kind = "fig-kiwi"
	// Board 是 FigJam 画布。
	Board Kind = "fig-jam."
)

// Canvas 保存画布版本、解压后的 schema 与记录，以及写回所需的原始区块。
type Canvas struct {
	Kind    Kind
	Version uint32
	Schema  []byte
	Data    []byte

	schemaDeflated []byte
	extraChunks    [][]byte
}

func kindFromHeader(header []byte) Kind {
	switch string(header) {
	case string(Design):
		return Design
	case string(Board):
		return Board
	default:
		return ""
	}
}

func readCanvas(ctx context.Context, input io.Reader, size int64) (*Canvas, error) {
	return readCanvasProgressive(ctx, input, size, nil)
}

func readCanvasProgressive(ctx context.Context, input io.Reader, size int64, pipeline *openPipeline) (*Canvas, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	input = contextReader{ctx, input}
	var header [12]byte
	if _, err := io.ReadFull(input, header[:]); err != nil {
		return nil, err
	}
	canvas := Canvas{Kind: kindFromHeader(header[:8]), Version: binary.LittleEndian.Uint32(header[8:])}
	if canvas.Kind == "" {
		return nil, errors.New("无效的 FIG 画布头部")
	}
	left := size - int64(len(header))
	for chunk := 0; left != 0; chunk++ {
		if left < 4 || chunk >= maxChunks {
			return nil, errors.New("FIG 画布区块头部不完整或数量超限")
		}
		var prefix [4]byte
		if _, err := io.ReadFull(input, prefix[:]); err != nil {
			return nil, err
		}
		length := int64(binary.LittleEndian.Uint32(prefix[:]))
		left -= 4 + length
		if left < 0 {
			return nil, io.ErrUnexpectedEOF
		}
		reader := &io.LimitedReader{R: input, N: length}
		if err := canvas.readChunk(ctx, chunk, reader, pipeline); err != nil {
			return nil, fmt.Errorf("读取 FIG 画布区块 %d: %w", chunk, err)
		}
		if reader.N != 0 {
			return nil, io.ErrUnexpectedEOF
		}
	}
	if len(canvas.Schema) == 0 || len(canvas.Data) == 0 {
		return nil, errors.New("FIG 画布缺少 schema 或记录")
	}
	// 读到实际 EOF，触发 archive/zip 对整个画布的 CRC 校验。
	trailing, err := io.Copy(io.Discard, io.LimitReader(input, 1))
	if err != nil {
		return nil, err
	}
	if trailing != 0 {
		return nil, errors.New("FIG 画布长度与声明不符")
	}
	return &canvas, nil
}

func (c *Canvas) readChunk(ctx context.Context, index int, reader *io.LimitedReader, pipeline *openPipeline) error {
	var err error
	switch index {
	case 0:
		c.schemaDeflated, err = readBounded(reader, maxSchemaBytes)
		if err == nil {
			c.Schema, err = inflate(bytes.NewReader(c.schemaDeflated), maxSchemaBytes)
		}
	case 1:
		c.Data, err = decompressProgressive(ctx, reader, pipeline, c.Schema)
	default:
		data := make([]byte, int(reader.N))
		_, err = io.ReadFull(reader, data)
		c.extraChunks = append(c.extraChunks, data)
	}
	return err
}

func decompressData(ctx context.Context, compressed *io.LimitedReader) ([]byte, error) {
	return decompressProgressive(ctx, compressed, nil, nil)
}

func decompressProgressive(ctx context.Context, compressed *io.LimitedReader, pipeline *openPipeline, schema []byte) ([]byte, error) {
	const fastCompressedLimit = 4 << 20
	const fastDecodedLimit = 16 << 20
	compressedSize := compressed.N
	input := bufio.NewReader(compressed)
	header, err := input.Peek(len(zstdMagic))
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	if !bytes.Equal(header, zstdMagic) {
		return inflate(input, maxDataBytes)
	}
	// Small single-frame canvases can be decoded directly into the declared
	// output capacity, avoiding io.ReadAll growth and temporary copies. Large,
	// unknown-length, or multi-frame inputs retain the bounded streaming path.
	prefix, _ := input.Peek(zstd.HeaderMaxSize)
	var h zstd.Header
	declared := h.Decode(prefix) == nil && h.HasFCS && h.FrameContentSize > 0 && h.FrameContentSize <= maxDataBytes
	if compressedSize <= fastCompressedLimit {
		if declared && h.FrameContentSize > 0 && h.FrameContentSize <= fastDecodedLimit {
			raw, e := readBounded(input, fastCompressedLimit)
			if e != nil {
				return nil, e
			}
			if e = ctx.Err(); e != nil {
				return nil, e
			}
			decoder, e := zstd.NewReader(nil, zstd.WithDecoderConcurrency(1), zstd.WithDecoderMaxMemory(maxDataBytes), zstd.WithDecodeAllCapLimit(true))
			if e != nil {
				return nil, e
			}
			data, e := decoder.DecodeAll(raw, make([]byte, 0, int(h.FrameContentSize)))
			decoder.Close()
			if cancel := ctx.Err(); cancel != nil {
				return nil, cancel
			}
			if e == nil && uint64(len(data)) == h.FrameContentSize {
				return data, nil
			}
			// Valid streams may contain additional frames. Reuse the original
			// streaming decoder on a bounded copy; never relax the output limit.
			input = bufio.NewReader(contextReader{ctx, bytes.NewReader(raw)})
		}
	}
	decoder, err := zstd.NewReader(input, zstd.WithDecoderConcurrency(1), zstd.WithDecoderMaxMemory(maxDataBytes), zstd.WithDecodeBuffersBelow(0))
	if err != nil {
		return nil, err
	}
	defer decoder.Close()
	if declared && h.FrameContentSize > fastDecodedLimit && compressedSize > 0 && h.FrameContentSize <= uint64(compressedSize)*256 {
		return readDeclaredProgressive(ctx, decoder, int64(h.FrameContentSize), maxDataBytes, pipeline, schema)
	}
	return readBounded(decoder, maxDataBytes)
}

// readDeclaredSize reserves the known first frame output once rather than
// growing a hundreds-of-MiB buffer. Read one more byte to verify EOF/CRC
// and preserve the legal concatenated-frame path with the original bound.
func readDeclaredSize(ctx context.Context, r io.Reader, size, limit int64) ([]byte, error) {
	return readDeclaredProgressive(ctx, r, size, limit, nil, nil)
}

func readDeclaredProgressive(ctx context.Context, r io.Reader, size, limit int64, pipeline *openPipeline, schema []byte) ([]byte, error) {
	if size < 0 || size > limit {
		return nil, errors.New("FIG 数据解压大小超限")
	}
	if e := ctx.Err(); e != nil {
		return nil, e
	}
	data := make([]byte, int(size))
	if pipeline != nil {
		pipeline.start(schema, data)
		defer close(pipeline.available)
	}
	published := 0
	for offset, empty := 0, 0; offset < len(data); {
		n, err := contextReader{ctx, r}.Read(data[offset:])
		offset += n
		if pipeline != nil && (offset-published >= openBlockSize || offset == len(data)) {
			pipeline.available <- offset
			published = offset
		}
		if err != nil {
			if err == io.EOF && offset == len(data) {
				return data, nil
			}
			if err == io.EOF {
				return nil, io.ErrUnexpectedEOF
			}
			return nil, err
		}
		if n == 0 {
			empty++
			if empty >= 100 {
				return nil, io.ErrNoProgress
			}
		} else {
			empty = 0
		}
	}
	var extra [1]byte
	n, err := contextReader{ctx, r}.Read(extra[:])
	for attempts := 0; n == 0 && err == nil && attempts < 100; attempts++ {
		n, err = contextReader{ctx, r}.Read(extra[:])
	}
	if n == 0 && err == nil {
		return nil, io.ErrNoProgress
	}
	if n == 0 && err == io.EOF {
		return data, nil
	}
	if err != nil && err != io.EOF {
		return nil, err
	}
	if size == limit {
		return nil, errors.New("FIG 数据解压大小超限")
	}
	if err == io.EOF {
		return append(data, extra[0]), nil
	}
	rest, err := readBounded(contextReader{ctx, r}, limit-size-1)
	if err != nil {
		return nil, err
	}
	data = append(data, extra[0])
	data = append(data, rest...)
	return data, nil
}

func inflate(compressed io.Reader, limit int64) ([]byte, error) {
	decoder := flate.NewReader(compressed)
	defer decoder.Close()
	return readBounded(decoder, limit)
}

func readBounded(input io.Reader, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(input, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, errors.New("FIG 数据解压大小超限")
	}
	return data, nil
}

type contextReader struct {
	ctx context.Context
	io.Reader
}

func (r contextReader) Read(data []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.Reader.Read(data)
}
