package codec

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"io"
	"slices"
	"strings"
)

type mergeZIP struct {
	fingerprint [sha256.Size]byte
	data, end   int64
	local       int64
	directory   int64
	central     []byte
	tail        []byte
	entries     []mergeZIPEntry
	descriptor  []byte
	localSized  bool
}

type mergeZIPEntry struct {
	member *zip.File
	local  int64
	header int
}

// inspectMergeZIP 识别可原位重建目录的普通 ZIP；其他布局仅支持完整版本选择。
func inspectMergeZIP(ctx context.Context, a *Archive) (*mergeZIP, error) {
	if a.zip == nil {
		return &mergeZIP{}, nil
	}
	tail, err := mergeReadAt(a, max(0, a.size-65557), min(a.size, 65557))
	if err != nil {
		return nil, err
	}
	eocd := bytes.LastIndex(tail, []byte("PK\x05\x06"))
	if eocd < 0 || len(tail)-eocd != 22+len(a.zip.Comment) {
		return nil, nil
	}
	tail = tail[eocd:]
	directory, size := int64(mergeU32(tail[16:])), int64(mergeU32(tail[12:]))
	if mergeU32(tail[4:]) != 0 || int(mergeU16(tail[8:])) != len(a.zip.File) ||
		int(mergeU16(tail[10:])) != len(a.zip.File) || directory+size != a.size-int64(len(tail)) ||
		size > maxMetadata {
		return nil, nil
	}
	central, err := mergeReadAt(a, directory, size)
	if err != nil {
		return nil, err
	}
	layout := &mergeZIP{directory: directory, central: central, tail: tail}
	canonical := bytes.Clone(central)
	index := 0
	for _, member := range a.zip.File {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		header := central[index:]
		if len(header) < 46 || string(header[:4]) != "PK\x01\x02" || mergeU16(header[34:]) != 0 {
			return nil, nil
		}
		name, extra, comment := int(mergeU16(header[28:])), int(mergeU16(header[30:])), int(mergeU16(header[32:]))
		length := 46 + name + extra + comment
		if length > len(header) || string(header[46:46+name]) != member.Name ||
			!mergeZIPExtras(header[46+name:46+name+extra]) ||
			uint64(mergeU32(header[20:])) != member.CompressedSize64 ||
			uint64(mergeU32(header[24:])) != member.UncompressedSize64 {
			return nil, nil
		}
		local := int64(mergeU32(header[42:]))
		layout.entries = append(layout.entries, mergeZIPEntry{member, local, index})
		clear(canonical[index+42 : index+46])
		if member == a.canvas {
			clear(canonical[index+16 : index+28])
		}
		index += length
	}
	if index != len(central) {
		return nil, nil
	}
	slices.SortFunc(layout.entries, func(x, y mergeZIPEntry) int {
		return int(x.local - y.local)
	})
	hash := sha256.New()
	hash.Write(binary.LittleEndian.AppendUint64(nil, uint64(len(canonical))))
	hash.Write(canonical)
	for i, entry := range layout.entries {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		member := entry.member
		next := directory
		if i+1 < len(layout.entries) {
			next = layout.entries[i+1].local
		}
		data, err := member.DataOffset()
		if err != nil {
			return nil, err
		}
		if i == 0 && entry.local != 0 || data-entry.local < 30 || data-entry.local > 30+2*65535 {
			return nil, nil
		}
		header, err := mergeReadAt(a, entry.local, data-entry.local)
		if err != nil {
			return nil, err
		}
		name := int(mergeU16(header[26:]))
		extra := int(mergeU16(header[28:]))
		if string(header[:4]) != "PK\x03\x04" || mergeU16(header[6:]) != member.Flags ||
			mergeU16(header[8:]) != member.Method || len(header) != 30+name+extra ||
			string(header[30:30+name]) != member.Name || !mergeZIPExtras(header[30+name:]) {
			return nil, nil
		}
		end := data + int64(member.CompressedSize64)
		sizes := mergeZIPSizes(member.CRC32, uint32(member.CompressedSize64), uint32(member.UncompressedSize64))
		localSized := bytes.Equal(header[14:26], sizes)
		var descriptor []byte
		// archive/zip.Copy 保留目录的描述符标志，但不会给零长度目录写数据描述符。
		emptyDirectory := end == next && strings.HasSuffix(member.Name, "/") && member.Method == zip.Store &&
			member.CRC32 == 0 && member.CompressedSize64 == 0 && member.UncompressedSize64 == 0
		if member.Flags&8 != 0 && !emptyDirectory {
			if (next-end != 12 && next-end != 16) || (!localSized && !bytes.Equal(header[14:26], make([]byte, 12))) {
				return nil, nil
			}
			descriptor, err = mergeReadAt(a, end, next-end)
			if err != nil {
				return nil, err
			}
			if len(descriptor) == 16 && string(descriptor[:4]) != "PK\x07\x08" ||
				!bytes.Equal(descriptor[len(descriptor)-12:], sizes) {
				return nil, nil
			}
		} else if end != next || !localSized {
			return nil, nil
		}
		if member == a.canvas {
			layout.local, layout.data, layout.end = entry.local, data, next
			layout.localSized, layout.descriptor = localSized, descriptor
			clear(header[14:26])
			hash.Write([]byte{0, byte(len(descriptor))})
			if localSized {
				hash.Write([]byte{1})
			} else {
				hash.Write([]byte{0})
			}
			hash.Write(binary.LittleEndian.AppendUint64(nil, uint64(len(header))))
			hash.Write(header)
		} else {
			hash.Write([]byte{1})
			hash.Write(binary.LittleEndian.AppendUint64(nil, uint64(next-entry.local)))
			if _, err := io.Copy(hash, contextReader{ctx, io.NewSectionReader(a.source, entry.local, next-entry.local)}); err != nil {
				return nil, err
			}
		}
	}
	hash.Write(tail[:12])
	hash.Write(tail[20:])
	hash.Sum(layout.fingerprint[:0])
	return layout, nil
}

