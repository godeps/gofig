// Package design implements the model-independent GoFig v1 editable model.
// Native authoring does not require a source FIG document or a native rendering backend.
package design

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"maps"
	"math"
	"slices"
	"strings"
	"unicode/utf8"

	_ "golang.org/x/image/webp"
)

const (
	FormatVersion      = 1
	DataVersion        = 1
	MaxNodes           = 100000
	MaxAssetBytes      = 64 << 20
	MaxTotalAssetBytes = 1 << 30
	MaxDepth           = 256
)

type Manifest struct {
	FormatVersion    int            `json:"formatVersion"`
	DataVersion      int            `json:"dataVersion"`
	DocumentID       string         `json:"documentId"`
	RequiredFeatures []string       `json:"requiredFeatures"`
	Compatibility    *Compatibility `json:"compatibility,omitempty"`
}
type Color struct {
	R float32 `json:"r"`
	G float32 `json:"g"`
	B float32 `json:"b"`
	A float32 `json:"a"`
}
type Node struct {
	ID         string                    `json:"id"`
	Type       string                    `json:"type"`
	Name       string                    `json:"name"`
	Parent     string                    `json:"parent,omitempty"`
	Order      int64                     `json:"order"`
	X          float32                   `json:"x"`
	Y          float32                   `json:"y"`
	Width      float32                   `json:"width"`
	Height     float32                   `json:"height"`
	Text       string                    `json:"text,omitempty"`
	Font       string                    `json:"font,omitempty"`
	FontStyle  string                    `json:"fontStyle,omitempty"`
	FontSize   float32                   `json:"fontSize,omitempty"`
	Fill       *Color                    `json:"fill,omitempty"`
	Image      string                    `json:"image,omitempty"`
	Extensions map[string]jsontext.Value `json:"extensions,omitempty"`
}
type Document struct {
	manifest             Manifest
	nodes                map[string]Node
	assets               map[string][]byte // immutable byte slices, keyed by content hash
	orderHints           map[string]int64
	children             *childCache
	compatibilityObjects map[string][]byte
}

