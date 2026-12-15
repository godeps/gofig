package codec

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/godeps/gofig/codec/kiwi"
)

// VariableKey addresses a variable to be authored in one of the supplied
// page-owned collections. Each page owns at most one collection in this API.
type VariableKey struct {
	Page ID
	Name string
}
type AuthoredVariableValue struct {
	Literal any
	Alias   *VariableKey
}
type AuthoredVariable struct {
	Name, Type string
	Values     map[string]AuthoredVariableValue
}
type AuthoredVariableCollection struct {
	Page      ID
	Name      string
	Modes     []string // first mode is the base; missing later values inherit it
	Active    string   // empty or a mode name
	Variables []AuthoredVariable
}

// AuthorVariableCollections transactionally creates real FIG variable and
// collection records. All local references are allocated before encoding,
// including forward and cross-page aliases. A global selection is encoded
// on the document root, matching the independent GoFig token semantics.
// The operation refuses existing variable resources or mode selections.
func (d *Document) AuthorVariableCollections(ctx context.Context, specs []AuthoredVariableCollection) (map[VariableKey]ID, error) {
	result := map[VariableKey]ID{}
	if len(specs) == 0 {
		return result, nil
	}
	if len(specs) > 256 {
		return nil, kiwi.ErrLimit
	}
	err := d.Edit(func(draft *Document) error {
		existing, e := draft.VariableResources(ctx)
		if e != nil {
			return e
		}
		if len(existing) != 0 {
			return errors.New("variable authoring requires a document without existing collections")
		}
		for i, id := range draft.order {
			if i&1023 == 0 {
				if err := ctx.Err(); err != nil {
					return err
				}
			}
			if n, ok := draft.variableNode(id); ok && n.hasModes {
				return errors.New("existing variable mode selections")
			}
		}
		type collection struct {
			spec  AuthoredVariableCollection
			id    ID
			modes map[string]ID
		}
		collections := make([]collection, 0, len(specs))
		types := map[VariableKey]string{}
		pages := map[ID]bool{}
		count := 0
		validName := func(s string) bool {
			return s != "" && len(s) <= 4096 && utf8.ValidString(s) && !strings.ContainsRune(s, 0)
		}
		for _, s := range specs {
			if e := ctx.Err(); e != nil {
				return e
			}
			n := draft.nodeRef(s.Page)
			if n == nil || n.Kind != "CANVAS" || pages[s.Page] || !validName(s.Name) || len(s.Modes) == 0 || len(s.Modes) > 65 || len(s.Variables) == 0 || len(s.Variables) > 4096 {
				return errors.New("invalid variable collection")
			}
			pages[s.Page] = true
			id, e := draft.allocateID()
			if e != nil {
				return e
			}
			c := collection{spec: s, id: id, modes: map[string]ID{}}
			for _, m := range s.Modes {
				if !validName(m) {
					return errors.New("invalid mode name")
				}
				if _, ok := c.modes[m]; ok {
					return errors.New("duplicate mode name")
				}
				mid, e := draft.allocateID()
				if e != nil {
					return e
				}
				c.modes[m] = mid
			}
			if s.Active != "" {
				if _, ok := c.modes[s.Active]; !ok {
					return errors.New("unknown active mode")
				}
			}
			for _, v := range s.Variables {
				k := VariableKey{s.Page, v.Name}
				if !validName(v.Name) || types[k] != "" || (v.Type != "COLOR" && v.Type != "FLOAT" && v.Type != "STRING") {
					return errors.New("invalid variable name or type")
				}
				if _, ok := v.Values[s.Modes[0]]; !ok {
					return errors.New("missing base variable value")
				}
				count += len(v.Values)
				if count > 65536 {
					return kiwi.ErrLimit
				}
				for mode, val := range v.Values {
					if _, ok := c.modes[mode]; !ok {
						return errors.New("unknown variable value mode")
					}
					if val.Alias != nil {
						if val.Literal != nil || mode != s.Modes[0] {
							return errors.New("alias requires base mode and no literal")
						}
					} else if !validVariableLiteral(VariableValue{Type: v.Type, Value: val.Literal}) {
						return errors.New("invalid variable literal")
					}
					if str, ok := val.Literal.(string); ok && (!utf8.ValidString(str) || strings.ContainsRune(str, 0) || len(str) > 1<<20) {
						return errors.New("invalid variable string")
					}
				}
				vid, e := draft.allocateID()
				if e != nil {
					return e
				}
				result[k], types[k] = vid, v.Type
			}
			collections = append(collections, c)
		}
		appendResource := func(id, parent ID, kind, name string, fields map[string]any) error {
			if len(draft.records) >= kiwi.MaxNodeRecords {
				return kiwi.ErrLimit
			}
			p := draft.mutableNode(parent)
			if p == nil {
				return errors.New("missing variable parent")
			}
			node := Node{ID: id, Kind: kind, Name: name, Visible: true}
			base := rootFields(node)
			base["internalOnly"] = true
			base["parentIndex"] = encodeParent(parent, nextPosition(draft, p))
			maps.Copy(base, fields)
			if e := draft.appendCreatedLayer(ctx, id, base); e != nil {
				return e
			}
			p.Children = append(p.Children, id)
			return nil
		}
		for _, c := range collections {
			modes := []any{}
			for _, m := range c.spec.Modes {
				modes = append(modes, map[string]any{"id": encodeID(c.modes[m]), "name": m})
			}
			if e := appendResource(c.id, c.spec.Page, "VARIABLE_SET", c.spec.Name, map[string]any{"variableSetModes": modes}); e != nil {
				return e
			}
			for _, v := range c.spec.Variables {
				if e := ctx.Err(); e != nil {
					return e
				}
				entries := []any{}
				for _, mode := range c.spec.Modes {
					val, ok := v.Values[mode]
					if !ok {
						continue
					}
					var data map[string]any
					if val.Alias != nil {
						target, ok := result[*val.Alias]
						if !ok || types[*val.Alias] != v.Type {
							return errors.New("invalid variable alias target")
						}
						data = createdAlias(v.Type, ResourceRef{GUID: &target})
					} else {
						var literal map[string]any
						switch x := val.Literal.(type) {
						case Color:
							literal = map[string]any{"colorValue": encodeColor(x)}
						case float32:
							literal = map[string]any{"floatValue": x}
						case string:
							literal = map[string]any{"textValue": x}
						default:
							return errors.New("unsupported variable literal")
						}
						data = map[string]any{"dataType": v.Type, "resolvedDataType": v.Type, "value": literal}
					}
					entries = append(entries, map[string]any{"modeID": encodeID(c.modes[mode]), "variableData": data})
				}
				if e := appendResource(result[VariableKey{c.spec.Page, v.Name}], c.id, "VARIABLE", v.Name, map[string]any{
					"variableSetID":        map[string]any{"guid": encodeID(c.id)},
					"variableResolvedType": v.Type,
					"variableDataValues":   map[string]any{"entries": entries},
				}); e != nil {
					return e
				}
			}
		}
		resources, e := draft.VariableResources(ctx)
		if e != nil {
			return e
		}
		index, e := IndexVariables(resources)
		if e != nil {
			return e
		}
		selected := map[ID]ID{}
		for _, c := range collections {
			if c.spec.Active != "" && c.spec.Active != c.spec.Modes[0] {
				selected[c.id] = c.modes[c.spec.Active]
			}
		}
		for _, r := range resources {
			if r.Kind == "VARIABLE" {
				if _, e = index.Value(r, nil); e != nil {
					return fmt.Errorf("base variable %s: %w", r.Name, e)
				}
				if _, e = index.Value(r, selected); e != nil {
					return e
				}
			}
		}
		for _, set := range slices.SortedFunc(maps.Keys(selected), func(a, b ID) int {
			if a.Session < b.Session {
				return -1
			}
			if a.Session > b.Session {
				return 1
			}
			if a.Local < b.Local {
				return -1
			}
			if a.Local > b.Local {
				return 1
			}
			return 0
		}) {
			if e = draft.SetVariableMode(ctx, draft.Root(), set, selected[set], index); e != nil {
				return e
			}
		}
		return ctx.Err()
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}