func mergeZIPExtras(extra []byte) bool {
	for len(extra) != 0 {
		if len(extra) < 4 {
			return false
		}
		tag, length := mergeU16(extra), int(mergeU16(extra[2:]))
		// 扩展时间和 NTFS 时间字段无需随成员位置调整。
		if (tag != 0x5455 && tag != 0x000a) || length > len(extra)-4 {
			return false
		}
		extra = extra[4+length:]
	}
	return true
}

func mergeReadAt(a *Archive, offset, length int64) ([]byte, error) {
	if offset < 0 || length < 0 || offset > a.size || length > a.size-offset {
		return nil, io.ErrUnexpectedEOF
	}
	data := make([]byte, int(length))
	_, err := io.ReadFull(io.NewSectionReader(a.source, offset, length), data)
	return data, err
}

func mergeU16(raw []byte) uint16 { return binary.LittleEndian.Uint16(raw) }
func mergeU32(raw []byte) uint32 { return binary.LittleEndian.Uint32(raw) }

func mergeZIPSizes(crc, compressed, expanded uint32) []byte {
	raw := binary.LittleEndian.AppendUint32(make([]byte, 0, 12), crc)
	raw = binary.LittleEndian.AppendUint32(raw, compressed)
	return binary.LittleEndian.AppendUint32(raw, expanded)
}

func (z *mergeZIP) stage(ctx context.Context, a *Archive, canvas *Canvas) (*mergeSections, error) {
	var raw bytes.Buffer
	if err := writeCanvas(contextWriter{ctx, &raw}, canvas); err != nil {
		return nil, err
	}
	if a.zip == nil {
		return newMergeSections(mergeBytes(raw.Bytes())), nil
	}
	if raw.Len() > maxMember {
		return nil, errors.New("合并后的 FIG 画布成员大小超限")
	}
	compressed := raw.Bytes()
	if a.canvas.Method == zip.Deflate {
		var buffer bytes.Buffer
		writer, err := flate.NewWriter(contextWriter{ctx, &buffer}, flate.DefaultCompression)
		if err != nil {
			return nil, err
		}
		_, writeErr := io.Copy(writer, contextReader{ctx, bytes.NewReader(raw.Bytes())})
		if err := errors.Join(writeErr, writer.Close()); err != nil {
			return nil, err
		}
		compressed = buffer.Bytes()
	}
	delta := int64(len(compressed)) - int64(a.canvas.CompressedSize64)
	if a.size+delta > maxFileBytes {
		return nil, errors.New("合并后的 FIG 归档大小超限")
	}
	sizes := mergeZIPSizes(crc32.ChecksumIEEE(raw.Bytes()), uint32(len(compressed)), uint32(raw.Len()))
	header, err := mergeReadAt(a, z.local, z.data-z.local)
	if err != nil {
		return nil, err
	}
	if z.localSized {
		copy(header[14:], sizes)
	}
	descriptor := bytes.Clone(z.descriptor)
	if len(descriptor) != 0 {
		copy(descriptor[len(descriptor)-12:], sizes)
	}
	central, tail := bytes.Clone(z.central), bytes.Clone(z.tail)
	for _, entry := range z.entries {
		if entry.member == a.canvas {
			copy(central[entry.header+16:], sizes)
		} else if entry.local > z.local {
			binary.LittleEndian.PutUint32(central[entry.header+42:], uint32(entry.local+delta))
		}
	}
	binary.LittleEndian.PutUint32(tail[16:], uint32(z.directory+delta))
	return newMergeSections(
		io.NewSectionReader(a.source, 0, z.local),
		mergeBytes(header),
		mergeBytes(compressed),
		mergeBytes(descriptor),
		io.NewSectionReader(a.source, z.end, z.directory-z.end),
		mergeBytes(central),
		mergeBytes(tail),
	), ctx.Err()
}

func mergeBytes(raw []byte) *io.SectionReader {
	return io.NewSectionReader(bytes.NewReader(raw), 0, int64(len(raw)))
}

// mergeSections 将重写后的归档呈现为可重开的字节流，大块资源直接读取原归档。
type mergeSections struct {
	parts []*io.SectionReader
	size  int64
}

func newMergeSections(parts ...*io.SectionReader) *mergeSections {
	result := &mergeSections{parts: parts}
	for _, part := range parts {
		result.size += part.Size()
	}
	return result
}

func (s *mergeSections) ReadAt(dst []byte, offset int64) (int, error) {
	if offset < 0 {
		return 0, errors.New("FIG 归档读取位置无效")
	}
	total := 0
	for _, part := range s.parts {
		if offset >= part.Size() {
			offset -= part.Size()
			continue
		}
		length := min(len(dst), int(part.Size()-offset))
		n, err := part.ReadAt(dst[:length], offset)
		total += n
		if err != nil {
			return total, err
		}
		dst = dst[n:]
		if len(dst) == 0 {
			return total, nil
		}
		offset = 0
	}
	if len(dst) != 0 {
		return total, io.EOF
	}
	return total, nil
}