func newID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return hex.EncodeToString(b[:]), nil
}
func validHex(s string, n int) bool {
	if len(s) != n {
		return false
	}
	for i := range len(s) {
		c := s[i]
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}
func validID(s string) bool { return validHex(s, 32) }
func finite(f float32) bool { return !math.IsNaN(float64(f)) && !math.IsInf(float64(f), 0) }
func New(pageName string) (*Document, error) {
	docID, e := newID()
	if e != nil {
		return nil, e
	}
	page, e := newID()
	if e != nil {
		return nil, e
	}
	d := &Document{children: &childCache{}, manifest: Manifest{FormatVersion: FormatVersion, DataVersion: DataVersion, DocumentID: docID, RequiredFeatures: []string{}}, nodes: map[string]Node{page: {ID: page, Type: "PAGE", Name: pageName}}, assets: map[string][]byte{}}
	return d, d.Validate(context.Background())
}
func (d *Document) Children(parent string) []Node {
	ids := d.childIDs(parent)
	out := make([]Node, 0, len(ids))
	for _, id := range ids {
		out = append(out, cloneNode(d.nodes[id]))
	}
	slices.SortFunc(out, func(a, b Node) int {
		if a.Order < b.Order {
			return -1
		}
		if a.Order > b.Order {
			return 1
		}
		return strings.Compare(a.ID, b.ID)
	})
	return out
}
func (d *Document) Pages() []Node { return d.Children("") }
func (d *Document) nextOrder(parent string) (int64, error) {
	if d.orderHints == nil {
		d.orderHints = make(map[string]int64)
		for _, n := range d.nodes {
			if n.Order == math.MaxInt64 {
				return 0, errors.New("sibling order exhausted")
			}
			d.orderHints[n.Parent] = max(d.orderHints[n.Parent], n.Order+1)
		}
	}
	order := d.orderHints[parent]
	if order == math.MaxInt64 {
		return 0, errors.New("sibling order exhausted")
	}
	d.orderHints[parent] = order + 1
	return order, nil
}
func (d *Document) Add(n Node) (string, error) {
	if d.HasCompatibility() {
		if len(n.Extensions) != 0 || n.Type == "FIG_RECORD" {
			return "", errors.New("new nodes cannot claim imported source identity")
		}
		if n.Type != "PAGE" {
			parent, ok := d.nodes[n.Parent]
			if !ok || !editableContainer(parent) {
				return "", errors.New("new layer needs an editable source or native container")
			}
		}
	}
	limit := MaxNodes
	if d.HasCompatibility() {
		limit = 400001
	}
	if len(d.nodes) >= limit {
		return "", errors.New("node limit")
	}
	if n.ID != "" {
		return "", errors.New("add generates its own stable ID")
	}
	id, e := newID()
	if e != nil {
		return "", e
	}
	order, e := d.nextOrder(n.Parent)
	if e != nil {
		return "", e
	}
	n.ID = id
	n.Order = order
	if e := d.checkNode(n); e != nil {
		return "", e
	}
	for parent, depth := n.Parent, 0; parent != ""; depth++ {
		if depth >= MaxDepth {
			return "", errors.New("parent depth limit")
		}
		parent = d.nodes[parent].Parent
	}
	d.nodes[id] = cloneNode(n)
	d.addChild(n.Parent, id)
	return id, nil
}
func (d *Document) Update(n Node) error {
	old, ok := d.nodes[n.ID]
	if !ok {
		return errors.New("node not found")
	}
	if n.Parent != old.Parent || n.Order != old.Order {
		return errors.New("use placement operations to change parent or order")
	}
	if d.HasCompatibility() && sourceRecord(old) && !compatibleEdit(old, n) {
		return errors.New("field not supported for compatibility-backed editing")
	}
	if n.Type != old.Type {
		return errors.New("node type is immutable")
	}
	if e := d.checkNode(n); e != nil {
		return e
	}
	d.nodes[n.ID] = cloneNode(n)
	if old.Parent != n.Parent || old.Order != n.Order {
		d.orderHints = nil
	}
	return nil
}
func (d *Document) Delete(id string) error {
	n, ok := d.nodes[id]
	if !ok {
		return errors.New("node not found")
	}
	if n.Type == "PAGE" {
		return errors.New("page removal not supported")
	}
	if d.HasCompatibility() && sourceRecord(n) {
		return errors.New("deleting an imported record is not yet supported")
	}
	children := d.childMap()
	queue := []string{id}
	seen := map[string]bool{}
	for len(queue) > 0 {
		id := queue[len(queue)-1]
		queue = queue[:len(queue)-1]
		if seen[id] {
			continue
		}
		seen[id] = true
		queue = append(queue, children[id]...)
		if d.HasCompatibility() && sourceRecord(d.nodes[id]) {
			return errors.New("subtree contains imported source records")
		}
	}
	d.removeChild(n.Parent, id)
	for id := range seen {
		delete(d.nodes, id)
		if d.children != nil && d.children.byParent != nil {
			delete(d.children.byParent, id)
		}
	}
	return nil
}
func (d *Document) Reparent(id, parent string) error {
	n, ok := d.nodes[id]
	if !ok || n.Type == "PAGE" {
		return errors.New("movable node required")
	}
	if n.Parent == parent {
		return nil
	}
	if d.HasCompatibility() {
		p, ok := d.nodes[parent]
		if sourceRecord(n) || !ok || !editableContainer(p) {
			return errors.New("unsupported source-backed reparent")
		}
	}
	order, e := d.nextOrder(parent)
	if e != nil {
		return e
	}
	oldParent := n.Parent
	n.Parent = parent
	n.Order = order
	if e := d.checkNode(n); e != nil {
		return e
	}
	for p, depth := parent, 0; p != ""; depth++ {
		if p == id || depth >= MaxDepth {
			return errors.New("parent cycle or depth limit")
		}
		p = d.nodes[p].Parent
	}
	d.nodes[id] = n
	d.removeChild(oldParent, id)
	d.addChild(parent, id)
	return nil
}
func (d *Document) AddAsset(data []byte) (string, error) {
	if len(data) == 0 || len(data) > MaxAssetBytes {
		return "", errors.New("invalid asset size")
	}
	if e := checkImage(data); e != nil {
		return "", e
	}
	h := sha256.Sum256(data)
	key := hex.EncodeToString(h[:])
	if _, ok := d.assets[key]; !ok {
		var total int64
		for _, a := range d.assets {
			total += int64(len(a))
		}
		if total+int64(len(data)) > MaxTotalAssetBytes {
			return "", errors.New("asset budget exceeded")
		}
		d.assets[key] = bytes.Clone(data)
	}
	return key, nil
}
func checkImage(data []byte) error {
	cfg, _, e := image.DecodeConfig(bytes.NewReader(data))
	if e != nil {
		return e
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > 16384 || cfg.Height > 16384 || int64(cfg.Width)*int64(cfg.Height) > 64<<20 {
		return errors.New("image dimensions exceed budget")
	}
	return nil
}
func checkRecord(n Node, hasCompatibility bool) error {
	if !validID(n.ID) || len(n.Name) > 4096 || !utf8.ValidString(n.Name) || n.Order < 0 {
		return fmt.Errorf("invalid node identity/name/order: %s", n.ID)
	}
	switch n.Type {
	case "PAGE":
		if n.Parent != "" {
			return errors.New("page cannot have a parent")
		}
	case "FRAME", "GROUP", "RECTANGLE", "ELLIPSE", "TEXT", "VECTOR", "FIG_RECORD":
		if n.Type == "FIG_RECORD" && !hasCompatibility {
			return errors.New("opaque FIG node requires compatibility data")
		}
		if !validID(n.Parent) {
			return fmt.Errorf("invalid parent identity for %s", n.ID)
		}
	default:
		return fmt.Errorf("unsupported node type: %s", n.Type)
	}
	for _, v := range []float32{n.X, n.Y, n.Width, n.Height, n.FontSize} {
		if !finite(v) {
			return errors.New("non-finite geometry")
		}
	}
	if n.Width < 0 || n.Height < 0 || n.FontSize < 0 {
		return errors.New("negative dimension")
	}
	if n.Type == "TEXT" {
		if n.Font == "" || n.FontStyle == "" || n.FontSize <= 0 || n.FontSize > 2048 || len(n.Text) > 1<<20 || !utf8.ValidString(n.Text) || strings.ContainsRune(n.Text, 0) {
			return errors.New("invalid text properties")
		}
	} else if n.Text != "" || n.Font != "" || n.FontStyle != "" || n.FontSize != 0 {
		return errors.New("text properties on non-text node")
	}
	if n.Fill != nil {
		for _, v := range []float32{n.Fill.R, n.Fill.G, n.Fill.B, n.Fill.A} {
			if !finite(v) || v < 0 || v > 1 {
				return errors.New("invalid color")
			}
		}
	}
	if n.Image != "" {
		if n.Type != "RECTANGLE" || n.Fill != nil {
			return errors.New("image requires a rectangle without solid fill")
		}
		if !validHex(n.Image, 64) {
			return errors.New("missing image asset")
		}
	}
	if n.Type == "PAGE" && (n.Fill != nil || n.Image != "" || n.X != 0 || n.Y != 0 || n.Width != 0 || n.Height != 0) {
		return errors.New("page geometry/fill unsupported")
	}
	for k, v := range n.Extensions {
		if k == "" || !v.IsValid() {
			return errors.New("invalid extension value")
		}
	}
	if _, ok := n.Extensions[AppearanceExtension]; ok {
		if hasCompatibility {
			return errors.New("appearance extension not supported for compatibility-backed data")
		}
		if _, err := n.Appearance(); err != nil {
			return err
		}
	}
	if _, ok := n.Extensions[LayoutExtension]; ok {
		if hasCompatibility {
			return errors.New("layout extension not supported for compatibility-backed data")
		}
		if _, err := n.NativeLayout(); err != nil {
			return err
		}
	}
	if n.Type == "VECTOR" {
		if hasCompatibility || n.Extensions[VectorExtension] == nil {
			return errors.New("VECTOR requires independent editable network")
		}
		if _, err := n.Vector(); err != nil {
			return err
		}
	} else if n.Extensions[VectorExtension] != nil {
		return errors.New("vector extension requires VECTOR")
	}
	if n.Extensions[PaintExtension] != nil {
		if hasCompatibility {
			return errors.New("paint extension requires independent data")
		}
		if _, err := n.PaintStyle(); err != nil {
			return err
		}
	}
	for _, key := range []string{VariablesExtension, VariableModesExtension, BindingsExtension, ComponentExtension, TypographyExtension} {
		if _, ok := n.Extensions[key]; !ok {
			continue
		}
		if hasCompatibility {
			return errors.New("native resources not supported for compatibility-backed data")
		}
		switch key {
		case VariablesExtension:
			if _, err := n.Variables(); err != nil {
				return err
			}
		case VariableModesExtension:
			if _, err := n.VariableModes(); err != nil {
				return err
			}
		case BindingsExtension:
			if _, err := n.Bindings(); err != nil {
				return err
			}
		case ComponentExtension:
			if _, err := n.Component(); err != nil {
				return err
			}
		case TypographyExtension:
			if _, err := n.Typography(); err != nil {
				return err
			}
		}
	}
	return nil
}

func (d *Document) checkNode(n Node) error {
	if e := checkRecord(n, d.HasCompatibility()); e != nil {
		return e
	}
	if n.Type != "PAGE" {
		parent, ok := d.nodes[n.Parent]
		if !ok || (!(d.HasCompatibility() && sourceRecord(n)) && !editableContainer(parent)) {
			return fmt.Errorf("invalid container for %s", n.ID)
		}
		if parent.Extensions[ComponentExtension] != nil {
			c, err := parent.Component()
			if err != nil {
				return err
			}
			if c.Source != "" {
				return errors.New("instance cannot contain authored children")
			}
		}
	}
	if n.Image != "" {
		if _, ok := d.assets[n.Image]; !ok {
			return errors.New("missing image asset")
		}
	}
	return nil
}

func checkManifest(m Manifest) error {
	if m.FormatVersion != FormatVersion || m.DataVersion != DataVersion || !validID(m.DocumentID) {
		return errors.New("unsupported format/data version or required feature")
	}
	if m.Compatibility != nil {
		if !slices.Equal(m.RequiredFeatures, []string{CompatibilityFormat}) {
			return errors.New("invalid required compatibility feature")
		}
	} else if len(m.RequiredFeatures) != 0 {
		return errors.New("unsupported required feature")
	}
	return nil
}
func (d *Document) Validate(ctx context.Context) error {
	if err := d.validateStructure(ctx); err != nil {
		return err
	}
	if !d.HasCompatibility() {
		if _, err := d.resolveNative(ctx); err != nil {
			return err
		}
	}
	return nil
}
func (d *Document) validateStructure(ctx context.Context) error {
	m := d.manifest
	if e := checkManifest(m); e != nil {
		return e
	}
	if e := validateCompatibility(ctx, m.Compatibility, d.compatibilityObjects); e != nil {
		return e
	}
	limit := MaxNodes
	if d.HasCompatibility() {
		limit = 400001
	}
	if len(d.nodes) == 0 || len(d.nodes) > limit {
		return errors.New("invalid node count")
	}
	var total int64
	for key, b := range d.assets {
		if e := ctx.Err(); e != nil {
			return e
		}
		if len(b) == 0 || len(b) > MaxAssetBytes {
			return errors.New("invalid asset size")
		}
		total += int64(len(b))
		if total > MaxTotalAssetBytes {
			return errors.New("asset budget exceeded")
		}
		h := sha256.Sum256(b)
		if hex.EncodeToString(h[:]) != key {
			return errors.New("asset checksum mismatch")
		}
		if e := checkImage(b); e != nil {
			return e
		}
	}
	pages := 0
	var depths map[string]uint16 // valid depth + 1; allocate only for deep trees
	var ancestors [MaxDepth]string
	for id, n := range d.nodes {
		if e := ctx.Err(); e != nil {
			return e
		}
		if id != n.ID {
			return errors.New("node key/id mismatch")
		}
		if e := d.checkNode(n); e != nil {
			return e
		}
		if n.Type == "PAGE" {
			pages++
		}
		p := n.Parent
		walked, depth := 0, 0
		for p != "" {
			if depth >= MaxDepth || p == id {
				return errors.New("parent cycle or depth exceeded")
			}
			if cached := depths[p]; cached != 0 {
				depth += int(cached)
				if depth > MaxDepth {
					return errors.New("parent cycle or depth exceeded")
				}
				break
			}
			parent, ok := d.nodes[p]
			if !ok {
				return errors.New("orphan node")
			}
			ancestors[walked] = p
			walked++
			depth++
			p = parent.Parent
		}
		if depth >= 8 {
			if depths == nil {
				depths = make(map[string]uint16)
			}
			depths[id] = uint16(depth + 1)
			for i := 0; i < walked; i++ {
				depths[ancestors[i]] = uint16(depth - i)
			}
		}
	}
	if pages == 0 {
		return errors.New("document requires a page")
	}
	return nil
}
func cloneNode(n Node) Node {
	if n.Fill != nil {
		v := *n.Fill
		n.Fill = &v
	}
	if n.Extensions != nil {
		ex := make(map[string]jsontext.Value, len(n.Extensions))
		for k, v := range n.Extensions {
			ex[k] = bytes.Clone(v)
		}
		n.Extensions = ex
	}
	return n
}

// Edit validates and commits a complete transaction. Asset bytes are immutable
// and shared; callers must not mutate them in-place.
func (d *Document) Edit(ctx context.Context, apply func(*Document) error) error {
	draft := &Document{children: &childCache{}, manifest: d.manifest, nodes: make(map[string]Node, len(d.nodes)), assets: maps.Clone(d.assets)}
	draft.manifest.RequiredFeatures = slices.Clone(d.manifest.RequiredFeatures)
	draft.manifest.Compatibility = copyCompatibility(d.manifest.Compatibility)
	draft.compatibilityObjects = maps.Clone(d.compatibilityObjects)
	for id, n := range d.nodes {
		draft.nodes[id] = cloneNode(n)
	}
	if e := apply(draft); e != nil {
		return e
	}
	if e := draft.Validate(ctx); e != nil {
		return e
	}
	*d = *draft
	return nil
}
func canonical(v any) ([]byte, error) {
	b, e := json.Marshal(v, json.Deterministic(true))
	if e != nil {
		return nil, e
	}
	return append(b, '\n'), nil
}

// Metadata returns a defensive copy of the format metadata.
func (d *Document) Metadata() Manifest {
	m := d.manifest
	m.RequiredFeatures = slices.Clone(m.RequiredFeatures)
	m.Compatibility = copyCompatibility(m.Compatibility)
	return m
}
func (d *Document) Node(id string) (Node, bool) { n, ok := d.nodes[id]; return cloneNode(n), ok }
func (d *Document) NodeCount() int              { return len(d.nodes) }
func (d *Document) Nodes() []Node {
	ids := make([]string, 0, len(d.nodes))
	for id := range d.nodes {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	result := make([]Node, 0, len(ids))
	for _, id := range ids {
		result = append(result, cloneNode(d.nodes[id]))
	}
	return result
}
func (d *Document) Asset(id string) ([]byte, bool) { b, ok := d.assets[id]; return bytes.Clone(b), ok }
func (d *Document) ChildIndex() map[string][]Node {
	index := make(map[string][]Node)
	for _, n := range d.nodes {
		index[n.Parent] = append(index[n.Parent], cloneNode(n))
	}
	for _, list := range index {
		slices.SortFunc(list, func(a, b Node) int {
			if a.Order < b.Order {
				return -1
			}
			if a.Order > b.Order {
				return 1
			}
			return strings.Compare(a.ID, b.ID)
		})
	}
	return index
}

// FromRecords creates a validated native model using caller-supplied stable IDs.
// Intended for format adapters; all records and assets are defensively copied.
func FromRecords(ctx context.Context, id string, records []Node, assets map[string][]byte) (*Document, error) {
	d := &Document{children: &childCache{}, manifest: Manifest{FormatVersion: FormatVersion, DataVersion: DataVersion, DocumentID: id, RequiredFeatures: []string{}}, nodes: make(map[string]Node, len(records)), assets: make(map[string][]byte, len(assets))}
	for _, n := range records {
		if _, ok := d.nodes[n.ID]; ok {
			return nil, errors.New("duplicate node id")
		}
		d.nodes[n.ID] = cloneNode(n)
	}
	var total int64
	for k, b := range assets {
		total += int64(len(b))
		if len(b) > MaxAssetBytes || total > MaxTotalAssetBytes {
			return nil, errors.New("asset budget exceeded")
		}
		d.assets[k] = bytes.Clone(b)
	}
	if e := d.Validate(ctx); e != nil {
		return nil, e
	}
	return d, nil
}
