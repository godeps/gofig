package figadapter

import (
	"context"
	"encoding/json/v2"
	"errors"
	"maps"
	"reflect"
	"slices"

	"github.com/godeps/gofig/codec"
	"github.com/godeps/gofig/codec/kiwi"
	"github.com/godeps/gofig/design"
)

const literalCollectionName = "GoFig Variables"
const literalBaseMode = "__gofig_base__"

type literalVariablesPlan struct {
	pages    map[string]design.Variables
	modes    map[string]design.VariableModes
	bindings map[string]design.Bindings
	ids      map[design.VariableRef]codec.ID
	resolver *codec.VariableResolver
}

// Native bindings keep an authored fallback distinct from their resolved
// values. A bare FIG binding stores the selected literal, so this subset
// refuses an export that would silently change that fallback.
func equalBoundLiteral(a, b design.Node, field string) bool {
	switch field {
	case "fill":
		return a.Fill != nil && b.Fill != nil && *a.Fill == *b.Fill
	case "width":
		return a.Width == b.Width
	case "height":
		return a.Height == b.Height
	case "fontSize":
		return a.FontSize == b.FontSize
	case "text":
		return a.Text == b.Text
	case "gap":
		x, e := a.NativeLayout()
		y, f := b.NativeLayout()
		return e == nil && f == nil && x.Stack != nil && y.Stack != nil && x.Stack.Gap == y.Stack.Gap
	}
	return false
}

func planLiteralVariables(ctx context.Context, source *design.Document, view *design.NativeView) (*literalVariablesPlan, error) {
	p := &literalVariablesPlan{pages: map[string]design.Variables{}, modes: map[string]design.VariableModes{}, bindings: map[string]design.Bindings{}}
	hasComponents := false
	for _, n := range source.Nodes() {
		if e := ctx.Err(); e != nil {
			return nil, e
		}
		hasComponents = hasComponents || n.Extensions[design.ComponentExtension] != nil
		if n.Extensions[design.VariablesExtension] != nil {
			v, e := n.Variables()
			if e != nil {
				return nil, e
			}
			if len(v) == 0 {
				return nil, nil
			}
			p.pages[n.ID] = v
		}
		if n.Extensions[design.VariableModesExtension] != nil {
			m, e := n.VariableModes()
			if e != nil {
				return nil, e
			}
			if _, ok := m.Modes[literalBaseMode]; ok {
				return nil, nil
			}
			p.modes[n.ID] = m
		}
		if n.Extensions[design.BindingsExtension] != nil {
			b, e := n.Bindings()
			if e != nil {
				return nil, e
			}
			if len(b) == 0 {
				return nil, nil
			}
			effective, ok := view.Node(n.ID)
			if !ok {
				return nil, errors.New("missing bound node")
			}
			for field := range b {
				if !equalBoundLiteral(n, effective, field) {
					return nil, nil
				}
			}
			// Preserve the simpler actual FIG binding and no unrepresented
			// per-instance variable scopes or rich-text fallback semantics.
			if n.Extensions[design.TypographyExtension] != nil || n.Image != "" || n.Type == "VECTOR" {
				return nil, nil
			}
			l, e := n.NativeLayout()
			if e != nil {
				return nil, e
			}
			if l.Grid != nil || l.Stack != nil && l.Stack.RTL {
				return nil, nil
			}
			// A dimension changed by layout must not be confused with the
			// stored variable literal. Limit dimension bindings to fixed layers.
			if _, w := b["width"]; w {
				if l.Stack != nil {
					return nil, nil
				}
				parent, ok := source.Node(n.Parent)
				if ok {
					pl, err := parent.NativeLayout()
					if err != nil {
						return nil, err
					}
					if pl.Stack != nil || pl.Grid != nil {
						return nil, nil
					}
				}
			}
			if _, h := b["height"]; h {
				if l.Stack != nil {
					return nil, nil
				}
				parent, ok := source.Node(n.Parent)
				if ok {
					pl, err := parent.NativeLayout()
					if err != nil {
						return nil, err
					}
					if pl.Stack != nil || pl.Grid != nil {
						return nil, nil
					}
				}
			}
			p.bindings[n.ID] = b
		}
	}
	if len(p.pages) == 0 || len(p.pages) > 256 || hasComponents && len(p.bindings) > 0 {
		return nil, nil
	}
	for page := range p.modes {
		if p.pages[page] == nil {
			return nil, nil
		}
	}
	for _, v := range p.pages {
		for _, val := range v {
			if val.Alias != nil && p.pages[val.Alias.Page] == nil {
				return nil, nil
			}
		}
	}
	return p, nil
}

