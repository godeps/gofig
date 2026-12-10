package design

import (
	"archive/zip"
	"context"
	"encoding/binary"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
)

const packedArchiveThreshold = 4096
const packedBlockBytes = maxJSONBytes + 4
const packedIndexName = "archive.json"

type packedIndex struct {
	ArchiveVersion int    `json:"archiveVersion"`
	NodeEncoding   string `json:"nodeEncoding"`
	NodeCount      int    `json:"nodeCount"`
	BlockCount     int    `json:"blockCount"`
}

func packedBlockName(i int) string { return fmt.Sprintf("node-blocks/%06d.jsonpack", i) }

// writePackedArchive preserves the same logical record set as the directory
// and legacy ZIP. It groups sorted, length-prefixed JSON into bounded blocks,
// avoiding one DEFLATE stream and one central-directory record per node.
func (d *Document) writePackedArchive(ctx context.Context, w io.Writer) error {
	z := zip.NewWriter(w)
	write := func(name string, data []byte, method uint16) error {
		h := &zip.FileHeader{Name: name, Method: method}
		h.SetMode(0600)
		dst, e := z.CreateHeader(h)
		if e != nil {
			return e
		}
		_, e = dst.Write(data)
		return e
	}
	index := packedIndex{ArchiveVersion: 2, NodeEncoding: "length-prefixed-json/v1", NodeCount: len(d.nodes)}
	block := make([]byte, 0, min(packedBlockBytes, len(d.nodes)*256))
	flush := func() error {
		if len(block) == 0 {
			return nil
		}
		if e := ctx.Err(); e != nil {
			return e
		}
		if e := write(packedBlockName(index.BlockCount), block, zip.Deflate); e != nil {
			return e
		}
		index.BlockCount++
		block = block[:0]
		return nil
	}
	e := d.entries(ctx, func(name string, data []byte) error {
		if len(name) >= 6 && name[:6] == "nodes/" {
			if len(block)+4+len(data) > packedBlockBytes {
				if e := flush(); e != nil {
					return e
				}
			}
			block = binary.LittleEndian.AppendUint32(block, uint32(len(data)))
			block = append(block, data...)
			return nil
		}
		if e := flush(); e != nil {
			return e
		}
		method := uint16(zip.Deflate)
		if len(name) >= 7 && name[:7] == "assets/" {
			method = zip.Store
		}
		return write(name, data, method)
	})
	if e == nil {
		e = flush()
	}
	if e == nil {
		b, err := canonical(index)
		if err != nil {
			e = err
		} else {
			e = write(packedIndexName, b, zip.Store)
		}
	}
	if e != nil {
		_ = z.Close()
		return e
	}
	return z.Close()
}

func readArchiveIndex(ctx context.Context, files []*zip.File) (*packedIndex, error) {
	var found *packedIndex
	for _, f := range files {
		if f.Name != packedIndexName {
			continue
		}
		if found != nil {
			return nil, errors.New("duplicate archive index")
		}
		if f.UncompressedSize64 > 4096 {
			return nil, errors.New("archive index exceeds limit")
		}
		r, e := f.Open()
		if e != nil {
			return nil, e
		}
		b, e := readExactEntry(ctx, r, int64(f.UncompressedSize64))
		r.Close()
		if e != nil {
			return nil, e
		}
		if uint64(len(b)) != f.UncompressedSize64 {
			return nil, errors.New("archive index length mismatch")
		}
		var index packedIndex
		if e = json.Unmarshal(b, &index, json.RejectUnknownMembers(true)); e != nil {
			return nil, e
		}
		if index.ArchiveVersion != 2 || index.NodeEncoding != "length-prefixed-json/v1" || index.NodeCount < 1 || index.NodeCount > 400001 || index.BlockCount < 1 || index.BlockCount > index.NodeCount || index.BlockCount > len(files)-2 {
			return nil, errors.New("invalid packed archive index")
		}
		found = &index
	}
	return found, ctx.Err()
}

func (l *loader) addPackedBlock(ctx context.Context, name string, size int64, r io.Reader, nodeLimit int) error {
	if e := ctx.Err(); e != nil {
		return e
	}
	if size < 4 || size > packedBlockBytes || l.total+size > maxArchiveBytes || len(l.seen) >= maxEntries || l.seen[name] {
		return errors.New("packed block size/count/duplicate limit")
	}
	raw, e := readExactEntry(ctx, r, size)
	if e != nil {
		return e
	}
	if int64(len(raw)) != size {
		return errors.New("packed block length mismatch")
	}
	l.total += size
	l.seen[name] = true
	for len(raw) > 0 {
		if e := ctx.Err(); e != nil {
			return e
		}
		if len(raw) < 4 {
			return errors.New("truncated packed record length")
		}
		n := int(binary.LittleEndian.Uint32(raw[:4]))
		raw = raw[4:]
		if n < 1 || n > maxJSONBytes || n > len(raw) {
			return errors.New("invalid packed record length")
		}
		var node Node
		if e := json.Unmarshal(raw[:n], &node, json.RejectUnknownMembers(true)); e != nil {
			return e
		}
		raw = raw[n:]
		if !validID(node.ID) {
			return errors.New("invalid packed node ID")
		}
		if _, ok := l.doc.nodes[node.ID]; ok || len(l.doc.nodes) >= nodeLimit {
			return errors.New("duplicate or excessive packed records")
		}
		l.doc.nodes[node.ID] = node
	}
	return nil
}
