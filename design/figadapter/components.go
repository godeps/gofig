package figadapter

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"

	"github.com/godeps/gofig/codec"
	"github.com/godeps/gofig/codec/kiwi"
	"github.com/godeps/gofig/design"
)

// The first lossless component authoring subset is deliberately literal:
// fixed component subtrees, shared definitions, nested references and
// descendant text/solid-fill/visibility overrides. Variant sets, variable
// binding and placement-specific layout reflow remain separate.
type literalComponentPlan struct {
	declarations map[string]design.Component
	order        []string
	index        map[string][]design.Node
}

func planLiteralComponents(ctx context.Context, source *design.Document, view *design.NativeView) (*literalComponentPlan, error) {
	p := &literalComponentPlan{declarations: map[string]design.Component{}, index: source.ChildIndex()}
	nodes := source.Nodes()
	authored := make(map[string]design.Node, len(nodes))
	overrides := 0
	for _, n := range nodes {
		if e := ctx.Err(); e != nil {
			return nil, e
		}
		authored[n.ID] = n
		if n.Extensions[design.ComponentExtension] == nil {
			continue
		}
		c, err := n.Component()
		if err != nil {
			return nil, err
		}
		if !c.Definition && c.Source == "" {
			continue
		}
		if len(c.Variants) > 0 || c.Variant != "" {
			return nil, nil
		}
		p.declarations[n.ID] = c
		overrides += len(c.Overrides)
		if len(p.declarations) > 256 || overrides > 1024 {
			return nil, nil
		}
	}
	if len(p.declarations) == 0 {
		return nil, nil
	}
	fixed := func(n design.Node) bool {
		l, e := n.NativeLayout()
		return e == nil && l == (design.NativeLayout{})
	}
	// Admit only default root appearance and fixed geometry in each
	// shared definition. This avoids flattening layout-dependent overrides.
	for id, c := range p.declarations {
		n := authored[id]
		if !fixed(n) {
			return nil, nil
		}
		if parent, ok := authored[n.Parent]; ok {
			l, e := parent.NativeLayout()
			if e != nil {
				return nil, e
			}
			if l.Stack != nil || l.Grid != nil {
				return nil, nil
			}
		}
		if c.Definition {
			a, e := n.Appearance()
			if e != nil {
				return nil, e
			}
			if a != (design.Appearance{}) || n.Width <= 0 || n.Height <= 0 {
				return nil, nil
			}
			var check func(string) bool
			check = func(id string) bool {
				for _, child := range p.index[id] {
					if !fixed(child) || !check(child.ID) {
						return false
					}
				}
				return true
			}
			if !check(id) {
				return nil, nil
			}
		} else {
			for path, o := range c.Overrides {
				parts := strings.Split(path, "/")
				for _, step := range parts[:len(parts)-1] {
					if p.declarations[step].Source == "" {
						return nil, nil
					}
				}
				target, ok := authored[parts[len(parts)-1]]
				if !ok || p.declarations[target.ID].Source != "" || p.declarations[target.ID].Definition {
					return nil, nil
				}
				if o.Text != nil {
					ty, e := target.Typography()
					if e != nil {
						return nil, e
					}
					if len(ty.Runs) > 0 {
						return nil, nil
					}
				}
			}
		}
	}
	// Use the already validated native resolved geometry, but keep exactly
	// the authored tree. Instance roots are plain placeholders until the
	// corresponding real SYMBOL and INSTANCE records have been declared.
	for parent, list := range p.index {
		if e := ctx.Err(); e != nil {
			return nil, e
		}
		for i, n := range list {
			e, ok := view.Node(n.ID)
			if !ok {
				return nil, errors.New("missing effective component node")
			}
			if p.declarations[n.ID].Source != "" {
				n.X, n.Y, n.Width, n.Height = e.X, e.Y, e.Width, e.Height
				delete(n.Extensions, design.ComponentExtension)
				list[i] = n
			} else {
				list[i] = e
			}
		}
		p.index[parent] = list
	}
	// Nested authored references must receive their overrides before an
	// enclosing instance's overrides. The independent model has already
	// verified this reference graph is acyclic.
	seen := map[string]bool{}
	var visit func(string)
	visit = func(id string) {
		if seen[id] {
			return
		}
		seen[id] = true
		c := p.declarations[id]
		if c.Source != "" {
			visit(c.Source)
			p.order = append(p.order, id)
			return
		}
		for _, n := range p.index[id] {
			visit(n.ID)
		}
	}
	for _, id := range slices.Sorted(maps.Keys(p.declarations)) {
		visit(id)
	}
	return p, nil
}

