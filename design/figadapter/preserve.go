package figadapter

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"math"
	"reflect"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/godeps/gofig/codec"
	"github.com/godeps/gofig/codec/kiwi"
	"github.com/godeps/gofig/design"
)

const fragmentBytes = 4 << 20

type fragmentRef struct {
	Bytes   int64    `json:"bytes"`
	Digests []string `json:"digests"`
}
type memberRef struct {
	Name      string      `json:"name"`
	Directory bool        `json:"directory,omitempty"`
	Data      fragmentRef `json:"data"`
}
type sourceDescriptor struct {
	SourceSHA   string        `json:"sourceSha256"`
	Kind        codec.Kind    `json:"kind"`
	Version     uint32        `json:"version"`
	Schema      fragmentRef   `json:"schema"`
	Skeleton    fragmentRef   `json:"skeleton"`
	Records     fragmentRef   `json:"records"`
	RecordCount int           `json:"recordCount"`
	Extra       []fragmentRef `json:"extra"`
	Members     []memberRef   `json:"members"`
	ZIP         bool          `json:"zip"`
	Comment     string        `json:"comment,omitempty"`
}
type fragments struct {
	objects map[string][]byte
	total   int64
}
type chunkWriter struct {
	dst    *fragments
	buffer []byte
	ref    fragmentRef
}

func (w *chunkWriter) flush() error {
	if len(w.buffer) == 0 {
		return nil
	}
	hash := sha256.Sum256(w.buffer)
	key := hex.EncodeToString(hash[:])
	if _, ok := w.dst.objects[key]; !ok {
		w.dst.total += int64(len(w.buffer))
		if w.dst.total > design.MaxCompatibilityBytes {
			return errors.New("compatibility source budget exceeded")
		}
		w.dst.objects[key] = bytes.Clone(w.buffer)
	}
	w.ref.Digests = append(w.ref.Digests, key)
	w.buffer = w.buffer[:0]
	return nil
}
func (w *chunkWriter) Write(p []byte) (int, error) {
	size := len(p)
	for len(p) > 0 {
		count := min(fragmentBytes-len(w.buffer), len(p))
		w.buffer = append(w.buffer, p[:count]...)
		p = p[count:]
		w.ref.Bytes += int64(count)
		if w.ref.Bytes > design.MaxCompatibilityBytes {
			return 0, errors.New("fragment stream exceeds budget")
		}
		if len(w.buffer) == fragmentBytes {
			if e := w.flush(); e != nil {
				return 0, e
			}
		}
	}
	return size, nil
}
func (f *fragments) blob(data []byte) (fragmentRef, error) {
	w := chunkWriter{dst: f}
	if _, e := w.Write(data); e != nil {
		return fragmentRef{}, e
	}
	if e := w.flush(); e != nil {
		return fragmentRef{}, e
	}
	return w.ref, nil
}
func (f *fragments) capture(ctx context.Context, p codec.SourceParts, sha string) (sourceDescriptor, error) {
	d := sourceDescriptor{SourceSHA: sha, Kind: p.Kind, Version: p.Version, RecordCount: len(p.Records), ZIP: p.ZIP, Comment: p.Comment}
	var e error
	if d.Schema, e = f.blob(p.SchemaDeflated); e != nil {
		return d, e
	}
	if d.Skeleton, e = f.blob(p.Skeleton); e != nil {
		return d, e
	}
	w := chunkWriter{dst: f}
	for _, record := range p.Records {
		if e := ctx.Err(); e != nil {
			return d, e
		}
		var prefix [4]byte
		binary.LittleEndian.PutUint32(prefix[:], uint32(len(record)))
		if _, e = w.Write(prefix[:]); e != nil {
			return d, e
		}
		if _, e = w.Write(record); e != nil {
			return d, e
		}
	}
	if e = w.flush(); e != nil {
		return d, e
	}
	d.Records = w.ref
	for _, raw := range p.ExtraChunks {
		r, e := f.blob(raw)
		if e != nil {
			return d, e
		}
		d.Extra = append(d.Extra, r)
	}
	for _, member := range p.Members {
		if e := ctx.Err(); e != nil {
			return d, e
		}
		r, e := f.blob(member.Data)
		if e != nil {
			return d, e
		}
		d.Members = append(d.Members, memberRef{Name: member.Name, Directory: member.Directory, Data: r})
	}
	return d, nil
}

