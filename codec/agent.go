package codec

import (
	"bytes"
	"context"
	"errors"
	"unicode/utf8"

	"github.com/godeps/gofig/codec/kiwi"
)

// AddPage appends a public editable canvas without rebuilding the whole index.
func (d *Document) AddPage(ctx context.Context, name string) (ID, error) {
	if e := ctx.Err(); e != nil {
		return ID{}, e
	}
	if !utf8.ValidString(name) || len(name) > 4096 || len(d.records) >= kiwi.MaxNodeRecords {
		return ID{}, errors.New("invalid page name or record limit")
	}
	parent := d.mutableNode(d.root)
	if parent == nil || parent.Kind != "DOCUMENT" {
		return ID{}, errors.New("missing document root")
	}
	id, e := d.createdGridLayerID(nil)
	if e != nil {
		return ID{}, e
	}
	n := Node{ID: id, Kind: "CANVAS", Name: name, Parent: d.root, HasParent: true, Visible: true, Opacity: 1, Position: nextPosition(d, parent), Transform: [6]float32{1, 0, 0, 0, 1, 0}}
	fields := rootFields(n)
	fields["parentIndex"] = encodeParent(parent.ID, n.Position)
	if e = d.appendNode(ctx, &n, fields); e != nil {
		return ID{}, e
	}
	parent.Children = append(parent.Children, id)
	d.pages = append(d.pages, id)
	return id, nil
}

// SetImageFill replaces the fills with a checked, embedded bitmap.
func (d *Document) SetImageFill(ctx context.Context, id ID, data []byte) error {
	node := d.mutableNode(id)
	if node == nil || node.Kind != "RECTANGLE" {
		return errors.New("image replacement requires a rectangle")
	}
	record, name, e := d.imageFill(ctx, data)
	if e != nil {
		return e
	}
	if e = d.setFillPaints(ctx, node, []any{record}); e != nil {
		return e
	}
	if name != "" {
		d.keepCreatedImages(map[string][]byte{name: data})
	}
	return nil
}

// SourceInventory describes source data that a format adapter must account
// for. It does not expose a mutable reference to the underlying archive.
type SourceInventory struct {
	KnownSchema                        bool
	Kind                               Kind
	Records, Nodes, Blobs, ExtraChunks int
	TopFields, ArchiveMembers          []string
}

func (d *Document) Inventory(ctx context.Context) (SourceInventory, error) {
	result := SourceInventory{KnownSchema: bytes.Equal(d.canvas.Schema, defaultSchema), Kind: d.canvas.Kind, Records: len(d.records), Nodes: d.NodeCount(), Blobs: len(d.blobs), ExtraChunks: len(d.canvas.extraChunks)}
	if d.archive != nil && d.archive.zip != nil {
		for _, m := range d.archive.zip.File {
			if m != d.archive.canvas {
				result.ArchiveMembers = append(result.ArchiveMembers, m.Name)
			}
		}
	}
	e := d.message.Visit(ctx, d.canvas.Data, func(f *kiwi.Field, _ []byte) error { result.TopFields = append(result.TopFields, f.Name); return nil })
	return result, e
}
