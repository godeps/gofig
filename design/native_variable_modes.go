package design

import (
	"context"
	"errors"
	"fmt"
	"maps"
)

// VariableModes selects a page-owned token collection mode. Empty Active
// selects the base Variables. Modes override only existing literal tokens
// of the same type. Aliases live in the base collection and always resolve
// against the selected mode of their target collection.
type VariableModes struct {
	Active string               `json:"active,omitempty"`
	Modes  map[string]Variables `json:"modes,omitempty"`
}

func validateVariableModes(n Node, m VariableModes) error {
	if m.Active == "" && len(m.Modes) == 0 {
		return nil
	}
	if n.Type != "PAGE" || len(m.Modes) > 64 {
		return errors.New("variable modes require PAGE and at most 64 modes")
	}
	if m.Active != "" {
		if !tokenName(m.Active) {
			return errors.New("invalid active variable mode")
		}
		if _, ok := m.Modes[m.Active]; !ok {
			return errors.New("unknown active variable mode")
		}
	}
	for name, values := range m.Modes {
		if !tokenName(name) || len(values) > 4096 {
			return errors.New("invalid variable mode")
		}
		for key, v := range values {
			if !tokenName(key) || v.kind() == "" || v.Alias != nil {
				return errors.New("mode requires literal typed token override")
			}
		}
	}
	return nil
}
func (n Node) VariableModes() (VariableModes, error) {
	v, e := decodeResource[VariableModes](n, VariableModesExtension, 4<<20)
	if e == nil {
		e = validateVariableModes(n, v)
	}
	return v, e
}
func (n *Node) SetVariableModes(v VariableModes) error {
	if n == nil {
		return errors.New("node required")
	}
	if e := validateVariableModes(*n, v); e != nil {
		return e
	}
	return setResource(n, VariableModesExtension, v, v.Active == "" && len(v.Modes) == 0, 4<<20)
}
func (d *Document) SetVariableModes(ctx context.Context, id string, v VariableModes) error {
	return d.editResource(ctx, id, func(n *Node) error { return n.SetVariableModes(v) })
}

func resolveVariableValues(ctx context.Context, nodes map[string]Node, base map[string]Variables) (map[string]Variables, error) {
	selected := map[string]Variables{}
	total := 0
	for _, page := range keys(base) {
		total += len(base[page])
		if total > 65536 {
			return nil, errors.New("native variable budget exceeded")
		}
		selected[page] = maps.Clone(base[page])
	}
	for _, id := range keys(nodes) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		n := nodes[id]
		if n.Extensions[VariableModesExtension] == nil {
			continue
		}
		modes, err := n.VariableModes()
		if err != nil {
			return nil, err
		}
		// Validate all modes, not just the currently selected one.
		for _, name := range keys(modes.Modes) {
			for _, key := range keys(modes.Modes[name]) {
				value := modes.Modes[name][key]
				original, ok := base[id][key]
				if !ok || original.Alias != nil || original.kind() != value.kind() {
					return nil, fmt.Errorf("mode %s changes missing or incompatible token %s", name, key)
				}
				if name == modes.Active {
					selected[id][key] = value
				}
			}
		}
	}
	// Resolve aliases with memoization and bounded recursion. Every declared
	// token must be valid even when no layer currently references it.
	type token struct{ page, name string }
	memo := map[token]VariableValue{}
	active := map[token]bool{}
	var visit func(token, int) (VariableValue, error)
	visit = func(key token, depth int) (VariableValue, error) {
		if err := ctx.Err(); err != nil {
			return VariableValue{}, err
		}
		if v, ok := memo[key]; ok {
			return v, nil
		}
		if depth > MaxDepth || active[key] {
			return VariableValue{}, fmt.Errorf("variable alias cycle or depth at %s/%s", key.page, key.name)
		}
		value, ok := selected[key.page][key.name]
		if !ok {
			return VariableValue{}, fmt.Errorf("missing variable %s/%s", key.page, key.name)
		}
		if value.Alias != nil {
			active[key] = true
			v, err := visit(token{value.Alias.Page, value.Alias.Name}, depth+1)
			delete(active, key)
			if err != nil {
				return VariableValue{}, err
			}
			value = v
		}
		memo[key] = value
		return value, nil
	}
	result := map[string]Variables{}
	for _, page := range keys(selected) {
		result[page] = Variables{}
		for _, name := range keys(selected[page]) {
			v, e := visit(token{page, name}, 0)
			if e != nil {
				return nil, e
			}
			result[page][name] = v
		}
	}
	return result, nil
}
