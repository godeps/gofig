package codec

import (
	"context"
	"reflect"
	"slices"
)

// A variant switch can leave an obsolete text layout alongside the new layout
// for the same component-set text property. Only the independently addressed
// active cache can draw. The older cache stays in the original FIG record.
func (d *Document) variantTextCache(ctx context.Context, geometry InstanceGeometry, edit InstanceEdit, missing missingInstanceSegment) (ID, ID, bool, error) {
	if !missing.terminal || missing.scope == nil || len(edit.Path) < 2 ||
		edit.Size == nil || edit.Transform == nil || len(edit.TextMetrics) == 0 || !edit.IsDerivedRecord() {
		return ID{}, ID{}, false, nil
	}
	original := edit
	original.Path, original.TextMetrics, original.Size, original.Transform, original.derivedRecord = nil, nil, nil, nil, false
	if !reflect.ValueOf(original).IsZero() {
		return ID{}, ID{}, false, nil
	}
	if _, authored := geometry.Overrides[InstancePathKey(edit.Path)]; authored {
		return ID{}, ID{}, false, nil
	}
	old, active := d.nodeRef(missing.id), missing.scope
	if old == nil || old.Kind != "TEXT" || !old.HasParent || !active.HasParent || active.Kind != "SYMBOL" {
		return ID{}, ID{}, false, nil
	}
	previous, set := d.nodeRef(old.Parent), d.nodeRef(active.Parent)
	if previous == nil || previous == active || previous.Kind != "SYMBOL" || !previous.HasParent || previous.Parent != active.Parent || set == nil || !set.ComponentSet {
		return ID{}, ID{}, false, nil
	}
	defs := NewComponentDefinitionResolver(d)
	property, found, err := d.variantTextProperty(ctx, defs, *previous, *old)
	if !found || err != nil {
		return ID{}, ID{}, false, err
	}
	var match *Node
	for _, id := range active.Children {
		child := d.nodeRef(id)
		if child == nil || child.Kind != "TEXT" {
			continue
		}
		ref, found, err := d.variantTextProperty(ctx, defs, *active, *child)
		if err != nil {
			return ID{}, ID{}, false, err
		}
		if !found || ref != property {
			continue
		}
		if match != nil {
			return ID{}, ID{}, false, nil
		}
		match = child
	}
	if match == nil {
		return ID{}, ID{}, false, nil
	}
	path := slices.Clone(edit.Path)
	path[len(path)-1] = match.ID
	cache := geometry.Derived[InstancePathKey(path)]
	if !cache.IsDerivedRecord() || cache.Size == nil || cache.Transform == nil || len(cache.TextMetrics) == 0 {
		return ID{}, ID{}, false, nil
	}
	return previous.ID, old.ID, true, nil
}

func (d *Document) variantTextProperty(ctx context.Context, defs *ComponentDefinitionResolver, component, child Node) (ID, bool, error) {
	refs, err := d.componentReferences(ctx, child.ID)
	if err != nil {
		return ID{}, false, err
	}
	var selected *ID
	for _, ref := range refs {
		if ref.Field != "TEXT_DATA" {
			continue
		}
		if selected != nil {
			return ID{}, false, nil
		}
		selected = new(ref.ID)
	}
	if selected == nil {
		return ID{}, false, nil
	}
	declared, err := defs.Read(ctx, component)
	if err != nil {
		return ID{}, false, err
	}
	var property ID
	var found bool
	for _, row := range declared {
		entry, _ := row.(map[string]any)
		id, ok := ComponentPropertyID(entry["id"])
		if !ok || id != *selected {
			continue
		}
		if found || entry["type"] != "TEXT" {
			return ID{}, false, nil
		}
		property, found = ComponentPropertyID(entry["parentPropDefId"])
		if !found {
			return ID{}, false, nil
		}
	}
	return property, found, nil
}
