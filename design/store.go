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
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

const maxJSONBytes = 4 << 20
const maxArchiveBytes = int64(2 << 30)
const maxEntries = 500000

func recordPath(id string) string        { return "nodes/" + id[:2] + "/" + id + ".json" }
func compatibilityPath(id string) string { return "extensions/fig/" + id[:2] + "/" + id }
func assetPath(id string) string         { return "assets/sha256/" + id[:2] + "/" + id }
func (d *Document) entries(ctx context.Context, emit func(string, []byte) error) error {
	if e := d.Validate(ctx); e != nil {
		return e
	}
	m, e := canonical(d.manifest)
	if e != nil {
		return e
	}
	// Manifest is written last in the directory implementation, so an
	// interrupted initial publication is not mistaken for a readable store.
	ids := make([]string, 0, len(d.nodes))
	for id := range d.nodes {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	for _, id := range ids {
		if e := ctx.Err(); e != nil {
			return e
		}
		b, e := canonical(d.nodes[id])
		if e != nil {
			return e
		}
		if len(b) > maxJSONBytes {
			return errors.New("node record too large")
		}
		if e = emit(recordPath(id), b); e != nil {
			return e
		}
	}
	assets := make([]string, 0, len(d.assets))
	for id := range d.assets {
		assets = append(assets, id)
	}
	slices.Sort(assets)
	for _, id := range assets {
		if e := ctx.Err(); e != nil {
			return e
		}
		if e := emit(assetPath(id), d.assets[id]); e != nil {
			return e
		}
	}
	for _, id := range keys(d.compatibilityObjects) {
		if e := ctx.Err(); e != nil {
			return e
		}
		if e := emit(compatibilityPath(id), d.compatibilityObjects[id]); e != nil {
			return e
		}
	}
	return emit("manifest.json", m)
}

// WriteArchive writes deterministic entries with no variable ZIP timestamps.
// The caller publishes the output only after success.
func (d *Document) WriteArchive(ctx context.Context, w io.Writer) error {
	if len(d.nodes) >= packedArchiveThreshold {
		return d.writePackedArchive(ctx, w)
	}
	return d.WriteLegacyArchive(ctx, w)
}

// WriteLegacyArchive emits one ZIP entry per logical node, for older readers.
func (d *Document) WriteLegacyArchive(ctx context.Context, w io.Writer) error {
	z := zip.NewWriter(w)
	e := d.entries(ctx, func(name string, b []byte) error {
		h := &zip.FileHeader{Name: name, Method: zip.Deflate}
		if strings.HasPrefix(name, "assets/") {
			h.Method = zip.Store
		}
		h.SetMode(0600)
		f, e := z.CreateHeader(h)
		if e != nil {
			return e
		}
		_, e = f.Write(b)
		return e
	})
	if e != nil {
		_ = z.Close()
		return e
	}
	return z.Close()
}

// SaveDirectory creates a fresh private directory and publishes its manifest
// only after all records/assets are complete. Existing paths are never replaced.
// Incremental in-place transactions are a separate contract.
func (d *Document) SaveDirectory(ctx context.Context, dest string) error {
	if e := os.Mkdir(dest, 0700); e != nil {
		return e
	}
	complete := false
	defer func() {
		if !complete {
			_ = os.RemoveAll(dest)
		}
	}()
	e := d.entries(ctx, func(name string, b []byte) error {
		p := filepath.Join(dest, filepath.FromSlash(name))
		if e := os.MkdirAll(filepath.Dir(p), 0700); e != nil {
			return e
		}
		f, e := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if e != nil {
			return e
		}
		_, e = f.Write(b)
		if e != nil {
			f.Close()
			return e
		}
		if e = f.Close(); e != nil {
			return e
		}
		return nil
	})
	if e != nil {
		return e
	}
	complete = true
	return nil
}

type loader struct {
	doc      *Document
	seen     map[string]bool
	total    int64
	manifest bool
}

func newLoader() *loader {
	return &loader{doc: &Document{children: &childCache{}, nodes: map[string]Node{}, assets: map[string][]byte{}, compatibilityObjects: map[string][]byte{}}, seen: map[string]bool{}}
}
func entryLimit(name string) (int64, error) {
	if name == "manifest.json" {
		return maxJSONBytes, nil
	}
	parts := strings.Split(name, "/")
	if len(parts) == 3 && parts[0] == "nodes" && strings.HasSuffix(parts[2], ".json") {
		id := strings.TrimSuffix(parts[2], ".json")
		if validID(id) && parts[1] == id[:2] {
			return maxJSONBytes, nil
		}
	}
	if len(parts) == 4 && parts[0] == "assets" && parts[1] == "sha256" && validHex(parts[3], 64) && parts[2] == parts[3][:2] {
		return MaxAssetBytes, nil
	}
	if len(parts) == 4 && parts[0] == "extensions" && parts[1] == "fig" && validHex(parts[3], 64) && parts[2] == parts[3][:2] {
		return MaxCompatibilityObject, nil
	}
	return 0, fmt.Errorf("invalid native entry %q", name)
}

// readExactEntry reads the validated declared length once and still checks
// EOF and checksum errors, including errors returned with the final bytes.
func readExactEntry(ctx context.Context, r io.Reader, size int64) ([]byte, error) {
	if size < 0 || size > maxArchiveBytes {
		return nil, errors.New("entry length exceeds limit")
	}
	data := make([]byte, int(size))
	offset, empty := 0, 0
	for offset < len(data) {
		if e := ctx.Err(); e != nil {
			return nil, e
		}
		n, e := r.Read(data[offset:])
		offset += n
		if e != nil {
			if e == io.EOF && offset == len(data) {
				return data, nil
			}
			if e == io.EOF {
				return nil, io.ErrUnexpectedEOF
			}
			return nil, e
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
	for range 100 {
		if e := ctx.Err(); e != nil {
			return nil, e
		}
		n, e := r.Read(extra[:])
		if n != 0 {
			return nil, errors.New("entry length mismatch")
		}
		if e == io.EOF {
			return data, nil
		}
		if e != nil {
			return nil, e
		}
	}
	return nil, io.ErrNoProgress
}
func (l *loader) add(ctx context.Context, name string, size int64, r io.Reader) error {
	if e := ctx.Err(); e != nil {
		return e
	}
	limit, e := entryLimit(name)
	if e != nil {
		return e
	}
	if size < 0 || size > limit || l.total+size > maxArchiveBytes || len(l.seen) >= maxEntries || l.seen[name] {
		return errors.New("entry size/count/duplicate limit")
	}
	b, e := readExactEntry(ctx, r, size)
	if e != nil {
		return e
	}
	if int64(len(b)) != size {
		return errors.New("entry length mismatch")
	}
	l.total += size
	l.seen[name] = true
	switch {
	case name == "manifest.json":
		if e = json.Unmarshal(b, &l.doc.manifest, json.RejectUnknownMembers(true)); e != nil {
			return e
		}
		l.manifest = true
	case strings.HasPrefix(name, "nodes/"):
		var n Node
		if e = json.Unmarshal(b, &n, json.RejectUnknownMembers(true)); e != nil {
			return e
		}
		if !validID(n.ID) || recordPath(n.ID) != name {
			return errors.New("record path/id mismatch")
		}
		l.doc.nodes[n.ID] = n
	case strings.HasPrefix(name, "assets/"):
		l.doc.assets[path.Base(name)] = b
	case strings.HasPrefix(name, "extensions/fig/"):
		l.doc.compatibilityObjects[path.Base(name)] = b
	}
	return nil
}
func (l *loader) finish(ctx context.Context) (*Document, error) {
	if !l.manifest {
		return nil, errors.New("native manifest missing")
	}
	if e := l.doc.Validate(ctx); e != nil {
		return nil, e
	}
	return l.doc, nil
}
func OpenArchive(ctx context.Context, source io.ReaderAt, size int64) (*Document, error) {
	if size < 0 || size > maxArchiveBytes {
		return nil, errors.New("archive size limit")
	}
	z, e := zip.NewReader(source, size)
	if e != nil {
		return nil, e
	}
	if len(z.File) > maxEntries {
		return nil, errors.New("archive entry count limit")
	}
	for _, f := range z.File {
		if !f.Mode().IsRegular() || f.UncompressedSize64 > uint64(maxArchiveBytes) || (f.Method != zip.Store && f.Method != zip.Deflate) {
			return nil, errors.New("invalid native archive entry")
		}
	}
	index, e := readArchiveIndex(ctx, z.File)
	if e != nil {
		return nil, e
	}
	l := newLoader()
	blocks := map[string]bool{}
	blockNumbers := map[string]int{}
	if index != nil {
		l.doc.nodes = make(map[string]Node, min(index.NodeCount, 65536))
		for i := 0; i < index.BlockCount; i++ {
			blocks[packedBlockName(i)] = false
			blockNumbers[packedBlockName(i)] = i
		}
	}
	for _, f := range z.File {
		if e := ctx.Err(); e != nil {
			return nil, e
		}
		if f.Name == packedIndexName {
			if l.total+int64(f.UncompressedSize64) > maxArchiveBytes {
				return nil, errors.New("archive expanded byte limit")
			}
			l.total += int64(f.UncompressedSize64)
			continue
		}
		if index != nil {
			if strings.HasPrefix(f.Name, "nodes/") {
				return nil, errors.New("mixed legacy and packed node entries")
			}
			if seen, expected := blocks[f.Name]; expected {
				if seen {
					return nil, errors.New("duplicate packed block")
				}
				r, e := f.Open()
				if e != nil {
					return nil, e
				}
				e = l.addPackedBlock(ctx, f.Name, int64(f.UncompressedSize64), r, index.NodeCount, index.rangeAt(blockNumbers[f.Name]))
				r.Close()
				if e != nil {
					return nil, e
				}
				blocks[f.Name] = true
				continue
			}
		}
		if _, e = entryLimit(f.Name); e != nil {
			return nil, e
		}
		r, e := f.Open()
		if e != nil {
			return nil, e
		}
		e = l.add(ctx, f.Name, int64(f.UncompressedSize64), r)
		r.Close()
		if e != nil {
			return nil, e
		}
	}
	if index != nil {
		if len(l.doc.nodes) != index.NodeCount {
			return nil, errors.New("packed archive node count mismatch")
		}
		for _, seen := range blocks {
			if !seen {
				return nil, errors.New("missing packed block")
			}
		}
	}

	return l.finish(ctx)
}
func OpenDirectory(ctx context.Context, root string) (*Document, error) {
	return openDirectory(ctx, root, false)
}

func openDirectory(ctx context.Context, root string, allowTxn bool) (*Document, error) {
	rootInfo, e := os.Lstat(root)
	if e != nil {
		return nil, e
	}
	if !rootInfo.IsDir() || rootInfo.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("native root must be a real directory")
	}
	// Use os.Root to confine opens even if a directory entry is concurrently
	// changed after WalkDir. Symbolic links are rejected as stored entries.
	rooted, e := os.OpenRoot(root)
	if e != nil {
		return nil, e
	}
	defer rooted.Close()
	if !allowTxn {
		if e := busy(rooted); e != nil {
			return nil, e
		}
	}
	generation, e := readState(rooted)
	if e != nil {
		return nil, e
	}
	l := newLoader()
	e = fs.WalkDir(rooted.FS(), ".", func(name string, entry fs.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if e = ctx.Err(); e != nil {
			return e
		}
		if name == txnDir {
			if !allowTxn {
				return ErrBusy
			}
			if !entry.IsDir() {
				return errors.New("invalid transaction marker")
			}
			return fs.SkipDir
		}
		if name == stateFile {
			if !entry.Type().IsRegular() {
				return errors.New("invalid directory generation file")
			}
			return nil
		}
		// Git metadata is not part of the design's canonical representation.
		if name == ".git" {
			if entry.IsDir() {
				return fs.SkipDir
			}
			if entry.Type().IsRegular() {
				return nil
			}
			return errors.New("invalid Git metadata")
		}
		if name == ".gitignore" || name == ".gitattributes" {
			if !entry.Type().IsRegular() {
				return errors.New("invalid Git metadata")
			}
			return nil
		}
		if entry.Type()&fs.ModeSymlink != 0 {
			return errors.New("native symlink not allowed")
		}
		if entry.IsDir() {
			if name == "extensions" || name == "extensions/fig" || strings.HasPrefix(name, "extensions/fig/") && len(strings.Split(name, "/")) == 3 {
				return nil
			}
			if name == "." || name == "nodes" || name == "assets" || name == "assets/sha256" || strings.HasPrefix(name, "nodes/") && len(strings.Split(name, "/")) == 2 || strings.HasPrefix(name, "assets/sha256/") && len(strings.Split(name, "/")) == 3 {
				return nil
			}
			return fmt.Errorf("unexpected directory %q", name)
		}
		if !entry.Type().IsRegular() {
			return errors.New("non-regular native entry")
		}
		info, e := entry.Info()
		if e != nil {
			return e
		}
		f, e := rooted.Open(name)
		if e != nil {
			return e
		}
		defer f.Close()
		return l.add(ctx, name, info.Size(), f)
	})
	if e != nil {
		return nil, e
	}
	if !allowTxn {
		if e = busy(rooted); e != nil {
			return nil, e
		}
		after, e := readState(rooted)
		if e != nil {
			return nil, e
		}
		if after != generation {
			return nil, ErrRevisionConflict
		}
	}
	return l.finish(ctx)
}
func OpenPath(ctx context.Context, name string) (*Document, error) {
	info, e := os.Lstat(name)
	if e != nil {
		return nil, e
	}
	if info.IsDir() {
		return OpenDirectory(ctx, name)
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("native input must be regular file/directory")
	}
	f, e := os.Open(name)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	return OpenArchive(ctx, f, info.Size())
}

// Revision is the canonical logical record/asset digest, independent of ZIP
// compression metadata. The source has already been validated by the loader.
func (d *Document) Revision(ctx context.Context) (string, error) {
	h := sha256.New()
	e := d.entries(ctx, func(name string, b []byte) error {
		if e := ctx.Err(); e != nil {
			return e
		}
		var size [8]byte
		binary.LittleEndian.PutUint64(size[:], uint64(len(name)))
		h.Write(size[:])
		h.Write([]byte(name))
		binary.LittleEndian.PutUint64(size[:], uint64(len(b)))
		h.Write(size[:])
		if strings.HasPrefix(name, "assets/") || strings.HasPrefix(name, "extensions/fig/") {
			h.Write([]byte(path.Base(name)))
		} else {
			h.Write(b)
		}
		return nil
	})
	if e != nil {
		return "", e
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
