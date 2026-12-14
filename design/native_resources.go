package design

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"maps"
	"strings"
	"unicode/utf8"

	"github.com/godeps/gofig/render"
)

const (
	VariablesExtension     = "gofig.variables/v1"
	VariableModesExtension = "gofig.variable-modes/v1"
	BindingsExtension      = "gofig.bindings/v1"
	ComponentExtension     = "gofig.component/v1"
)

// VariableValue is a typed design token. Exactly one value is required.
// A zero number, empty string, and transparent color are all valid values.
type VariableValue struct {
	Number *float32     `json:"number,omitempty"`
	Color  *Color       `json:"color,omitempty"`
	Text   *string      `json:"text,omitempty"`
	Alias  *VariableRef `json:"alias,omitempty"`
}

// Variables defines page-owned, explicitly addressed tokens. A token can
// be bound from any page. Values are kept separate from layer overrides.
type Variables map[string]VariableValue

// VariableRef addresses a value by stable page ID and name.
type VariableRef struct {
	Page string `json:"page"`
	Name string `json:"name"`
}

// Bindings supports literal color, size, text and stack-gap properties.
type Bindings map[string]VariableRef

// Component identifies an independent reusable frame definition or an
// instance that references one. Instances inherit the definition's
// geometry and contents and can override supported descendant properties.
type Component struct {
	Definition bool                         `json:"definition,omitempty"`
	Source     string                       `json:"source,omitempty"`
	Variant    string                       `json:"variant,omitempty"`
	Variants   map[string]string            `json:"variants,omitempty"`
	Overrides  map[string]ComponentOverride `json:"overrides,omitempty"`
}

type ComponentOverride struct {
	Text   *string `json:"text,omitempty"`
	Fill   *Color  `json:"fill,omitempty"`
	Hidden *bool   `json:"hidden,omitempty"`
}

func tokenName(s string) bool {
	if len(s) == 0 || len(s) > 128 {
		return false
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.' || r == '/') {
			return false
		}
	}
	return true
}
func goodColor(c *Color) bool { return c != nil && unit(c.R) && unit(c.G) && unit(c.B) && unit(c.A) }
func goodText(s string) bool {
	return utf8.ValidString(s) && len(s) <= 1<<20 && !strings.ContainsRune(s, 0)
}

func (v VariableValue) kind() string {
	count := 0
	kind := ""
	if v.Number != nil {
		count++
		kind = "number"
		if !finite(*v.Number) {
			return ""
		}
	}
	if v.Color != nil {
		count++
		kind = "color"
		if !goodColor(v.Color) {
			return ""
		}
	}
	if v.Text != nil {
		count++
		kind = "text"
		if !goodText(*v.Text) {
			return ""
		}
	}
	if v.Alias != nil {
		count++
		kind = "alias"
		if !validID(v.Alias.Page) || !tokenName(v.Alias.Name) {
			return ""
		}
	}
	if count != 1 {
		return ""
	}
	return kind
}

