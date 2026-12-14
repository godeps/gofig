package design

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/jsontext"
	"errors"
	"io"
	"slices"
)

// Compatibility describes immutable, adapter-specific source fragments.
// Binary fragments are addressed by content, not by original file paths.
type Compatibility struct {
	Format     string         `json:"format"`
	Descriptor jsontext.Value `json:"descriptor"`
	Digests    []string       `json:"digests"`
}

const CompatibilityFormat = "fig-records/v1"
const MaxCompatibilityObject = 8 << 20
const MaxCompatibilityBytes = 1 << 30

func copyCompatibility(c *Compatibility) *Compatibility {
	if c == nil {
		return nil
	}
	result := *c
	result.Descriptor = bytes.Clone(c.Descriptor)
	result.Digests = slices.Clone(c.Digests)
	return &result
}

func validateCompatibility(ctx context.Context, c *Compatibility, objects map[string][]byte) error {
	if c == nil {
		if len(objects) != 0 {
			return errors.New("unreferenced compatibility fragments")
		}
		return nil
	}
	if c.Format != CompatibilityFormat || !c.Descriptor.IsValid() || len(c.Descriptor) > maxJSONBytes || len(c.Digests) != len(objects) {
		return errors.New("invalid compatibility descriptor")
	}
	var total int64
	for i, key := range c.Digests {
		if e := ctx.Err(); e != nil {
			return e
		}
		b, ok := objects[key]
		if !ok || !validHex(key, 64) || i > 0 && c.Digests[i-1] >= key || len(b) == 0 || len(b) > MaxCompatibilityObject {
			return errors.New("invalid compatibility object")
		}
		total += int64(len(b))
		if total > MaxCompatibilityBytes {
			return errors.New("compatibility byte limit")
		}
		h := sha256.Sum256(b)
		if hex.EncodeToString(h[:]) != key {
			return errors.New("compatibility checksum mismatch")
		}
	}
	return nil
}

// FromCompatibilityRecords installs a source fragment set and an independently
// editable semantic projection. The source set is immutable after creation.
func FromCompatibilityRecords(ctx context.Context, id string, records []Node, c Compatibility, objects map[string][]byte) (*Document, error) {
	d := &Document{children: &childCache{}, manifest: Manifest{FormatVersion: FormatVersion, DataVersion: DataVersion, DocumentID: id, RequiredFeatures: []string{CompatibilityFormat}, Compatibility: copyCompatibility(&c)}, nodes: make(map[string]Node, len(records)), assets: map[string][]byte{}, compatibilityObjects: make(map[string][]byte, len(objects))}
	if e := validateCompatibility(ctx, &c, objects); e != nil {
		return nil, e
	}
	for k, b := range objects {
		d.compatibilityObjects[k] = bytes.Clone(b)
	}
	for _, n := range records {
		if _, ok := d.nodes[n.ID]; ok {
			return nil, errors.New("duplicate record identity")
		}
		d.nodes[n.ID] = cloneNode(n)
	}
	if e := d.Validate(ctx); e != nil {
		return nil, e
	}
	return d, nil
}
func (d *Document) HasCompatibility() bool { return d.manifest.Compatibility != nil }
func (d *Document) CompatibilityData() (*Compatibility, map[string][]byte) {
	m := make(map[string][]byte, len(d.compatibilityObjects))
	for k, b := range d.compatibilityObjects {
		m[k] = bytes.Clone(b)
	}
	return copyCompatibility(d.manifest.Compatibility), m
}
func sameCompatibility(a, b *Document) bool {
	x, y := a.manifest.Compatibility, b.manifest.Compatibility
	if x == nil || y == nil {
		return x == nil && y == nil
	}
	return x.Format == y.Format && bytes.Equal(x.Descriptor, y.Descriptor) && slices.Equal(x.Digests, y.Digests)
}
func sourceRecord(n Node) bool {
	return n.Extensions["figOrigin"] != nil || n.Extensions["figSynthetic"] != nil
}
func editableContainer(n Node) bool {
	return n.Extensions["figSynthetic"] == nil && (n.Type == "PAGE" || n.Type == "FRAME" || n.Type == "GROUP")
}
func compatibleEdit(old, next Node) bool {
	if old.Extensions["figSynthetic"] == nil {
		old.Name = next.Name
		if old.Type != "PAGE" && old.Type != "FIG_RECORD" {
			old.X, old.Y, old.Width, old.Height = next.X, next.Y, next.Width, next.Height
			old.Fill, old.Image = next.Fill, next.Image
		}
		if old.Type == "TEXT" {
			old.Text = next.Text
			old.FontSize = next.FontSize
		}
	}
	a, e := canonical(old)
	if e != nil {
		return false
	}
	b, e := canonical(next)
	return e == nil && bytes.Equal(a, b)
}

// OpenCompatibilityObject provides read-only streaming access to an immutable
// source fragment, without cloning every fragment before projection.
func (d *Document) OpenCompatibilityObject(id string) (io.Reader, int64, bool) {
	b, ok := d.compatibilityObjects[id]
	if !ok {
		return nil, 0, false
	}
	return bytes.NewReader(b), int64(len(b)), true
}
