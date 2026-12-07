package prepare

import (
	"fmt"
	"slices"

	figcodec "github.com/godeps/gofig/codec"
)

func (e *componentExpansion) placementSource(id figcodec.ID) figcodec.ID {
	if placed, ok := e.materialized[id]; ok {
		return placed.node.ID
	}
	if placed, ok := e.scene.staged[id]; ok {
		return placed.source
	}
	return id
}

// An enclosing placement can swap an inner instance back to the owner's component.
// Its descendants then have counterparts again, even though the intermediate
// instance's own claims ended at that swap. Sibling order belongs to the common
// definition; verify each saved child identity before recording a correspondence.
func (e *componentExpansion) restoredChildClaims(target, source figcodec.ID, claims *[]preparedEntry) error {
	_, current := e.scene.pageLayer(target)
	_, original := e.scene.pageLayer(source)
	if len(current.children) != len(original.children) {
		return fmt.Errorf("%w: restored component children differ at %s and %s", ErrUnsupported, target, source)
	}
	for i, child := range current.children {
		counterpart := original.children[i]
		if e.placementSource(child) != e.placementSource(counterpart) {
			return fmt.Errorf("%w: restored component child %s has no matching source at %s", ErrUnsupported, child, counterpart)
		}
		_, placed := e.scene.pageLayer(child)
		_, template := e.scene.pageLayer(counterpart)
		fields := []preparedEntry{{"sourceComponentId", counterpart.String()}}
		different := placed.instance && (placed.hasComponent != template.hasComponent || placed.component != template.component)
		if different {
			component := ""
			if placed.hasComponent {
				component = placed.component.String()
			}
			fields = append(fields, preparedEntry{"componentId", component})
		}
		*claims = append(*claims, preparedEntry{child.String(), preparedOverrideFields(fields)})
		if !different && (len(placed.children) != 0 || len(template.children) != 0) {
			if err := e.restoredChildClaims(child, counterpart, claims); err != nil {
				return err
			}
		}
	}
	return nil
}

func (p *projectionLayers) mergeRestoredClaims(owner figcodec.ID, entries, restored []preparedEntry) ([]preparedEntry, error) {
	byTarget := make(map[string]preparedEntry, len(entries)+len(restored))
	for _, entry := range entries {
		byTarget[entry[0].(string)] = entry
	}
	for _, entry := range restored {
		key := entry[0].(string)
		if saved, found := byTarget[key]; found {
			prior := saved[1].(map[string]any)["entries"].([]preparedEntry)
			inferred := entry[1].(map[string]any)["entries"].([]preparedEntry)
			// An authored field takes precedence, including an explicit swap.
			entry[1] = preparedOverrideFields(append(slices.Clone(inferred), prior...))
		}
		byTarget[key] = entry
	}
	// A restored subtree occupies its original position between siblings in the
	// prepared Map. The placement index retains child order after staging.
	ordered := make([]preparedEntry, 0, len(byTarget))
	var visit func(figcodec.ID)
	visit = func(parent figcodec.ID) {
		_, placement := p.pageLayer(parent)
		for _, child := range placement.children {
			key := child.String()
			if entry, found := byTarget[key]; found {
				ordered = append(ordered, entry)
				delete(byTarget, key)
			}
			if len(byTarget) == 0 {
				return
			}
			visit(child)
		}
	}
	visit(owner)
	if len(byTarget) != 0 {
		return nil, fmt.Errorf("%w: instance %s has %d unreachable descendant overrides", ErrUnsupported, owner, len(byTarget))
	}
	return ordered, nil
}