type fragmentReader struct {
	open  func(string) (io.Reader, int64, bool)
	count int
	used  map[string]bool
	total int64
}

func (r *fragmentReader) reader(ref fragmentRef, maxBytes int64) (io.Reader, error) {
	if ref.Bytes < 0 || ref.Bytes > maxBytes || len(ref.Digests) > 1+int(maxBytes/fragmentBytes) {
		return nil, errors.New("invalid fragment reference")
	}
	var count int64
	readers := make([]io.Reader, 0, len(ref.Digests))
	for i, key := range ref.Digests {
		reader, size, ok := r.open(key)
		if !ok || size == 0 || size > fragmentBytes || i+1 < len(ref.Digests) && size != fragmentBytes {
			return nil, errors.New("missing or malformed fragment")
		}
		count += size
		r.used[key] = true
		readers = append(readers, reader)
	}
	if count != ref.Bytes {
		return nil, errors.New("fragment length mismatch")
	}
	r.total += count
	if r.total > design.MaxCompatibilityBytes {
		return nil, errors.New("expanded source budget exceeded")
	}
	return io.MultiReader(readers...), nil
}
func (r *fragmentReader) blob(ref fragmentRef, max int64) ([]byte, error) {
	rd, e := r.reader(ref, max)
	if e != nil {
		return nil, e
	}
	b := make([]byte, int(ref.Bytes))
	_, e = io.ReadFull(rd, b)
	return b, e
}
func reconstruct(ctx context.Context, d sourceDescriptor, objectCount int, open func(string) (io.Reader, int64, bool)) (codec.SourceParts, error) {
	p := codec.SourceParts{Kind: d.Kind, Version: d.Version, ZIP: d.ZIP, Comment: d.Comment}
	r := fragmentReader{open: open, count: objectCount, used: map[string]bool{}}
	var e error
	if len(d.SourceSHA) != 64 || d.RecordCount < 1 || d.RecordCount > kiwi.MaxNodeRecords || len(d.Members) > 100000 || len(d.Extra) > 100000 {
		return p, errors.New("invalid FIG source descriptor")
	}
	if _, e = hex.DecodeString(d.SourceSHA); e != nil {
		return p, e
	}
	if p.SchemaDeflated, e = r.blob(d.Schema, 16<<20); e != nil {
		return p, e
	}
	if p.Skeleton, e = r.blob(d.Skeleton, 512<<20); e != nil {
		return p, e
	}
	rd, e := r.reader(d.Records, 516<<20)
	if e != nil {
		return p, e
	}
	p.Records = make([][]byte, 0, d.RecordCount)
	remaining := d.Records.Bytes
	for range d.RecordCount {
		if e := ctx.Err(); e != nil {
			return p, e
		}
		var prefix [4]byte
		if _, e = io.ReadFull(rd, prefix[:]); e != nil {
			return p, e
		}
		remaining -= 4
		n := int64(binary.LittleEndian.Uint32(prefix[:]))
		if n < 1 || n > remaining || n > 512<<20 {
			return p, errors.New("invalid source record length")
		}
		data := make([]byte, int(n))
		if _, e = io.ReadFull(rd, data); e != nil {
			return p, e
		}
		remaining -= n
		p.Records = append(p.Records, data)
	}
	if remaining != 0 {
		return p, errors.New("trailing source records")
	}
	for _, ref := range d.Extra {
		b, e := r.blob(ref, 512<<20)
		if e != nil {
			return p, e
		}
		p.ExtraChunks = append(p.ExtraChunks, b)
	}
	for _, m := range d.Members {
		if e := ctx.Err(); e != nil {
			return p, e
		}
		b, e := r.blob(m.Data, 512<<20)
		if e != nil {
			return p, e
		}
		p.Members = append(p.Members, codec.SourceMember{Name: m.Name, Directory: m.Directory, Data: b})
	}
	if len(r.used) != r.count {
		return p, errors.New("unreferenced source fragments")
	}
	return p, nil
}
func boundedName(name string) string {
	if len(name) <= 4096 {
		return name
	}
	name = name[:4096]
	for !utf8.ValidString(name) {
		name = name[:len(name)-1]
	}
	return name
}
func coord(v float32, dimension bool) float32 {
	if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) || dimension && v < 0 {
		return 0
	}
	return v
}
func projection(ctx context.Context, source *codec.Document, fingerprint string) ([]design.Node, map[string]codec.ID, error) {
	ids := source.Nodes()
	order := make(map[codec.ID]int64, len(ids))
	mapping := make(map[string]codec.ID, len(ids))
	for _, id := range ids {
		if e := ctx.Err(); e != nil {
			return nil, nil, e
		}
		n, ok := source.Node(id)
		if !ok {
			return nil, nil, errors.New("source node missing")
		}
		for i, c := range n.Children {
			order[c] = int64(i)
		}
	}
	root := source.Root()
	detached := identity(fingerprint + ":detached")
	hasDetached := false
	rows := make([]design.Node, 0, len(ids))
	for i, id := range ids {
		if e := ctx.Err(); e != nil {
			return nil, nil, e
		}
		if id == root {
			continue
		}
		src, ok := source.Node(id)
		if !ok {
			return nil, nil, errors.New("source node missing")
		}
		key := identity(fingerprint + ":" + id.String())
		parent := ""
		kind := "FIG_RECORD"
		if src.Kind == "CANVAS" && src.HasParent && src.Parent == root {
			kind = "PAGE"
		} else {
			if src.HasParent && source.HasNode(src.Parent) && src.Parent != root {
				parent = identity(fingerprint + ":" + src.Parent.String())
			} else {
				parent = detached
				hasDetached = true
			}
			switch src.Kind {
			case "FRAME", "GROUP", "RECTANGLE", "ELLIPSE":
				kind = src.Kind
			case "TEXT":
				if src.FontFamily != "" && src.FontStyle != "" && src.FontSize > 0 && src.FontSize <= 2048 && len(src.Text) <= 1<<20 && utf8.ValidString(src.Text) && !strings.ContainsRune(src.Text, 0) {
					kind = "TEXT"
				}
			}
		}
		position, ok := order[id]
		if !ok {
			position = int64(len(ids) + i)
		}
		meta, e := json.Marshal(map[string]any{"id": id.String(), "kind": src.Kind, "internal": src.Internal}, json.Deterministic(true))
		if e != nil {
			return nil, nil, e
		}
		row := design.Node{ID: key, Type: kind, Name: boundedName(src.Name), Parent: parent, Order: position, Extensions: map[string]jsontext.Value{"figOrigin": meta}}
		if kind != "PAGE" {
			row.X, row.Y, row.Width, row.Height = coord(src.Transform[2], false), coord(src.Transform[5], false), coord(src.Width, true), coord(src.Height, true)
		}
		if kind == "TEXT" {
			row.Text, row.Font, row.FontStyle, row.FontSize = src.Text, src.FontFamily, src.FontStyle, src.FontSize
		}
		rows = append(rows, row)
		mapping[key] = id
	}
	if hasDetached {
		rows = append(rows, design.Node{ID: detached, Type: "PAGE", Name: "Detached FIG records", Order: int64(len(ids) * 2), Extensions: map[string]jsontext.Value{"figSynthetic": jsontext.Value("true")}})
	}
	return rows, mapping, nil
}

