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
		if err := canvas.readChunk(chunk, reader); err != nil {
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

func (c *Canvas) readChunk(index int, reader *io.LimitedReader) error {
	var err error
	switch index {
	case 0:
		c.schemaDeflated, err = readBounded(reader, maxSchemaBytes)
		if err == nil {
			c.Schema, err = inflate(bytes.NewReader(c.schemaDeflated), maxSchemaBytes)
		}
	case 1:
		c.Data, err = decompressData(reader)
	default:
		data := make([]byte, int(reader.N))
		_, err = io.ReadFull(reader, data)
		c.extraChunks = append(c.extraChunks, data)
	}
	return err
}

func decompressData(compressed io.Reader) ([]byte, error) {
	input := bufio.NewReader(compressed)
	header, err := input.Peek(len(zstdMagic))
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	if !bytes.Equal(header, zstdMagic) {
		return inflate(input, maxDataBytes)
	}
	decoder, err := zstd.NewReader(input, zstd.WithDecoderConcurrency(1),
		zstd.WithDecoderMaxMemory(maxDataBytes), zstd.WithDecodeBuffersBelow(0))
	if err != nil {
		return nil, err
	}
	defer decoder.Close()
	return readBounded(decoder, maxDataBytes)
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