func (p *literalVariablesPlan) write(ctx context.Context, d *codec.Document, mapping map[string]string) error {
	pageID := func(page string) (codec.ID, error) { return codec.ParseID(mapping[page]) }
	var specs []codec.AuthoredVariableCollection
	typeOf := func(ref design.VariableRef) (string, error) {
		seen := map[design.VariableRef]bool{}
		for len(seen) < 64 {
			if seen[ref] {
				return "", errors.New("variable alias cycle")
			}
			seen[ref] = true
			v, ok := p.pages[ref.Page][ref.Name]
			if !ok {
				return "", errors.New("missing variable alias")
			}
			switch {
			case v.Alias != nil:
				ref = *v.Alias
			case v.Number != nil:
				return "FLOAT", nil
			case v.Text != nil:
				return "STRING", nil
			case v.Color != nil:
				return "COLOR", nil
			default:
				return "", errors.New("invalid variable")
			}
		}
		return "", kiwi.ErrLimit
	}
	convert := func(v design.VariableValue) (codec.AuthoredVariableValue, error) {
		switch {
		case v.Alias != nil:
			id, e := pageID(v.Alias.Page)
			if e != nil {
				return codec.AuthoredVariableValue{}, e
			}
			return codec.AuthoredVariableValue{Alias: &codec.VariableKey{Page: id, Name: v.Alias.Name}}, nil
		case v.Number != nil:
			return codec.AuthoredVariableValue{Literal: *v.Number}, nil
		case v.Text != nil:
			return codec.AuthoredVariableValue{Literal: *v.Text}, nil
		case v.Color != nil:
			return codec.AuthoredVariableValue{Literal: codec.Color{R: v.Color.R, G: v.Color.G, B: v.Color.B, A: v.Color.A}}, nil
		}
		return codec.AuthoredVariableValue{}, errors.New("invalid variable")
	}
	for _, page := range slices.Sorted(maps.Keys(p.pages)) {
		id, e := pageID(page)
		if e != nil {
			return e
		}
		m := p.modes[page]
		c := codec.AuthoredVariableCollection{Page: id, Name: literalCollectionName, Modes: append([]string{literalBaseMode}, slices.Sorted(maps.Keys(m.Modes))...), Active: m.Active}
		for _, name := range slices.Sorted(maps.Keys(p.pages[page])) {
			kind, e := typeOf(design.VariableRef{Page: page, Name: name})
			if e != nil {
				return e
			}
			base, e := convert(p.pages[page][name])
			if e != nil {
				return e
			}
			t := codec.AuthoredVariable{Name: name, Type: kind, Values: map[string]codec.AuthoredVariableValue{literalBaseMode: base}}
			for mode, values := range m.Modes {
				if v, ok := values[name]; ok {
					val, e := convert(v)
					if e != nil {
						return e
					}
					t.Values[mode] = val
				}
			}
			c.Variables = append(c.Variables, t)
		}
		specs = append(specs, c)
	}
	ids, e := d.AuthorVariableCollections(ctx, specs)
	if e != nil {
		return e
	}
	p.ids = map[design.VariableRef]codec.ID{}
	for page, values := range p.pages {
		id, e := pageID(page)
		if e != nil {
			return e
		}
		for name := range values {
			p.ids[design.VariableRef{Page: page, Name: name}] = ids[codec.VariableKey{Page: id, Name: name}]
		}
	}
	resources, e := d.VariableResources(ctx)
	if e != nil {
		return e
	}
	index, e := codec.IndexVariables(resources)
	if e != nil {
		return e
	}
	p.resolver = codec.NewVariableResolver(d, index)
	return nil
}