func validateVariables(n Node, v Variables) error {
	if len(v) == 0 {
		return nil
	}
	if n.Type != "PAGE" || len(v) > 4096 {
		return errors.New("variables require PAGE and at most 4096 values")
	}
	for name, value := range v {
		if !tokenName(name) || value.kind() == "" {
			return fmt.Errorf("invalid variable %q", name)
		}
	}
	return nil
}
func bindingKind(n Node, field string) string {
	switch field {
	case "fill":
		if n.Type != "PAGE" && n.Type != "GROUP" && n.Type != "FIG_RECORD" && n.Image == "" {
			style, err := n.PaintStyle()
			if err == nil && len(style.Fills) == 0 {
				return "color"
			}
		}
	case "width", "height":
		if n.Type != "PAGE" && n.Type != "FIG_RECORD" {
			return "number"
		}
	case "fontSize":
		if n.Type == "TEXT" {
			return "number"
		}
	case "text":
		if n.Type == "TEXT" {
			return "text"
		}
	case "gap":
		if l, e := n.NativeLayout(); e == nil && l.Stack != nil {
			return "number"
		}
	}
	return ""
}
func validateBindings(n Node, b Bindings) error {
	if len(b) > 6 {
		return errors.New("too many variable bindings")
	}
	for field, ref := range b {
		if bindingKind(n, field) == "" || !validID(ref.Page) || !tokenName(ref.Name) {
			return fmt.Errorf("invalid binding %q", field)
		}
	}
	return nil
}
func emptyComponent(c Component) bool {
	return !c.Definition && c.Source == "" && c.Variant == "" && len(c.Variants) == 0 && len(c.Overrides) == 0
}
func validOverridePath(path string) bool {
	if len(path) > 32*32+31 {
		return false
	}
	parts := strings.Split(path, "/")
	for _, part := range parts {
		if !validID(part) {
			return false
		}
	}
	return true
}
func validateComponent(n Node, c Component) error {
	if emptyComponent(c) {
		return nil
	}
	if n.Type != "FRAME" || c.Definition == (c.Source != "") || len(c.Overrides) > 4096 || len(c.Variants) > 256 {
		return errors.New("component requires FRAME and exactly one definition/source")
	}
	if c.Definition {
		if len(c.Overrides) != 0 || c.Variant != "" {
			return errors.New("definition cannot contain instance overrides or selection")
		}
		for name, id := range c.Variants {
			if !tokenName(name) || !validID(id) {
				return errors.New("invalid component variant")
			}
		}
	} else {
		if len(c.Variants) != 0 || c.Variant != "" && !tokenName(c.Variant) {
			return errors.New("invalid instance variant selection")
		}
		if !validID(c.Source) || n.Fill != nil || n.Image != "" || n.Width != 0 || n.Height != 0 || len(n.Extensions[BindingsExtension]) != 0 || len(n.Extensions[AppearanceExtension]) != 0 || len(n.Extensions[PaintExtension]) != 0 {
			return errors.New("instance frame must inherit source dimensions and appearance")
		}
		l, err := n.NativeLayout()
		if err != nil {
			return err
		}
		if l.Stack != nil || l.Grid != nil {
			return errors.New("instance inherits source container layout")
		}
	}
	for id, o := range c.Overrides {
		if !validOverridePath(id) || o == (ComponentOverride{}) || o.Text != nil && !goodText(*o.Text) || o.Fill != nil && !goodColor(o.Fill) {
			return errors.New("invalid component override")
		}
	}
	return nil
}

func decodeResource[T any](n Node, key string, maxBytes int) (T, error) {
	var v T
	b, ok := n.Extensions[key]
	if !ok {
		return v, nil
	}
	if len(b) > maxBytes || bytes.Equal(bytes.TrimSpace(b), []byte("null")) {
		return v, errors.New("invalid native resource extension")
	}
	if err := json.Unmarshal(b, &v, json.RejectUnknownMembers(true)); err != nil {
		return v, err
	}
	return v, nil
}
func (n Node) Variables() (Variables, error) {
	v, e := decodeResource[Variables](n, VariablesExtension, 4<<20)
	if e == nil {
		e = validateVariables(n, v)
	}
	return v, e
}
func (n Node) Bindings() (Bindings, error) {
	v, e := decodeResource[Bindings](n, BindingsExtension, 4096)
	if e == nil {
		e = validateBindings(n, v)
	}
	return v, e
}
func (n Node) Component() (Component, error) {
	v, e := decodeResource[Component](n, ComponentExtension, 4<<20)
	if e == nil {
		e = validateComponent(n, v)
	}
	return v, e
}
func setResource(n *Node, key string, value any, empty bool, limit int) error {
	ex := maps.Clone(n.Extensions)
	if empty {
		delete(ex, key)
		if len(ex) == 0 {
			ex = nil
		}
		n.Extensions = ex
		return nil
	}
	raw, e := json.Marshal(value, json.Deterministic(true))
	if e != nil {
		return e
	}
	if len(raw) > limit {
		return errors.New("native resource byte limit exceeded")
	}
	if ex == nil {
		ex = map[string]jsontext.Value{}
	}
	ex[key] = jsontext.Value(raw)
	n.Extensions = ex
	return nil
}
func (n *Node) SetVariables(v Variables) error {
	if n == nil {
		return errors.New("node required")
	}
	if e := validateVariables(*n, v); e != nil {
		return e
	}
	return setResource(n, VariablesExtension, v, len(v) == 0, 4<<20)
}
func (n *Node) SetBindings(v Bindings) error {
	if n == nil {
		return errors.New("node required")
	}
	if e := validateBindings(*n, v); e != nil {
		return e
	}
	return setResource(n, BindingsExtension, v, len(v) == 0, 4096)
}
func (n *Node) SetComponent(v Component) error {
	if n == nil {
		return errors.New("node required")
	}
	if e := validateComponent(*n, v); e != nil {
		return e
	}
	return setResource(n, ComponentExtension, v, emptyComponent(v), 4<<20)
}

