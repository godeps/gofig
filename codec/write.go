package codec

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"

	"github.com/klauspost/compress/zstd"
)

// WriteCanvas 将更新后的画布写入新归档，其他 ZIP 成员保留原始压缩数据。
// 调用方应写入临时位置，并在全部写入完成后发布产物。
func (a *Archive) WriteCanvas(ctx context.Context, output io.Writer, canvas *Canvas) error {
	return a.writeArchive(ctx, output, canvas, nil)
}

func (a *Archive) writeArchive(ctx context.Context, output io.Writer, canvas *Canvas, extra map[string][]byte) error {
	return a.writeArchiveWithCanvas(ctx, output, extra, func(target io.Writer) error {
		return writeCanvas(target, canvas)
	})
}

func (a *Archive) writeArchiveWithCanvas(ctx context.Context, output io.Writer, extra map[string][]byte, emit func(io.Writer) error) error {
	output = contextWriter{ctx, output}
	if a != nil && a.zip == nil && len(extra) == 0 {
		return emit(output)
	}
	writer := zip.NewWriter(output)
	if a == nil || a.zip == nil {
		if err := writeZIPCanvas(writer, zip.FileHeader{Name: "canvas.fig", Method: zip.Store}, emit); err != nil {
			return err
		}
	} else if err := a.copyZIP(ctx, writer, emit); err != nil {
		return err
	}
	for _, name := range slices.Sorted(maps.Keys(extra)) {
		if a != nil && a.members[name] != nil {
			continue
		}
		target, err := writer.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Store})
		if err != nil {
			return err
		}
		if _, err := target.Write(extra[name]); err != nil {
			return err
		}
	}
	return writer.Close()
}

func (a *Archive) copyZIP(ctx context.Context, writer *zip.Writer, emit func(io.Writer) error) error {
	if err := writer.SetComment(a.zip.Comment); err != nil {
		return err
	}
	for _, member := range a.zip.File {
		if member == a.canvas {
			header := zip.FileHeader{Name: member.Name, Method: zip.Store, Modified: member.Modified}
			if err := writeZIPCanvas(writer, header, emit); err != nil {
				return err
			}
			continue
		}
		if err := verifyZipMember(ctx, member); err != nil {
			return err
		}
		if err := writer.Copy(member); err != nil {
			return err
		}
	}
	return nil
}

func writeZIPCanvas(writer *zip.Writer, header zip.FileHeader, emit func(io.Writer) error) error {
	target, err := writer.CreateHeader(&header)
	if err != nil {
		return err
	}
	return emit(target)
}

func verifyZipMember(ctx context.Context, member *zip.File) error {
	reader, err := member.Open()
	if err != nil {
		return err
	}
	defer reader.Close()
	bytesRead, err := io.Copy(io.Discard, io.LimitReader(contextReader{ctx, reader}, int64(member.UncompressedSize64)+1))
	if err != nil {
		return fmt.Errorf("校验 FIG 归档成员 %q: %w", member.Name, err)
	}
	if uint64(bytesRead) != member.UncompressedSize64 {
		return fmt.Errorf("FIG 归档成员 %q 的长度不符", member.Name)
	}
	return nil
}

func writeCanvas(output io.Writer, canvas *Canvas) error {
	if canvas == nil || (canvas.Kind != Design && canvas.Kind != Board) ||
		len(canvas.schemaDeflated) == 0 || len(canvas.Data) == 0 || len(canvas.Data) > maxDataBytes {
		return errors.New("画布数据不完整或大小超限")
	}
	level := zstd.SpeedDefault
	// Small and medium documents are latency-sensitive. Preserve the complete
	// encoded canvas and checksums; only the compression search strategy changes.
	if len(canvas.Data) <= 16<<20 {
		level = zstd.SpeedFastest
	}
	encoder, err := zstd.NewWriter(nil, zstd.WithEncoderConcurrency(1), zstd.WithSingleSegment(true), zstd.WithEncoderLevel(level))
	if err != nil {
		return err
	}
	defer encoder.Close()
	compressed := encoder.EncodeAll(canvas.Data, nil)
	return writeCompressedCanvas(output, canvas, bytes.NewReader(compressed), int64(len(compressed)))
}

func writeCompressedCanvas(output io.Writer, canvas *Canvas, compressed io.Reader, compressedSize int64) error {
	size := uint64(12+8+len(canvas.schemaDeflated)) + uint64(compressedSize)
	for _, chunk := range canvas.extraChunks {
		size += uint64(4 + len(chunk))
	}
	if size > maxFileBytes {
		return errors.New("压缩后的 FIG 画布大小超限")
	}
	if _, err := io.WriteString(output, string(canvas.Kind)); err != nil {
		return err
	}
	if err := writeUint32(output, canvas.Version); err != nil {
		return err
	}
	if err := writeChunk(output, canvas.schemaDeflated); err != nil {
		return err
	}
	if err := writeUint32(output, uint32(compressedSize)); err != nil {
		return err
	}
	if _, err := io.CopyN(output, compressed, compressedSize); err != nil {
		return err
	}
	for _, chunk := range canvas.extraChunks {
		if err := writeChunk(output, chunk); err != nil {
			return err
		}
	}
	return nil
}

func writeChunk(output io.Writer, data []byte) error {
	if err := writeUint32(output, uint32(len(data))); err != nil {
		return err
	}
	_, err := output.Write(data)
	return err
}

func writeUint32(output io.Writer, value uint32) error {
	var prefix [4]byte
	binary.LittleEndian.PutUint32(prefix[:], value)
	_, err := output.Write(prefix[:])
	return err
}

type contextWriter struct {
	ctx context.Context
	io.Writer
}

func (w contextWriter) Write(data []byte) (int, error) {
	if err := w.ctx.Err(); err != nil {
		return 0, err
	}
	return w.Writer.Write(data)
}