var literalPropertyFields = map[string]string{"WIDTH": "width", "HEIGHT": "height", "FONT_SIZE": "fontSize", "TEXT_DATA": "text", "STACK_SPACING": "gap"}

func (p *literalVariablesPlan) prepare(ctx context.Context, n design.Node, spec *codec.LayerSpec) error {
	b := p.bindings[n.ID]
	if len(b) == 0 {
		return nil
	}
	ids := map[string]string{}
	for field, ref := range b {
		id, ok := p.ids[ref]
		if !ok {
			return errors.New("missing FIG variable")
		}
		switch field {
		case "fill":
			if spec.Solid == nil || len(spec.Visual.Fills) != 0 {
				return errors.New("literal fill binding requires one solid")
			}
			spec.Visual.Fills = []codec.LayerPaint{{Paint: codec.Paint{Kind: "SOLID", Visible: true, Opacity: 1, Color: *spec.Solid}}}
			spec.Solid = nil
			field = "fills/0/color"
		case "gap":
			field = "itemSpacing"
		}
		ids[field] = id.String()
	}
	bounds, text, fontSize := spec.Bounds, spec.Text, spec.FontSize
	if err := p.resolver.PrepareLayerBindings(ctx, spec, ids); err != nil {
		return err
	}
	if spec.Bounds != bounds || spec.Text != text || spec.FontSize != fontSize {
		return errors.New("binding changed exported literal geometry or text")
	}
	if _, ok := b["fill"]; ok {
		if len(spec.Visual.Fills) != 1 || n.Fill == nil {
			return errors.New("missing resolved fill")
		}
		paint := spec.Visual.Fills[0].Paint
		if paint.Color.R != n.Fill.R || paint.Color.G != n.Fill.G || paint.Color.B != n.Fill.B || paint.Color.A*paint.Opacity != n.Fill.A {
			return errors.New("binding changed exported literal fill")
		}
	}
	return nil
}

// Strict import recognizes actual variable records, not a plugin-side
// serialization of the independent document.
type literalVariablesImport struct {
	pages      map[string]design.Variables
	modes      map[string]design.VariableModes
	refs       map[codec.ID]design.VariableRef
	resources  map[codec.ID]bool
	rootFields map[string]bool
	index      *codec.VariableIndex
}

