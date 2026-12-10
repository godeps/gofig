package design

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
)

const packedArchiveThreshold = 4096
const packedBlockBytes = maxJSONBytes + 4
const packedIndexName = "archive.json"
const indexedBlockTarget = 512 << 10
const maxPackedIndexBytes = maxJSONBytes

type packedIndex struct {
	ArchiveVersion int           `json:"archiveVersion"`
	NodeEncoding   string        `json:"nodeEncoding"`
	NodeCount      int           `json:"nodeCount"`
	BlockCount     int           `json:"blockCount"`
	Ranges         []packedRange `json:"ranges,omitempty"`
}

// Version 3 adds sorted disjoint ID ranges and a digest for each block.
type packedRange struct {
	First  string `json:"first"`
	Last   string `json:"last"`
	Count  int    `json:"count"`
	Bytes  int    `json:"bytes"`
	SHA256 string `json:"sha256"`
}

func (i *packedIndex) validate(files int) error {
	if i.NodeEncoding != "length-prefixed-json/v1" || i.NodeCount < 1 || i.NodeCount > 400001 || i.BlockCount < 1 || i.BlockCount > i.NodeCount || i.BlockCount > files-2 {
		return errors.New("invalid packed archive index")
	}
	if i.ArchiveVersion == 2 && len(i.Ranges) == 0 {
		return nil
	}
	if i.ArchiveVersion != 3 || len(i.Ranges) != i.BlockCount {
		return errors.New("invalid indexed archive version or ranges")
	}
	count, total := 0, int64(0)
	prev := ""
	for _, r := range i.Ranges {
		if !validID(r.First) || !validID(r.Last) || r.First > r.Last || prev != "" && r.First <= prev || r.Count < 1 || r.Count > i.NodeCount-count || r.Bytes < 4 || r.Bytes > packedBlockBytes || !validHex(r.SHA256, 64) {
			return errors.New("invalid packed range")
		}
		count += r.Count
		total += int64(r.Bytes)
		prev = r.Last
		if total > maxArchiveBytes {
			return errors.New("packed range byte budget exceeded")
		}
	}
	if count != i.NodeCount {
		return errors.New("packed range node count mismatch")
	}
	return nil
}
func (i *packedIndex) blockForID(id string) int {
	at := sort.Search(len(i.Ranges), func(n int) bool { return i.Ranges[n].Last >= id })
	if at == len(i.Ranges) || id < i.Ranges[at].First {
		return -1
	}
	return at
}
func (i *packedIndex) rangeAt(n int) *packedRange {
	if i.ArchiveVersion != 3 {
		return nil
	}
	return &i.Ranges[n]
}

func packedBlockName(i int) string { return fmt.Sprintf("node-blocks/%06d.jsonpack", i) }

// writePackedArchive preserves the same logical record set as the directory
// and legacy ZIP. It groups sorted, length-prefixed JSON into bounded blocks,
// avoiding one DEFLATE stream and one central-directory record per node.
func (d *Document) writePackedArchive(ctx context.Context, w io.Writer) error {
	return d.writePacked(ctx, w, false)
}

// WriteIndexedArchive writes version 3: small sorted blocks with explicit
// ranges. It is opt-in, so existing v2 consumers can keep the same format.
func (d *Document) WriteIndexedArchive(ctx context.Context, w io.Writer) error {
	return d.writePacked(ctx, w, true)
}

func (d *Document) writePacked(ctx context.Context, w io.Writer, indexed bool) error {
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
	target := packedBlockBytes
	if indexed {
		index.ArchiveVersion = 3
		target = indexedBlockTarget
	}
	block := make([]byte, 0, min(target, len(d.nodes)*256))
	var rangeInfo packedRange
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
		if indexed {
			rangeInfo.Bytes = len(block)
			sum := sha256.Sum256(block)
			rangeInfo.SHA256 = hex.EncodeToString(sum[:])
			index.Ranges = append(index.Ranges, rangeInfo)
			rangeInfo = packedRange{}
		}
		index.BlockCount++
		block = block[:0]
		return nil
	}
	e := d.entries(ctx, func(name string, data []byte) error {
		if len(name) >= 6 && name[:6] == "nodes/" {
			if len(block)+4+len(data) > target {
				if e := flush(); e != nil {
					return e
				}
			}
			if indexed {
				id := strings.TrimSuffix(name[strings.LastIndexByte(name, '/')+1:], ".json")
				if rangeInfo.Count == 0 {
					rangeInfo.First = id
				}
				rangeInfo.Last = id
				rangeInfo.Count++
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
			if len(b) > maxPackedIndexBytes || !indexed && len(b) > 4096 {
				e = errors.New("archive index exceeds limit")
			} else {
				e = write(packedIndexName, b, zip.Store)
			}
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
		if f.UncompressedSize64 > maxPackedIndexBytes {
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
		if index.ArchiveVersion == 2 && len(b) > 4096 {
			return nil, errors.New("v2 index exceeds limit")
		}
		if e = index.validate(len(files)); e != nil {
			return nil, e
		}
		found = &index
	}
	return found, ctx.Err()
}

func (l *loader) addPackedBlock(ctx context.Context, name string, size int64, r io.Reader, nodeLimit int, expected *packedRange) error {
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
	return walkPackedRecords(ctx, raw, expected, func(data []byte, id string) error {
		var node Node
		if e := json.Unmarshal(data, &node, json.RejectUnknownMembers(true)); e != nil {
			return e
		}
		if !validID(node.ID) || id != "" && node.ID != id {
			return errors.New("invalid packed node ID")
		}
		if _, ok := l.doc.nodes[node.ID]; ok || len(l.doc.nodes) >= nodeLimit {
			return errors.New("duplicate or excessive packed records")
		}
		l.doc.nodes[node.ID] = node
		return nil
	})
}

// walkPackedRecords validates indexed block integrity and ordering before
// treating the block as a complete range. SHA256 is integrity, not origin
// authentication: full Open additionally checks every other block and graph.
func walkPackedRecords(ctx context.Context, raw []byte, expected *packedRange, visit func([]byte, string) error) error {
	if len(raw) < 4 {
		return errors.New("empty packed block")
	}
	if expected != nil {
		sum := sha256.Sum256(raw)
		if len(raw) != expected.Bytes || hex.EncodeToString(sum[:]) != expected.SHA256 {
			return errors.New("packed block digest or length mismatch")
		}
	}
	count := 0
	first, last := "", ""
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
		data := raw[:n]
		raw = raw[n:]
		count++
		id := ""
		if expected != nil {
			var key struct {
				ID string `json:"id"`
			}
			if e := json.Unmarshal(data, &key); e != nil {
				return e
			}
			id = key.ID
			if !validID(id) || count > expected.Count || id < expected.First || id > expected.Last || last != "" && id <= last {
				return errors.New("packed block range/order mismatch")
			}
			if first == "" {
				first = id
			}
			last = id
		}
		if e := visit(data, id); e != nil {
			return e
		}
	}
	if expected != nil && (first != expected.First || last != expected.Last || count != expected.Count) {
		return errors.New("packed block range/count mismatch")
	}
	return nil
}