// SetVariables, SetBindings and SetComponent validate the resulting whole
// document in a transaction. Use Node setters inside a larger Edit when
// multiple resource declarations must change atomically.
func (d *Document) SetVariables(ctx context.Context, id string, v Variables) error {
	return d.editResource(ctx, id, func(n *Node) error { return n.SetVariables(v) })
}
func (d *Document) SetBindings(ctx context.Context, id string, v Bindings) error {
	return d.editResource(ctx, id, func(n *Node) error { return n.SetBindings(v) })
}
func (d *Document) SetComponent(ctx context.Context, id string, v Component) error {
	return d.editResource(ctx, id, func(n *Node) error { return n.SetComponent(v) })
}
func (d *Document) editResource(ctx context.Context, id string, apply func(*Node) error) error {
	if d == nil || d.HasCompatibility() {
		return errors.New("resource requires independent document")
	}
	return d.Edit(ctx, func(draft *Document) error {
		n, ok := draft.Node(id)
		if !ok {
			return errors.New("node not found")
		}
		if err := apply(&n); err != nil {
			return err
		}
		return draft.Update(n)
	})
}

func applyBinding(n *Node, field string, v VariableValue) error {
	if v.kind() != bindingKind(*n, field) {
		return errors.New("variable type mismatch")
	}
	switch field {
	case "width":
		n.Width = *v.Number
	case "height":
		n.Height = *v.Number
	case "fontSize":
		n.FontSize = *v.Number
	case "text":
		n.Text = *v.Text
	case "fill":
		c := *v.Color
		n.Fill = &c
	case "gap":
		l, err := n.NativeLayout()
		if err != nil {
			return err
		}
		l.Stack.Gap = *v.Number
		return n.SetNativeLayout(l)
	default:
		return errors.New("unknown binding")
	}
	return nil
}

type ResourceLoss struct{ NodeID, Extension string }

// NativeView contains an independent document's resolved variables,
// component occurrences and local layout geometry. It is read-only;
// all returned nodes and child slices are defensive copies.
type NativeView struct {
	doc      *Document
	geometry map[string]render.Layout
	origins  map[string]string
	losses   []ResourceLoss
}

func (v *NativeView) Node(id string) (Node, bool) {
	n, ok := v.doc.Node(id)
	return WithLayout(n, v.geometry), ok
}
func (v *NativeView) Children(id string) []Node {
	nodes := v.doc.Children(id)
	for i := range nodes {
		nodes[i] = WithLayout(nodes[i], v.geometry)
	}
	return nodes
}
func (v *NativeView) Nodes() []Node {
	nodes := v.doc.Nodes()
	for i := range nodes {
		nodes[i] = WithLayout(nodes[i], v.geometry)
	}
	return nodes
}
func (v *NativeView) ChildIndex() map[string][]Node {
	index := v.doc.ChildIndex()
	for _, nodes := range index {
		for i := range nodes {
			nodes[i] = WithLayout(nodes[i], v.geometry)
		}
	}
	return index
}
func (v *NativeView) SourceID(id string) string {
	if s, ok := v.origins[id]; ok {
		return s
	}
	return id
}
func (v *NativeView) Losses() []ResourceLoss { return append([]ResourceLoss(nil), v.losses...) }

// ResolveNative validates independent records and creates a read-only
// effective view. Component references and token values remain in source.
// The view is valid until the next document edit; serialize access with edits.
func (d *Document) ResolveNative(ctx context.Context) (*NativeView, error) {
	if d == nil || d.HasCompatibility() {
		return nil, errors.New("view requires independent document")
	}
	if err := d.validateStructure(ctx); err != nil {
		return nil, err
	}
	return d.resolveNative(ctx)
}