// ImportPreserving retains every source record and archive member while
// exposing a conservative editable native projection.
func ImportPreserving(ctx context.Context, source *codec.Document, fingerprint string) (*design.Document, Report, error) {
	report := Report{Losses: []Loss{}, IDMapping: map[string]string{}, SourcePreserved: true, EditScope: "source-backed names, supported text, basic geometry/paint and new native layers; advanced source fields preserved"}
	if len(fingerprint) != 64 {
		return nil, report, errors.New("source fingerprint required")
	}
	p, e := source.CaptureSourceParts(ctx)
	if e != nil {
		return nil, report, e
	}
	rows, mapping, e := projection(ctx, source, fingerprint)
	if e != nil {
		return nil, report, e
	}
	f := fragments{objects: map[string][]byte{}}
	desc, e := f.capture(ctx, p, fingerprint)
	if e != nil {
		return nil, report, e
	}
	data, e := json.Marshal(desc, json.Deterministic(true))
	if e != nil {
		return nil, report, e
	}
	ids := make([]string, 0, len(f.objects))
	for k := range f.objects {
		ids = append(ids, k)
	}
	slices.Sort(ids)
	native, e := design.FromCompatibilityRecords(ctx, identity(fingerprint), rows, design.Compatibility{Format: design.CompatibilityFormat, Descriptor: data, Digests: ids}, f.objects)
	if e != nil {
		return nil, report, e
	}
	report.SourceRecordCount = len(p.Records)
	report.ProjectedNodeCount = len(rows)
	// Large documents use query by ID rather than emitting an unbounded map.
	keys := make([]string, 0, len(mapping))
	for id := range mapping {
		keys = append(keys, id)
	}
	slices.Sort(keys)
	for i, key := range keys {
		if i >= 1024 {
			report.MappingTruncated = true
			break
		}
		report.IDMapping[mapping[key].String()] = key
	}
	return native, report, nil
}