func (p *literalComponentPlan) write(ctx context.Context, out *codec.Document, mapping map[string]string) error {
	resolve := func(id string) (codec.ID, error) {
		v, ok := mapping[id]
		if !ok {
			return codec.ID{}, errors.New("missing component FIG mapping")
		}
		return codec.ParseID(v)
	}
	// Definitions can be located after their consumers in paint order.
	for _, id := range slices.Sorted(maps.Keys(p.declarations)) {
		c := p.declarations[id]
		if !c.Definition {
			continue
		}
		target, e := resolve(id)
		if e != nil {
			return e
		}
		if e = out.DeclareDesignContainer(ctx, target, "SYMBOL", nil, false); e != nil {
			return e
		}
	}
	for _, id := range p.order {
		c := p.declarations[id]
		target, e := resolve(id)
		if e != nil {
			return e
		}
		master, e := resolve(c.Source)
		if e != nil {
			return e
		}
		if e = out.DeclareDesignContainer(ctx, target, "INSTANCE", &master, false); e != nil {
			return e
		}
	}
	for _, id := range p.order {
		c := p.declarations[id]
		owner, e := resolve(id)
		if e != nil {
			return e
		}
		paths := make([]string, 0, len(c.Overrides))
		for path := range c.Overrides {
			paths = append(paths, path)
		}
		slices.Sort(paths)
		for _, path := range paths {
			if e := ctx.Err(); e != nil {
				return e
			}
			actual := owner.String()
			for _, step := range strings.Split(path, "/") {
				target, e := resolve(step)
				if e != nil {
					return e
				}
				actual += "/" + target.String()
			}
			o := c.Overrides[path]
			change := codec.OccurrenceContentChange{Text: o.Text}
			if o.Fill != nil {
				change.Fill = &codec.Color{R: o.Fill.R, G: o.Fill.G, B: o.Fill.B, A: o.Fill.A}
			}
			if o.Hidden != nil {
				v := !*o.Hidden
				change.Visible = &v
			}
			if e = out.SetOccurrenceContent(ctx, actual, change); e != nil {
				return fmt.Errorf("component %s override %s: %w", id, path, e)
			}
		}
	}
	return nil
}