func literalResourceRef(v any) (codec.ID, bool) {
	m, ok := v.(map[string]any)
	if !ok || len(m) != 1 {
		return codec.ID{}, false
	}
	return literalGUID(m["guid"])
}
func literalAlias(v any, kind string) (codec.ID, bool) {
	m, ok := v.(map[string]any)
	if !ok || !onlyKeys(m, "dataType", "resolvedDataType", "value") || m["dataType"] != "ALIAS" || m["resolvedDataType"] != kind {
		return codec.ID{}, false
	}
	x, ok := m["value"].(map[string]any)
	if !ok || len(x) != 1 {
		return codec.ID{}, false
	}
	return literalResourceRef(x["alias"])
}
func strictVariableFields(ctx context.Context, d *codec.Document, r codec.VariableResource) error {
	allowed := map[string]bool{"guid": true, "phase": true, "type": true, "name": true, "visible": true, "internalOnly": true, "parentIndex": true}
	if r.Kind == "VARIABLE_SET" {
		allowed["variableSetModes"] = true
	} else {
		allowed["variableSetID"] = true
		allowed["variableResolvedType"] = true
		allowed["variableDataValues"] = true
	}
	seen := map[string]bool{}
	return d.VisitFields(ctx, r.ID, func(f *kiwi.Field, raw []byte) error {
		if !allowed[f.Name] || seen[f.Name] {
			return errors.New("unmapped variable resource field")
		}
		seen[f.Name] = true
		switch f.Name {
		case "guid", "parentIndex", "variableSetID":
			v, e := f.DecodeValue(ctx, raw, 65536)
			if e != nil {
				return e
			}
			switch f.Name {
			case "guid":
				id, ok := literalGUID(v)
				if !ok || id != r.ID {
					return errors.New("invalid variable ID")
				}
			case "parentIndex":
				m, ok := v.(map[string]any)
				if !ok || len(m) != 2 {
					return errors.New("unmapped variable parent index")
				}
				id, ok := literalGUID(m["guid"])
				if !ok || id != r.Parent {
					return errors.New("invalid variable parent")
				}
				if _, ok := m["position"].(string); !ok {
					return errors.New("invalid variable position")
				}
			case "variableSetID":
				id, ok := literalResourceRef(v)
				if !ok || id != r.Parent {
					return errors.New("invalid collection reference")
				}
			}
		case "variableSetModes":
			v, e := f.DecodeValue(ctx, raw, 65536)
			if e != nil {
				return e
			}
			entries, ok := v.([]any)
			if !ok || len(entries) != len(r.Modes) {
				return errors.New("invalid variable mode records")
			}
			ids := map[codec.ID]bool{}
			for _, entry := range entries {
				m, ok := entry.(map[string]any)
				if !ok || len(m) != 2 || !onlyKeys(m, "id", "name") {
					return errors.New("unmapped variable mode field")
				}
				id, ok := literalGUID(m["id"])
				if !ok || ids[id] {
					return errors.New("duplicate or invalid mode ID")
				}
				ids[id] = true
				if _, ok := m["name"].(string); !ok {
					return errors.New("invalid mode name")
				}
			}
		}
		if f.Name == "variableDataValues" {
			v, e := f.DecodeValue(ctx, raw, 1<<20)
			if e != nil {
				return e
			}
			m, ok := v.(map[string]any)
			if !ok || len(m) != 1 {
				return errors.New("invalid literal variable values")
			}
			entries, ok := m["entries"].([]any)
			if !ok {
				return errors.New("invalid variable entries")
			}
			for _, entry := range entries {
				row, ok := entry.(map[string]any)
				if !ok || len(row) != 2 || !onlyKeys(row, "modeID", "variableData") {
					return errors.New("unmapped variable entry")
				}
				if _, ok := literalGUID(row["modeID"]); !ok {
					return errors.New("invalid variable mode ID")
				}
				val, ok := row["variableData"].(map[string]any)
				if !ok || !onlyKeys(val, "dataType", "resolvedDataType", "value") || val["resolvedDataType"] != r.ValueType {
					return errors.New("unmapped variable data")
				}
				if val["dataType"] == "ALIAS" {
					if _, ok := literalAlias(val, r.ValueType); !ok {
						return errors.New("invalid literal alias")
					}
					continue
				}
				x, ok := val["value"].(map[string]any)
				if !ok || len(x) != 1 || val["dataType"] != r.ValueType {
					return errors.New("invalid literal value")
				}
				switch r.ValueType {
				case "FLOAT":
					if _, ok = x["floatValue"].(float32); !ok {
						return errors.New("invalid number")
					}
				case "STRING":
					if _, ok = x["textValue"].(string); !ok {
						return errors.New("invalid string")
					}
				case "COLOR":
					c, ok := x["colorValue"].(map[string]any)
					if !ok || len(c) != 4 || !onlyKeys(c, "r", "g", "b", "a") {
						return errors.New("invalid color")
					}
				default:
					return errors.New("unsupported variable type")
				}
			}
		}
		return nil
	})
}
func readLiteralVariables(ctx context.Context, d *codec.Document, sha string) (*literalVariablesImport, error) {
	rs, e := d.VariableResources(ctx)
	if e != nil {
		return nil, e
	}
	if len(rs) == 0 {
		return nil, nil
	}
	if len(rs) > 65536 {
		return nil, kiwi.ErrLimit
	}
	index, e := codec.IndexVariables(rs)
	if e != nil {
		return nil, e
	}
	p := &literalVariablesImport{pages: map[string]design.Variables{}, modes: map[string]design.VariableModes{}, refs: map[codec.ID]design.VariableRef{}, resources: map[codec.ID]bool{}, rootFields: map[string]bool{}, index: index}
	sets := map[codec.ID]codec.VariableResource{}
	pageOf := func(id codec.ID) string { return identity(sha + ":" + id.String()) }
	for _, r := range rs {
		n, ok := d.Node(r.ID)
		if !ok || !n.Internal || !n.Visible || r.UnsupportedKey != "" || r.ExtendedModes || r.Key != "" || r.Version != "" || r.Description != "" || len(r.Plugins) > 0 || len(r.Scopes) > 0 || len(r.CodeSyntax) > 0 {
			return nil, errors.New("unmapped variable resource metadata")
		}
		if e := strictVariableFields(ctx, d, r); e != nil {
			return nil, e
		}
		p.resources[r.ID] = true
		if r.Kind != "VARIABLE_SET" {
			if len(n.Children) != 0 {
				return nil, errors.New("variable contains unmapped child nodes")
			}
			continue
		}
		for _, id := range n.Children {
			child, ok := d.Node(id)
			if !ok || child.Kind != "VARIABLE" || child.Parent != r.ID {
				return nil, errors.New("unmapped collection child")
			}
		}
		page, ok := d.Node(r.Parent)
		if !ok || page.Kind != "CANVAS" || r.Name != literalCollectionName || len(r.Modes) == 0 || r.Modes[0].Name != literalBaseMode || p.pages[pageOf(r.Parent)] != nil {
			return nil, errors.New("unmapped variable collection")
		}
		sets[r.ID] = r
		p.pages[pageOf(r.Parent)] = design.Variables{}
		m := design.VariableModes{Modes: map[string]design.Variables{}}
		for _, mode := range r.Modes[1:] {
			if mode.Name == literalBaseMode || m.Modes[mode.Name] != nil {
				return nil, errors.New("duplicate variable mode")
			}
			m.Modes[mode.Name] = design.Variables{}
		}
		p.modes[pageOf(r.Parent)] = m
	}
	for _, r := range rs {
		if r.Kind == "VARIABLE" {
			set, ok := sets[r.Parent]
			if !ok || r.Collection.GUID == nil || *r.Collection.GUID != set.ID {
				return nil, errors.New("missing variable collection")
			}
			p.refs[r.ID] = design.VariableRef{Page: pageOf(set.Parent), Name: r.Name}
		}
	}
	convert := func(v codec.VariableValue) (design.VariableValue, error) {
		if v.Type == "ALIAS" {
			if v.Alias == nil || v.Alias.GUID == nil {
				return design.VariableValue{}, errors.New("unmapped alias")
			}
			ref, ok := p.refs[*v.Alias.GUID]
			if !ok {
				return design.VariableValue{}, errors.New("missing alias")
			}
			return design.VariableValue{Alias: &ref}, nil
		}
		switch x := v.Value.(type) {
		case float32:
			return design.VariableValue{Number: &x}, nil
		case string:
			return design.VariableValue{Text: &x}, nil
		case codec.Color:
			c := nativeColor(x)
			return design.VariableValue{Color: &c}, nil
		}
		return design.VariableValue{}, errors.New("unmapped variable literal")
	}
	for _, r := range rs {
		if r.Kind == "VARIABLE" {
			ref := p.refs[r.ID]
			set := sets[r.Parent]
			base, ok := r.Values[set.Modes[0].ID]
			if !ok || len(r.Values) == 0 {
				return nil, errors.New("missing base variable")
			}
			if _, ok := p.pages[ref.Page][ref.Name]; ok {
				return nil, errors.New("duplicate variable")
			}
			val, e := convert(base)
			if e != nil {
				return nil, e
			}
			p.pages[ref.Page][ref.Name] = val
			used := 1
			for _, m := range set.Modes[1:] {
				if v, ok := r.Values[m.ID]; ok {
					val, e := convert(v)
					if e != nil || val.Alias != nil {
						return nil, errors.New("invalid mode override")
					}
					p.modes[ref.Page].Modes[m.Name][ref.Name] = val
					used++
				}
			}
			if used != len(r.Values) {
				return nil, errors.New("unmapped variable mode")
			}
			if _, e := index.Value(r, nil); e != nil {
				return nil, e
			}
		}
	}
	// Decode exact root selection records; local scoped modes are not
	// independently representable and retain the ordinary loss report.
	e = d.VisitFields(ctx, d.Root(), func(f *kiwi.Field, raw []byte) error {
		if f.Name != "variableModeBySetMap" {
			return nil
		}
		if p.rootFields[f.Name] {
			return errors.New("duplicate root mode map")
		}
		v, e := f.DecodeValue(ctx, raw, 65536)
		if e != nil {
			return e
		}
		row, ok := v.(map[string]any)
		if !ok || len(row) != 1 {
			return errors.New("invalid selected modes")
		}
		entries, ok := row["entries"].([]any)
		if !ok {
			return errors.New("invalid mode selections")
		}
		seen := map[codec.ID]bool{}
		for _, v := range entries {
			m, ok := v.(map[string]any)
			if !ok || len(m) != 2 || !onlyKeys(m, "variableSetID", "variableModeID") {
				return errors.New("unmapped selected mode")
			}
			setID, ok := literalResourceRef(m["variableSetID"])
			if !ok || seen[setID] {
				return errors.New("invalid selected collection")
			}
			seen[setID] = true
			set, ok := sets[setID]
			if !ok {
				return errors.New("missing selected collection")
			}
			modeID, ok := literalGUID(m["variableModeID"])
			if !ok {
				return errors.New("invalid selected mode")
			}
			i := slices.IndexFunc(set.Modes, func(m codec.VariableMode) bool { return m.ID == modeID })
			if i <= 0 {
				return errors.New("unmapped selected mode")
			}
			page := pageOf(set.Parent)
			modes := p.modes[page]
			modes.Active = set.Modes[i].Name
			p.modes[page] = modes
		}
		p.rootFields[f.Name] = true
		return nil
	})
	if e != nil {
		return nil, e
	}
	return p, nil
}