// projectPreserving rebuilds the original source and applies only verified
// changes in the semantic projection. No original FIG file is embedded.
func projectPreserving(ctx context.Context, doc *design.Document) (*codec.Document, Report, error) {
	report := Report{Losses: []Loss{}, IDMapping: map[string]string{}, SourcePreserved: true, EditScope: "source-backed names, supported text, basic geometry/paint and new native layers; advanced source fields preserved"}
	compat := doc.Metadata().Compatibility
	if compat == nil {
		return nil, report, errors.New("missing FIG compatibility descriptor")
	}
	var desc sourceDescriptor
	if e := json.Unmarshal(compat.Descriptor, &desc, json.RejectUnknownMembers(true)); e != nil {
		return nil, report, e
	}
	if doc.Metadata().DocumentID != identity(desc.SourceSHA) {
		return nil, report, errors.New("source document identity mismatch")
	}
	parts, e := reconstruct(ctx, desc, len(compat.Digests), doc.OpenCompatibilityObject)
	if e != nil {
		return nil, report, e
	}
	source, e := codec.OpenSourceParts(ctx, parts)
	if e != nil {
		return nil, report, e
	}

	expected, mapping, e := projection(ctx, source, desc.SourceSHA)
	if e != nil {
		return nil, report, e
	}
	originals := make(map[string]bool, len(expected))
	type change struct {
		before, after design.Node
		id            codec.ID
	}
	var edits []change
	for _, old := range expected {
		if e := ctx.Err(); e != nil {
			return nil, report, e
		}
		originals[old.ID] = true
		next, ok := doc.Node(old.ID)
		if !ok {
			return nil, report, errors.New("deletion of an imported record is not supported")
		}
		if reflect.DeepEqual(old, next) {
			continue
		}
		id, real := mapping[old.ID]
		if !real {
			return nil, report, errors.New("synthetic source page cannot be edited")
		}
		allowed := old
		allowed.Name = next.Name
		if old.Type != "PAGE" && old.Type != "FIG_RECORD" {
			allowed.X, allowed.Y, allowed.Width, allowed.Height = next.X, next.Y, next.Width, next.Height
			allowed.Fill, allowed.Image = next.Fill, next.Image
		}
		if old.Type == "TEXT" {
			allowed.Text, allowed.FontSize = next.Text, next.FontSize
		}
		if !reflect.DeepEqual(allowed, next) {
			return nil, report, fmt.Errorf("unsupported source-backed field change on %s", old.ID)
		}
		edits = append(edits, change{old, next, id})
	}
	// Source is a newly reconstructed private model. Nothing is published until
	// all changes and the projection consistency checks succeed.
	for _, edit := range edits {
		if e := ctx.Err(); e != nil {
			return nil, report, e
		}
		a, b, id := edit.before, edit.after, edit.id
		if a.Name != b.Name {
			if e = source.Rename(ctx, id, b.Name); e != nil {
				return nil, report, e
			}
		}
		if a.Text != b.Text {
			if e = source.SetText(ctx, id, b.Text); e != nil {
				return nil, report, e
			}
		}
		if a.FontSize != b.FontSize {
			size := b.FontSize
			if e = source.SetTextTypography(ctx, id, &size, nil); e != nil {
				return nil, report, e
			}
		}
		geom := codec.GeometryChange{}
		if a.X != b.X {
			geom.X = &b.X
		}
		if a.Y != b.Y {
			geom.Y = &b.Y
		}
		if a.Width != b.Width {
			geom.Width = &b.Width
		}
		if a.Height != b.Height {
			geom.Height = &b.Height
		}
		if geom.X != nil || geom.Y != nil || geom.Width != nil || geom.Height != nil {
			if e = source.SetGeometry(ctx, id, geom); e != nil {
				return nil, report, e
			}
		}
		if b.Fill != nil {
			if e = source.SetSolidFill(ctx, id, codec.Color{R: b.Fill.R, G: b.Fill.G, B: b.Fill.B, A: b.Fill.A}); e != nil {
				return nil, report, e
			}
		}
		if b.Image != "" {
			bitmap, ok := doc.Asset(b.Image)
			if !ok {
				return nil, report, errors.New("native image missing")
			}
			if e = source.SetImageFill(ctx, id, bitmap); e != nil {
				return nil, report, e
			}
		}
	}
	if doc.NodeCount() > len(expected) {
		index := doc.ChildIndex()
		var walk func(string) error
		walk = func(parent string) error {
			for _, n := range index[parent] {
				if e := ctx.Err(); e != nil {
					return e
				}
				if !originals[n.ID] {
					if len(n.Extensions) != 0 {
						return errors.New("new node has unsupported source metadata")
					}
					var id codec.ID
					if n.Type == "PAGE" && parent == "" {
						id, e = source.AddPage(ctx, n.Name)
					} else {
						p, ok := mapping[parent]
						if !ok {
							return errors.New("new layer parent has no source identity")
						}
						spec := codec.LayerSpec{Parent: p, Kind: n.Type, Name: n.Name, Bounds: codec.Bounds{X: n.X, Y: n.Y, Width: n.Width, Height: n.Height}, Text: n.Text, FontFamily: n.Font, FontStyle: n.FontStyle, FontSize: n.FontSize}
						if n.Fill != nil {
							spec.Solid = &codec.Color{R: n.Fill.R, G: n.Fill.G, B: n.Fill.B, A: n.Fill.A}
						}
						if n.Image != "" {
							var ok bool
							spec.Image, ok = doc.Asset(n.Image)
							if !ok {
								return errors.New("native image missing")
							}
						}
						id, e = source.AddLayer(ctx, spec)
					}
					if e != nil {
						return e
					}
					mapping[n.ID] = id
				}
				if e := walk(n.ID); e != nil {
					return e
				}
			}
			return nil
		}
		if e = walk(""); e != nil {
			return nil, report, e
		}
	}
	// Reconcile explicit values against the actual codec result. An operation
	// requiring unstated changes to dependent native geometry is rejected rather
	// than silently returning a stale projection.
	if len(edits) > 0 || doc.NodeCount() > len(expected) {
		for nativeID, id := range mapping {
			if e := ctx.Err(); e != nil {
				return nil, report, e
			}
			want, ok := doc.Node(nativeID)
			if !ok {
				return nil, report, errors.New("projected native node missing")
			}
			got, ok := source.Node(id)
			if !ok {
				return nil, report, errors.New("source node missing after edit")
			}
			if boundedName(got.Name) != want.Name {
				return nil, report, fmt.Errorf("source name mismatch on %s", nativeID)
			}
			if want.Type != "PAGE" && (coord(got.Transform[2], false) != want.X || coord(got.Transform[5], false) != want.Y || coord(got.Width, true) != want.Width || coord(got.Height, true) != want.Height) {
				return nil, report, fmt.Errorf("source edit changes dependent geometry on %s; explicit reconciliation required", nativeID)
			}
			if want.Type == "TEXT" && (got.Text != want.Text || got.FontFamily != want.Font || got.FontStyle != want.FontStyle || got.FontSize != want.FontSize) {
				return nil, report, fmt.Errorf("source text state differs on %s", nativeID)
			}
		}
	}
	report.resolved = make(map[string]string, len(mapping))
	keys := make([]string, 0, len(mapping))
	for key, id := range mapping {
		report.resolved[key] = id.String()
		keys = append(keys, key)
	}
	slices.Sort(keys)
	for i, key := range keys {
		if i >= 1024 {
			report.MappingTruncated = true
			break
		}
		report.IDMapping[key] = report.resolved[key]
	}
	report.SourceRecordCount = len(parts.Records)
	report.ProjectedNodeCount = doc.NodeCount()
	return source, report, nil
}