// Decode only literal source records; unknown fields and style/binding
// references must never turn into an apparently lossless native component.
func literalGUID(raw any) (codec.ID, bool) {
	m, ok := raw.(map[string]any)
	if !ok || !onlyKeys(m, "sessionID", "localID") {
		return codec.ID{}, false
	}
	return codec.ComponentPropertyID(m)
}
func clearFillStyle(raw any) bool {
	m, ok := raw.(map[string]any)
	if !ok || !onlyKeys(m, "guid") {
		return false
	}
	g, ok := m["guid"].(map[string]any)
	return ok && onlyKeys(g, "sessionID", "localID") && g["sessionID"] == uint32(math.MaxUint32) && g["localID"] == uint32(math.MaxUint32)
}
func clearTextBinding(raw any) bool {
	m, ok := raw.(map[string]any)
	if !ok || !onlyKeys(m, "entries") {
		return false
	}
	entries, ok := m["entries"].([]any)
	if !ok || len(entries) != 1 {
		return false
	}
	entry, ok := entries[0].(map[string]any)
	return ok && onlyKeys(entry, "variableField") && entry["variableField"] == "TEXT_DATA"
}
func literalOverrideFill(raw any) (*design.Color, bool) {
	values, ok := raw.([]any)
	if !ok || len(values) != 1 {
		return nil, false
	}
	p, ok := values[0].(map[string]any)
	if !ok || !onlyKeys(p, "type", "color", "opacity", "visible") || p["type"] != "SOLID" || p["opacity"] != float32(1) || p["visible"] != true {
		return nil, false
	}
	c, ok := p["color"].(map[string]any)
	if !ok || !onlyKeys(c, "r", "g", "b", "a") {
		return nil, false
	}
	r, rOK := c["r"].(float32)
	g, gOK := c["g"].(float32)
	b, bOK := c["b"].(float32)
	a, aOK := c["a"].(float32)
	return &design.Color{R: r, G: g, B: b, A: a}, rOK && gOK && bOK && aOK
}
func readLiteralComponent(ctx context.Context, doc *codec.Document, n codec.Node, fingerprint string) (design.Component, error) {
	result := design.Component{}
	if !n.HasSymbol || !n.HasSize || len(n.Children) != 0 || !n.Visible || n.Opacity != 1 || n.Radius != 0 || n.ClipsContent || n.Locked || n.IsMask || n.Transform[0] != 1 || n.Transform[1] != 0 || n.Transform[3] != 0 || n.Transform[4] != 1 {
		return result, errors.New("unsupported component placement fields")
	}
	seen := map[string]bool{}
	err := doc.VisitFields(ctx, n.ID, func(f *kiwi.Field, raw []byte) error {
		if seen[f.Name] {
			return fmt.Errorf("repeated instance field %s", f.Name)
		}
		seen[f.Name] = true
		switch f.Name {
		case "phase", "type", "name", "visible":
			return nil
		case "guid", "parentIndex", "size", "transform":
			v, e := f.DecodeValue(ctx, raw, 64)
			if e != nil {
				return e
			}
			m, ok := v.(map[string]any)
			if !ok {
				return errors.New("invalid instance geometry record")
			}
			switch f.Name {
			case "guid":
				id, ok := literalGUID(m)
				if !ok || id != n.ID {
					return errors.New("invalid instance GUID")
				}
			case "parentIndex":
				id, ok := literalGUID(m["guid"])
				if !ok || id != n.Parent || !onlyKeys(m, "guid", "position") {
					return errors.New("unmapped instance parent record")
				}
			case "size":
				if !onlyKeys(m, "x", "y") || len(m) != 2 {
					return errors.New("unmapped instance size record")
				}
			case "transform":
				if !onlyKeys(m, "m00", "m01", "m02", "m10", "m11", "m12") || len(m) != 6 {
					return errors.New("unmapped instance transform record")
				}
			}
			return nil
		case "symbolData":
			v, e := f.DecodeValue(ctx, raw, 65536)
			if e != nil {
				return e
			}
			row, ok := v.(map[string]any)
			if !ok || !onlyKeys(row, "symbolID", "symbolOverrides") {
				return errors.New("unmapped instance source fields")
			}
			id, ok := literalGUID(row["symbolID"])
			if !ok || id != n.MainSymbol {
				return errors.New("invalid main symbol")
			}
			result.Source = identity(fingerprint + ":" + id.String())
			if raw, exists := row["symbolOverrides"]; exists {
				entries, ok := raw.([]any)
				if !ok || len(entries) > 1024 {
					return errors.New("invalid instance overrides")
				}
				result.Overrides = map[string]design.ComponentOverride{}
				for _, entry := range entries {
					m, ok := entry.(map[string]any)
					if !ok || !onlyKeys(m, "guidPath", "textData", "visible", "fillPaints", "styleIdForFill", "parameterConsumptionMap") {
						return errors.New("unmapped instance override")
					}
					p, ok := m["guidPath"].(map[string]any)
					if !ok || !onlyKeys(p, "guids") {
						return errors.New("invalid override path")
					}
					ids, ok := p["guids"].([]any)
					if !ok || len(ids) == 0 || len(ids) > 32 {
						return errors.New("invalid override path")
					}
					var parts []string
					for _, v := range ids {
						step, ok := literalGUID(v)
						if !ok {
							return errors.New("invalid override GUID")
						}
						parts = append(parts, identity(fingerprint+":"+step.String()))
					}
					key := strings.Join(parts, "/")
					if _, exists := result.Overrides[key]; exists {
						return errors.New("duplicate override path")
					}
					o := design.ComponentOverride{}
					if v, ok := m["textData"]; ok {
						data, ok := v.(map[string]any)
						if !ok || !onlyKeys(data, "characters") {
							return errors.New("unsupported override text formatting")
						}
						text, ok := data["characters"].(string)
						if !ok {
							return errors.New("invalid override text")
						}
						o.Text = &text
					}
					if v, ok := m["parameterConsumptionMap"]; ok && (o.Text == nil || !clearTextBinding(v)) {
						return errors.New("unmapped variable override")
					}
					if v, ok := m["visible"]; ok {
						visible, ok := v.(bool)
						if !ok {
							return errors.New("invalid override visibility")
						}
						hidden := !visible
						o.Hidden = &hidden
					}
					if v, ok := m["fillPaints"]; ok {
						c, ok := literalOverrideFill(v)
						if !ok {
							return errors.New("unsupported override paint")
						}
						o.Fill = c
					}
					if v, ok := m["styleIdForFill"]; ok && (o.Fill == nil || !clearFillStyle(v)) {
						return errors.New("unmapped fill style override")
					}
					if o == (design.ComponentOverride{}) {
						return errors.New("empty component override")
					}
					result.Overrides[key] = o
				}
			}
			return nil
		default:
			return fmt.Errorf("unmapped instance root field %s", f.Name)
		}
	})
	if err == nil && !seen["symbolData"] {
		err = errors.New("missing symbolData")
	}
	return result, err
}