func (d *Document) resolveNative(ctx context.Context) (*NativeView, error) {
	v := &NativeView{doc: d}
	hasResources := false
	for _, n := range d.nodes {
		if n.Extensions[VariablesExtension] != nil || n.Extensions[VariableModesExtension] != nil || n.Extensions[BindingsExtension] != nil || n.Extensions[ComponentExtension] != nil {
			hasResources = true
			break
		}
	}
	if hasResources {
		next, origins, losses, err := d.resolveResources(ctx)
		if err != nil {
			return nil, err
		}
		v.doc, v.origins, v.losses = next, origins, losses
	}
	g, err := v.doc.ResolveLayout(ctx)
	if err != nil {
		return nil, err
	}
	for id := range g {
		n := v.doc.nodes[id]
		if n.Type == "VECTOR" {
			if _, err := WithLayout(n, g).Vector(); err != nil {
				return nil, err
			}
		}
	}
	v.geometry = g
	return v, ctx.Err()
}

func occurrenceID(instance, source string) string {
	sum := sha256.Sum256([]byte("gofig.occurrence/v1:" + instance + ":" + source))
	return hex.EncodeToString(sum[:16])
}

func (d *Document) resolveResources(ctx context.Context) (*Document, map[string]string, []ResourceLoss, error) {
	// Map only the independent editable records; assets remain shared and
	// immutable. Source-backed data has a separate adapter.
	next := &Document{manifest: d.manifest, nodes: maps.Clone(d.nodes), assets: d.assets, children: &childCache{}}
	origins := map[string]string{}
	var losses []ResourceLoss
	tokens := map[string]Variables{}
	components := map[string]Component{}
	fail := func(e error) (*Document, map[string]string, []ResourceLoss, error) { return nil, nil, nil, e }
	// Deterministic source ordering is important for diagnostics and export.
	for _, id := range keys(d.nodes) {
		if err := ctx.Err(); err != nil {
			return fail(err)
		}
		n := d.nodes[id]
		for _, key := range []string{VariablesExtension, VariableModesExtension, BindingsExtension, ComponentExtension} {
			if n.Extensions[key] != nil {
				losses = append(losses, ResourceLoss{id, key})
			}
		}
		if n.Extensions[VariablesExtension] != nil {
			t, err := n.Variables()
			if err != nil {
				return fail(err)
			}
			tokens[id] = t
		}
		if n.Extensions[ComponentExtension] != nil {
			c, err := n.Component()
			if err != nil {
				return fail(err)
			}
			if c.Definition || c.Source != "" {
				components[id] = c
			}
		}
	}
	resolvedTokens, err := resolveVariableValues(ctx, d.nodes, tokens)
	if err != nil {
		return fail(err)
	}
	tokens = resolvedTokens
	for _, id := range keys(d.nodes) {
		if err := ctx.Err(); err != nil {
			return fail(err)
		}
		n := d.nodes[id]
		changed := false
		if n.Extensions[BindingsExtension] != nil {
			b, err := n.Bindings()
			if err != nil {
				return fail(err)
			}
			n = cloneNode(n)
			changed = true
			for _, field := range keys(b) {
				ref := b[field]
				value, ok := tokens[ref.Page][ref.Name]
				if !ok {
					return fail(fmt.Errorf("node %s: missing variable %s/%s", id, ref.Page, ref.Name))
				}
				if err := applyBinding(&n, field, value); err != nil {
					return fail(fmt.Errorf("node %s %s: %w", id, field, err))
				}
			}
		}
		if changed || n.Extensions[VariablesExtension] != nil || n.Extensions[VariableModesExtension] != nil || n.Extensions[ComponentExtension] != nil {
			if !changed {
				n = cloneNode(n)
			}
			delete(n.Extensions, VariablesExtension)
			delete(n.Extensions, VariableModesExtension)
			delete(n.Extensions, BindingsExtension)
			delete(n.Extensions, ComponentExtension)
			if err := checkRecord(n, false); err != nil {
				return fail(err)
			}
			next.nodes[id] = n
		}
	}
	index := d.ChildIndex()
	// Definitions may contain instance references, but not independent
	// definitions. All nested occurrences expand from the immutable authored
	// node map, never from another instance's already-materialized output.
	authored := maps.Clone(next.nodes)
	if err := expandComponents(ctx, next, authored, index, components, origins); err != nil {
		return fail(err)
	}
	return next, origins, losses, nil
}
