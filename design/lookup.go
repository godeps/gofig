package design

import (
	"archive/zip"
	"context"
	"encoding/binary"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

// LookupRecord reads one native node without materializing the editable
// document or loading asset/source payloads. It checks the format metadata,
// selected record, and read consistency, not the full graph or asset hashes.
// Call OpenPath/Validate before editing or when whole-document assurance is
// required. The caller must keep the source unchanged during the read.
func LookupRecord(ctx context.Context, path, id string) (Node, bool, error) {
	if e := ctx.Err(); e != nil {
		return Node{}, false, e
	}
	if !validID(id) {
		return Node{}, false, errors.New("invalid native node ID")
	}
	info, e := os.Lstat(path)
	if e != nil {
		return Node{}, false, e
	}
	if info.IsDir() {
		return lookupDirectoryRecord(ctx, path, id)
	}
	if !info.Mode().IsRegular() {
		return Node{}, false, errors.New("native input must be regular file/directory")
	}
	f, e := os.Open(path)
	if e != nil {
		return Node{}, false, e
	}
	defer f.Close()
	return LookupArchiveRecord(ctx, f, info.Size(), id)
}

func parseLookupManifest(data []byte) (Manifest, error) {
	var m Manifest
	if e := json.Unmarshal(data, &m, json.RejectUnknownMembers(true)); e != nil {
		return m, e
	}
	if e := checkManifest(m); e != nil {
		return m, e
	}
	if c := m.Compatibility; c != nil {
		if c.Format != CompatibilityFormat || !c.Descriptor.IsValid() || len(c.Descriptor) > maxJSONBytes || len(c.Digests) > maxEntries {
			return m, errors.New("invalid compatibility descriptor")
		}
		for i, key := range c.Digests {
			if !validHex(key, 64) || i > 0 && c.Digests[i-1] >= key {
				return m, errors.New("invalid compatibility digest list")
			}
		}
	}
	return m, nil
}
func parseLookupNode(data []byte, id string, m Manifest) (Node, error) {
	var n Node
	if e := json.Unmarshal(data, &n, json.RejectUnknownMembers(true)); e != nil {
		return n, e
	}
	if n.ID != id {
		return n, errors.New("record path/id mismatch")
	}
	return n, checkRecord(n, m.Compatibility != nil)
}
func lookupDirectoryRecord(ctx context.Context, path, id string) (Node, bool, error) {
	root, e := os.OpenRoot(path)
	if e != nil {
		return Node{}, false, e
	}
	defer root.Close()
	if e = busy(root); e != nil {
		return Node{}, false, e
	}
	generation, e := readState(root)
	if e != nil {
		return Node{}, false, e
	}
	data, e := rootRead(root, "manifest.json", maxJSONBytes)
	if e != nil {
		return Node{}, false, e
	}
	manifest, e := parseLookupManifest(data)
	if e != nil {
		return Node{}, false, e
	}
	name := recordPath(id)
	if e = checkParents(root, name); e != nil {
		return Node{}, false, e
	}
	data, e = rootRead(root, name, maxJSONBytes)
	found := e == nil
	if e != nil && !os.IsNotExist(e) {
		return Node{}, false, e
	}
	var node Node
	if found {
		node, e = parseLookupNode(data, id, manifest)
		if e != nil {
			return Node{}, false, e
		}
	}
	if e = ctx.Err(); e != nil {
		return Node{}, false, e
	}
	if e = busy(root); e != nil {
		return Node{}, false, e
	}
	after, e := readState(root)
	if e != nil {
		return Node{}, false, e
	}
	if generation != after {
		return Node{}, false, ErrRevisionConflict
	}
	return node, found, nil
}

func lookupZIPBytes(ctx context.Context, f *zip.File, limit int64) ([]byte, error) {
	if f == nil || f.UncompressedSize64 > uint64(limit) {
		return nil, errors.New("missing or oversized lookup entry")
	}
	r, e := f.Open()
	if e != nil {
		return nil, e
	}
	defer r.Close()
	return readExactEntry(ctx, r, int64(f.UncompressedSize64))
}

// LookupArchiveRecord supports both legacy and packed native ZIP containers.
// Version 3 selects one block via the declared sorted range index and
// checks that block. Unread ranges are not independently proven. For v2
// it streams all bounded blocks and examines record IDs,
// decoding the selected record fully; no source/asset payload is inflated. Duplicate
// IDs of the selected record, malformed block lengths and count mismatches
// are rejected. Unrelated node semantics are not validated.
func LookupArchiveRecord(ctx context.Context, source io.ReaderAt, size int64, id string) (Node, bool, error) {
	if e := ctx.Err(); e != nil {
		return Node{}, false, e
	}
	if !validID(id) || size < 0 || size > maxArchiveBytes {
		return Node{}, false, errors.New("invalid lookup identity or archive size")
	}
	z, e := zip.NewReader(source, size)
	if e != nil {
		return Node{}, false, e
	}
	if len(z.File) > maxEntries {
		return Node{}, false, errors.New("archive entry count limit")
	}
	index, e := readArchiveIndex(ctx, z.File)
	if e != nil {
		return Node{}, false, e
	}
	entries := make(map[string]*zip.File, len(z.File))
	blocks := map[string]bool{}
	if index != nil {
		for i := 0; i < index.BlockCount; i++ {
			blocks[packedBlockName(i)] = true
		}
	}
	var total uint64
	for _, f := range z.File {
		if e = ctx.Err(); e != nil {
			return Node{}, false, e
		}
		if !f.Mode().IsRegular() || (f.Method != zip.Store && f.Method != zip.Deflate) || entries[f.Name] != nil {
			return Node{}, false, errors.New("invalid or duplicate native archive entry")
		}
		var limit int64
		switch {
		case f.Name == packedIndexName:
			limit = maxPackedIndexBytes
		case index != nil && blocks[f.Name]:
			limit = packedBlockBytes
		default:
			if index != nil && strings.HasPrefix(f.Name, "nodes/") {
				return Node{}, false, errors.New("mixed legacy and packed node entries")
			}
			limit, e = entryLimit(f.Name)
			if e != nil {
				return Node{}, false, e
			}
		}
		if f.UncompressedSize64 > uint64(limit) || f.UncompressedSize64 > uint64(maxArchiveBytes)-total {
			return Node{}, false, errors.New("native entry size budget exceeded")
		}
		total += f.UncompressedSize64
		entries[f.Name] = f
	}
	data, e := lookupZIPBytes(ctx, entries["manifest.json"], maxJSONBytes)
	if e != nil {
		return Node{}, false, e
	}
	manifest, e := parseLookupManifest(data)
	if e != nil {
		return Node{}, false, e
	}
	if index == nil {
		f := entries[recordPath(id)]
		if f == nil {
			return Node{}, false, nil
		}
		data, e = lookupZIPBytes(ctx, f, maxJSONBytes)
		if e != nil {
			return Node{}, false, e
		}
		n, e := parseLookupNode(data, id, manifest)
		return n, e == nil, e
	}
	var result Node
	found, count := false, 0
	limit := MaxNodes
	if manifest.Compatibility != nil {
		limit = 400001
	}
	if index.NodeCount > limit {
		return Node{}, false, errors.New("native node budget exceeded")
	}
	// All declared block members and advertised lengths must be present.
	for i := 0; i < index.BlockCount; i++ {
		f := entries[packedBlockName(i)]
		if f == nil || f.UncompressedSize64 < 4 {
			return Node{}, false, errors.New("missing or empty packed block")
		}
		if r := index.rangeAt(i); r != nil && f.UncompressedSize64 != uint64(r.Bytes) {
			return Node{}, false, errors.New("indexed block length mismatch")
		}
	}
	if index.ArchiveVersion == 3 {
		at := index.blockForID(id)
		if at < 0 {
			return Node{}, false, nil
		}
		data, e := lookupZIPBytes(ctx, entries[packedBlockName(at)], packedBlockBytes)
		if e != nil {
			return Node{}, false, e
		}
		e = walkPackedRecords(ctx, data, index.rangeAt(at), func(raw []byte, key string) error {
			if key != id {
				return nil
			}
			var err error
			result, err = parseLookupNode(raw, id, manifest)
			found = err == nil
			return err
		})
		if e != nil {
			return Node{}, false, e
		}
		return result, found, nil
	}
	for i := 0; i < index.BlockCount; i++ {
		if e = ctx.Err(); e != nil {
			return Node{}, false, e
		}
		data, e = lookupZIPBytes(ctx, entries[packedBlockName(i)], packedBlockBytes)
		if e != nil {
			return Node{}, false, e
		}
		if len(data) < 4 {
			return Node{}, false, errors.New("empty packed block")
		}
		for len(data) > 0 {
			if e = ctx.Err(); e != nil {
				return Node{}, false, e
			}
			if len(data) < 4 {
				return Node{}, false, errors.New("truncated packed record")
			}
			length := int(binary.LittleEndian.Uint32(data[:4]))
			data = data[4:]
			if length < 1 || length > maxJSONBytes || length > len(data) {
				return Node{}, false, errors.New("invalid packed record length")
			}
			raw := data[:length]
			data = data[length:]
			count++
			if count > index.NodeCount {
				return Node{}, false, errors.New("excess packed records")
			}
			// Parse JSON rather than assuming a particular byte prefix, field order,
			// or whitespace. Unknown properties on the selected node are rejected.
			var key struct {
				ID string `json:"id"`
			}
			if e = json.Unmarshal(raw, &key); e != nil {
				return Node{}, false, e
			}
			if !validID(key.ID) {
				return Node{}, false, errors.New("invalid packed node identity")
			}
			if key.ID != id {
				continue
			}
			if found {
				return Node{}, false, fmt.Errorf("duplicate selected node %s", id)
			}
			result, e = parseLookupNode(raw, id, manifest)
			if e != nil {
				return Node{}, false, e
			}
			found = true
		}
	}
	if count != index.NodeCount {
		return Node{}, false, errors.New("packed archive node count mismatch")
	}
	return result, found, nil
}
