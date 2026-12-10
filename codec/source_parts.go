package codec

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"

	"github.com/godeps/gofig/codec/kiwi"
)

// SourceParts is a lossless semantic decomposition of the original FIG canvas.
// The skeleton retains all non-node top-level fields; records retain every
// original field, including fields unknown to the editable summary. Archive
// members are preserved as decoded bytes, not original ZIP compression metadata.
type SourceParts struct {
	Kind           Kind
	Version        uint32
	SchemaDeflated []byte
	Skeleton       []byte
	Records        [][]byte
	ExtraChunks    [][]byte
	Members        []SourceMember
	ZIP            bool
	Comment        string
}
type SourceMember struct {
	Name      string
	Data      []byte
	Directory bool
}

// CaptureSourceParts captures an unmodified source model, never an edited draft.
// Callers own the returned bytes.
func (d *Document) CaptureSourceParts(ctx context.Context) (SourceParts, error) {
	var p SourceParts
	if d.edited || d.archive == nil {
		return p, errors.New("source capture requires an unmodified imported FIG")
	}
	parts, _, e := d.message.RewriteRecordArrays(ctx, d.canvas.Data, map[string][][]byte{"nodeChanges": nil})
	if e != nil {
		return p, e
	}
	p.Kind, p.Version = d.canvas.Kind, d.canvas.Version
	p.SchemaDeflated = bytes.Clone(d.canvas.schemaDeflated)
	p.Skeleton = bytes.Join(parts, nil)
	p.Records = make([][]byte, len(d.records))
	for i, b := range d.records {
		p.Records[i] = bytes.Clone(b)
	}
	for _, b := range d.canvas.extraChunks {
		p.ExtraChunks = append(p.ExtraChunks, bytes.Clone(b))
	}
	if d.archive.zip != nil {
		p.ZIP = true
		p.Comment = d.archive.zip.Comment
		for _, f := range d.archive.zip.File {
			if e := ctx.Err(); e != nil {
				return SourceParts{}, e
			}
			if f == d.archive.canvas {
				continue
			}
			data, e := d.archive.ReadMember(ctx, f.Name)
			if e != nil {
				return SourceParts{}, e
			}
			p.Members = append(p.Members, SourceMember{Name: f.Name, Data: data, Directory: f.FileInfo().IsDir()})
		}
	}
	return p, nil
}

// WriteSourceParts reconstructs a FIG from independent record fragments and
// original non-node fields. Input bounds and schema/record validation are
// checked using the same codec as ordinary FIG reads.
func buildSourceCanvas(ctx context.Context, p SourceParts) (*Canvas, error) {
	if p.Kind != Design && p.Kind != Board || len(p.SchemaDeflated) == 0 || len(p.SchemaDeflated) > maxSchemaBytes || len(p.Skeleton) == 0 || len(p.Skeleton) > maxDataBytes || len(p.Records) > kiwi.MaxNodeRecords || len(p.ExtraChunks) > maxChunks || len(p.Members) > maxZIPMembers {
		return nil, errors.New("invalid source parts")
	}
	if !p.ZIP && len(p.Members) > 0 {
		return nil, errors.New("bare canvas cannot contain ZIP members")
	}
	schema, e := inflate(bytes.NewReader(p.SchemaDeflated), maxSchemaBytes)
	if e != nil {
		return nil, e
	}
	decoded, e := kiwi.DecodeSchema(ctx, schema)
	if e != nil {
		return nil, e
	}
	message, e := decoded.Message("Message")
	if e != nil {
		return nil, e
	}
	parts, size, e := message.RewriteRecordArrays(ctx, p.Skeleton, map[string][][]byte{"nodeChanges": p.Records})
	if e != nil {
		return nil, e
	}
	if size > maxDataBytes {
		return nil, errors.New("source parts exceed canvas budget")
	}
	var extra [][]byte
	total := size + int64(len(p.SchemaDeflated))
	for _, b := range p.ExtraChunks {
		total += int64(len(b)) + 4
		if total > maxFileBytes {
			return nil, errors.New("source extra chunk budget exceeded")
		}
		extra = append(extra, bytes.Clone(b))
	}
	return &Canvas{Kind: p.Kind, Version: p.Version, Schema: schema, schemaDeflated: bytes.Clone(p.SchemaDeflated), Data: bytes.Join(parts, nil), extraChunks: extra}, nil
}

func writeSourceZIP(ctx context.Context, p SourceParts, out io.Writer, emit func(io.Writer) error) error {
	z := zip.NewWriter(contextWriter{ctx, out})
	if e := z.SetComment(p.Comment); e != nil {
		return e
	}
	if e := writeZIPCanvas(z, zip.FileHeader{Name: "canvas.fig", Method: zip.Store}, emit); e != nil {
		return e
	}
	seen := map[string]bool{"canvas.fig": true, "canvas": true}
	var total int64
	for _, m := range p.Members {
		if e := ctx.Err(); e != nil {
			return e
		}
		if !safeName(m.Name) || seen[m.Name] || len(m.Data) > maxMember || (m.Name == "meta.json" && len(m.Data) > maxMetadata) {
			return fmt.Errorf("invalid source member %q", m.Name)
		}
		seen[m.Name] = true
		total += int64(len(m.Data))
		if total > maxExpanded || total > maxFileBytes {
			return errors.New("source member budget exceeded")
		}
		if m.Directory && len(m.Data) != 0 {
			return errors.New("directory member has bytes")
		}
		h := &zip.FileHeader{Name: m.Name, Method: zip.Store}
		if m.Directory {
			h.SetMode(0755 | fs.ModeDir)
		} else {
			h.SetMode(0600)
		}
		w, e := z.CreateHeader(h)
		if e != nil {
			return e
		}
		if _, e = w.Write(m.Data); e != nil {
			return e
		}
	}
	return z.Close()
}

func WriteSourceParts(ctx context.Context, p SourceParts, out io.Writer) error {
	canvas, e := buildSourceCanvas(ctx, p)
	if e != nil {
		return e
	}
	if !p.ZIP {
		return writeCanvas(contextWriter{ctx, out}, canvas)
	}
	return writeSourceZIP(ctx, p, out, func(w io.Writer) error { return writeCanvas(w, canvas) })
}

// OpenSourceParts opens a checked record decomposition directly. The
// reconstructed archive keeps its decoded canvas and a ZIP index for original
// resource members, avoiding a compress/decompress cycle during editing.
// The temporary archive placeholder is never returned by Document.Write.
func OpenSourceParts(ctx context.Context, p SourceParts) (*Document, error) {
	canvas, e := buildSourceCanvas(ctx, p)
	if e != nil {
		return nil, e
	}
	archive := &Archive{sourceCanvas: canvas}
	if p.ZIP {
		var raw bytes.Buffer
		if e = writeSourceZIP(ctx, p, &raw, func(io.Writer) error { return nil }); e != nil {
			return nil, e
		}
		archive, e = OpenArchive(bytes.NewReader(raw.Bytes()), int64(raw.Len()))
		if e != nil {
			return nil, e
		}
		archive.sourceCanvas = canvas
	}
	return OpenDocument(ctx, archive)
}

// UsesEmbeddedSchema identifies the narrow source schema for which the
// native adapter already has a direct semantic mapping.
func (d *Document) UsesEmbeddedSchema() bool {
	return bytes.Equal(d.canvas.Schema, defaultSchema)
}