func (p *literalVariablesImport) bindings(ctx context.Context, d *codec.Document, n codec.Node) (design.Bindings, map[string]bool, error) {
	fields := map[string]bool{}
	b := design.Bindings{}
	var prop, parameters map[string]any
	plugin := map[string]string{}
	foundPlugin := false
	add := func(field string, id codec.ID) error {
		ref, ok := p.refs[id]
		if !ok {
			return errors.New("unknown bound variable")
		}
		if _, ok := b[field]; ok {
			return errors.New("duplicate binding")
		}
		b[field] = ref
		return nil
	}
	e := d.VisitFields(ctx, n.ID, func(f *kiwi.Field, raw []byte) error {
		switch f.Name {
		case "variableConsumptionMap", "parameterConsumptionMap":
			if fields[f.Name] {
				return errors.New("duplicate binding map")
			}
			v, e := f.DecodeValue(ctx, raw, 65536)
			if e != nil {
				return e
			}
			m, ok := v.(map[string]any)
			if !ok {
				return errors.New("invalid binding record")
			}
			if f.Name == "variableConsumptionMap" {
				prop = m
			} else {
				parameters = m
			}
			fields[f.Name] = true
		case "pluginData":
			// Other plugins must still pass the normal field validation.
			return f.VisitRecords(ctx, raw, func(def *kiwi.Definition, data []byte) error {
				m := map[string]any{}
				if e := def.Visit(ctx, data, func(sub *kiwi.Field, b []byte) error {
					v, e := sub.DecodeValue(ctx, b, 65536)
					m[sub.Name] = v
					return e
				}); e != nil {
					return e
				}
				if m["pluginID"] != "open-pencil" || m["key"] != "boundVariables" {
					return nil
				}
				if foundPlugin || !onlyKeys(m, "pluginID", "key", "value") {
					return errors.New("invalid binding plugin")
				}
				foundPlugin = true
				value, ok := m["value"].(string)
				if !ok {
					return errors.New("invalid binding plugin value")
				}
				return json.Unmarshal([]byte(value), &plugin)
			})
		case "fillPaints":
			fills, e := d.Fills(ctx, n.ID)
			if e != nil {
				return e
			}
			if len(fills) == 1 && fills[0].ColorBinding != nil {
				v, e := f.DecodeValue(ctx, raw, 65536)
				if e != nil {
					return e
				}
				a, ok := v.([]any)
				if !ok || len(a) != 1 {
					return errors.New("invalid bound fill")
				}
				m, ok := a[0].(map[string]any)
				if !ok || !onlyKeys(m, "type", "visible", "color", "opacity", "colorVar") || m["type"] != "SOLID" || m["visible"] != true {
					return errors.New("unmapped bound fill")
				}
				c, ok := m["color"].(map[string]any)
				if !ok || len(c) != 4 || !onlyKeys(c, "r", "g", "b", "a") {
					return errors.New("invalid bound color")
				}
				id, ok := literalAlias(m["colorVar"], "COLOR")
				if !ok {
					return errors.New("invalid color alias")
				}
				if e := add("fill", id); e != nil {
					return e
				}
				fields[f.Name] = true
			}
		}
		return nil
	})
	if e != nil {
		return nil, nil, e
	}
	if prop != nil || parameters != nil {
		if prop == nil || parameters == nil || !reflect.DeepEqual(prop, parameters) || len(prop) != 1 {
			return nil, nil, errors.New("unmapped property binding records")
		}
		entries, ok := prop["entries"].([]any)
		if !ok || len(entries) > 6 {
			return nil, nil, errors.New("invalid property bindings")
		}
		for _, v := range entries {
			m, ok := v.(map[string]any)
			if !ok || len(m) != 2 || !onlyKeys(m, "variableField", "variableData") {
				return nil, nil, errors.New("unmapped property binding")
			}
			wire, ok := m["variableField"].(string)
			field := literalPropertyFields[wire]
			if !ok || field == "" {
				return nil, nil, errors.New("unmapped bound property")
			}
			kind := "FLOAT"
			if field == "text" {
				kind = "STRING"
			}
			id, ok := literalAlias(m["variableData"], kind)
			if !ok {
				return nil, nil, errors.New("invalid property alias")
			}
			if e := add(field, id); e != nil {
				return nil, nil, e
			}
		}
	}
	if len(b) == 0 && !foundPlugin {
		return nil, nil, nil
	}
	if !foundPlugin || len(plugin) != len(b) {
		return nil, nil, errors.New("binding declarations disagree")
	}
	for field, ref := range b {
		path := field
		if field == "fill" {
			path = "fills/0/color"
		} else if field == "gap" {
			path = "itemSpacing"
		}
		id, e := codec.ParseID(plugin[path])
		if e != nil || p.refs[id] != ref {
			return nil, nil, errors.New("binding plugin disagrees with FIG alias")
		}
	}
	// Generated bound nodes must carry only the single binding plugin;
	// other plugin metadata is intentionally refused for this subset.
	count := 0
	e = d.VisitFields(ctx, n.ID, func(f *kiwi.Field, raw []byte) error {
		if f.Name != "pluginData" {
			return nil
		}
		return f.VisitRecords(ctx, raw, func(_ *kiwi.Definition, _ []byte) error { count++; return nil })
	})
	if e != nil || count != 1 {
		return nil, nil, errors.New("unmapped binding plugin metadata")
	}
	fields["pluginData"] = true
	return b, fields, nil
}
