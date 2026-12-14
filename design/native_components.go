package design

import (
	"context"
	"errors"
	"fmt"
)

type overrideScope struct {
	overrides map[string]ComponentOverride
	used      map[string]bool
	prefix    string
}

func (scope overrideScope) path(id string) string {
	if scope.prefix == "" {
		return id
	}
	return scope.prefix + "/" + id
}
func applyComponentOverride(n *Node, o ComponentOverride) error {
	if o.Text != nil {
		if n.Type != "TEXT" {
			return errors.New("text override requires text layer")
		}
		n.Text = *o.Text
	}
	if o.Fill != nil {
		if bindingKind(*n, "fill") != "color" {
			return errors.New("fill override requires solid layer")
		}
		v := *o.Fill
		n.Fill = &v
	}
	if o.Hidden != nil {
		a, err := n.Appearance()
		if err != nil {
			return err
		}
		a.Hidden = *o.Hidden
		if err = n.SetAppearance(a); err != nil {
			return err
		}
	}
	return checkRecord(*n, false)
}
func applyScopedOverrides(n *Node, scopes []overrideScope, sourceID string, instanceRoot bool) error {
	// An outer instance may override a nested instance's authored
	// override. Apply innermost defaults first, then enclosing overrides.
	for i := len(scopes) - 1; i >= 0; i-- {
		scope := scopes[i]
		path := scope.path(sourceID)
		if instanceRoot && i < len(scopes)-1 {
			path = scope.prefix
		}
		if o, ok := scope.overrides[path]; ok {
			if err := applyComponentOverride(n, o); err != nil {
				return fmt.Errorf("override %s: %w", path, err)
			}
			scope.used[path] = true
		}
	}
	return nil
}

func expandComponents(ctx context.Context, next *Document, authored map[string]Node, index map[string][]Node, components map[string]Component, origins map[string]string) error {
	// Validate every variant declaration, even when no instance selects it.
	for _, id := range keys(components) {
		c := components[id]
		if !c.Definition {
			continue
		}
		for name, target := range c.Variants {
			def, ok := components[target]
			if !ok || !def.Definition || target != id && len(def.Variants) > 0 {
				return fmt.Errorf("component %s invalid variant %s", id, name)
			}
		}
		var walk func(string) error
		walk = func(parent string) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			for _, child := range index[parent] {
				if c, ok := components[child.ID]; ok && c.Definition {
					return errors.New("nested component definition is not supported")
				}
				if err := walk(child.ID); err != nil {
					return err
				}
			}
			return nil
		}
		if err := walk(id); err != nil {
			return err
		}
	}

	var materialize func(Node, Component, []overrideScope, map[string]bool, int) error
	materialize = func(instance Node, c Component, outer []overrideScope, active map[string]bool, depth int) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if depth > MaxDepth {
			return errors.New("component occurrence depth exceeded")
		}
		def, ok := components[c.Source]
		if !ok || !def.Definition {
			return fmt.Errorf("instance %s requires existing definition", instance.ID)
		}
		source := c.Source
		if c.Variant != "" {
			source, ok = def.Variants[c.Variant]
			if !ok {
				return fmt.Errorf("unknown component variant %q", c.Variant)
			}
		}
		if active[source] {
			return fmt.Errorf("component cycle through %s", source)
		}
		active[source] = true
		defer delete(active, source)
		master := cloneNode(authored[source])
		placement, err := instance.NativeLayout()
		if err != nil {
			return err
		}
		layout, err := master.NativeLayout()
		if err != nil {
			return err
		}
		placement.Stack, placement.Grid = layout.Stack, layout.Grid
		master.ID, master.Parent, master.Order, master.Name, master.X, master.Y = instance.ID, instance.Parent, instance.Order, instance.Name, instance.X, instance.Y
		if err = master.SetNativeLayout(placement); err != nil {
			return err
		}
		scope := overrideScope{overrides: c.Overrides, used: map[string]bool{}}
		scopes := append(append([]overrideScope(nil), outer...), scope)
		if err = applyScopedOverrides(&master, scopes, source, true); err != nil {
			return err
		}
		next.nodes[instance.ID] = master
		origins[instance.ID] = source

		var expand func(string, string, int) error
		expand = func(parent, occurrenceParent string, depth int) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			if depth > MaxDepth {
				return errors.New("component occurrence depth exceeded")
			}
			for _, child := range index[parent] {
				if len(next.nodes) >= MaxNodes {
					return errors.New("component occurrence budget exceeded")
				}
				n := cloneNode(authored[child.ID])
				n.ID, n.Parent = occurrenceID(instance.ID, child.ID), occurrenceParent
				if _, exists := next.nodes[n.ID]; exists {
					return errors.New("component occurrence ID collision")
				}
				if nested, ok := components[child.ID]; ok && nested.Source != "" {
					// The root's authored identity is the address of a
					// nested reference. Descendants use path/child IDs.
					nestedScopes := append([]overrideScope(nil), scopes...)
					for i := range nestedScopes {
						nestedScopes[i].prefix = nestedScopes[i].path(child.ID)
					}
					if len(index[child.ID]) != 0 {
						return errors.New("instance cannot have authored children")
					}
					if err := materialize(n, nested, nestedScopes, active, depth+1); err != nil {
						return err
					}
				} else {
					if err := applyScopedOverrides(&n, scopes, child.ID, false); err != nil {
						return err
					}
					next.nodes[n.ID] = n
					origins[n.ID] = child.ID
					if err := expand(child.ID, n.ID, depth+1); err != nil {
						return err
					}
				}
			}
			return nil
		}
		if err = expand(source, instance.ID, depth); err != nil {
			return err
		}
		if len(scope.used) != len(c.Overrides) {
			return errors.New("component override is outside selected source subtree")
		}
		return nil
	}
	for _, id := range keys(components) {
		if err := ctx.Err(); err != nil {
			return err
		}
		c := components[id]
		if c.Source == "" {
			continue
		}
		if len(index[id]) != 0 {
			return errors.New("instance cannot have authored children")
		}
		inst := authored[id]
		depth := 0
		for p := inst.Parent; p != ""; p = authored[p].Parent {
			depth++
			if depth > MaxDepth {
				return errors.New("instance parent depth exceeded")
			}
		}
		if err := materialize(inst, c, nil, map[string]bool{}, depth); err != nil {
			return fmt.Errorf("instance %s: %w", id, err)
		}
	}
	return nil
}
