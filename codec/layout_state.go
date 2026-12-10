package codec

import (
	"bytes"
	"context"
	"maps"
	"slices"

	"github.com/godeps/gofig/codec/kiwi"
)

// LayoutSourceState retains immutable source record references, not a second
// editable model. It is intentionally opaque to callers.
type LayoutSourceState struct {
	doc     *Document
	canvas  *Canvas
	entries map[ID]layoutSource
	records [][]byte
	order   []ID
}
type layoutSource struct {
	raw      []byte
	parent   ID
	island   ID
	boundary bool
	assigned bool
	kind     string
	index    int
}

// LayoutInvalidation describes a conservative independent-island cache update.
type LayoutInvalidation struct {
	Eligible  bool
	FullReset bool
	Dirty     []ID
}

// LayoutState supports local authored documents using the embedded schema.
// Unknown/global dependencies deliberately disable reuse. All actual source
// record changes are discovered by comparison; caller hints are not trusted.
func (d *Document) LayoutState(ctx context.Context, previous *LayoutSourceState) (*LayoutSourceState, LayoutInvalidation, error) {
	reset := LayoutInvalidation{FullReset: true}
	if e := ctx.Err(); e != nil {
		return nil, reset, e
	}
	if len(d.order) > 20000 || len(d.records) > 40000 || d.canvas == nil || d.canvas.Kind != Design || !d.UsesEmbeddedSchema() || len(d.generatedAppearance) > 0 || len(d.dirtyBooleans) > 0 || d.sharedNodes != nil {
		return nil, reset, nil
	}
	if previous != nil && (previous.doc != d || previous.canvas != d.canvas) {
		previous = nil
	}
	// Stable topology is the common path for local text/size edits.
	// Compare raw record references contiguously, then inspect changed nodes
	// only. Any structure change returns to the complete graph rebuild.
	if previous != nil && slices.Equal(d.order, previous.order) && len(d.records) == len(previous.records) {
		changed := make(map[int]bool)
		for i, raw := range d.records {
			if e := ctx.Err(); e != nil {
				return nil, reset, e
			}
			if !bytes.Equal(raw, previous.records[i]) {
				changed[i] = true
			}
		}
		if len(changed) == 0 {
			return previous, LayoutInvalidation{Eligible: true}, nil
		}
		entries := maps.Clone(previous.entries)
		islands := map[ID]bool{}
		stable := true
		seen := 0
		for id, old := range previous.entries {
			if !changed[old.index] {
				continue
			}
			seen++
			entry, ok, e := d.layoutEntry(id)
			if e != nil {
				return nil, reset, e
			}
			if !ok {
				return nil, reset, nil
			}
			if entry.parent != old.parent || entry.kind != old.kind || entry.index != old.index || entry.boundary != old.boundary || entry.boundary {
				stable = false
				break
			}
			supported, e := d.checkLocalLayoutRecord(ctx, id)
			if e != nil {
				return nil, reset, e
			}
			if !supported {
				return nil, reset, nil
			}
			entry.island, entry.assigned = old.island, old.assigned
			entries[id] = entry
			islands[entry.island] = true
		}
		if stable && seen == len(changed) {
			next := &LayoutSourceState{doc: d, canvas: d.canvas, entries: entries, records: slices.Clone(d.records), order: previous.order}
			result := LayoutInvalidation{Eligible: true}
			// Use the stable source order instead of constructing and sorting a
			// second map of affected IDs.
			for _, id := range d.order {
				e := entries[id]
				if e.boundary || islands[e.island] {
					result.Dirty = append(result.Dirty, id)
				}
			}
			return next, result, nil
		}
	}

	next := &LayoutSourceState{doc: d, canvas: d.canvas, entries: make(map[ID]layoutSource, len(d.order)), records: slices.Clone(d.records), order: slices.Clone(d.order)}
	for _, id := range d.order {
		if e := ctx.Err(); e != nil {
			return nil, reset, e
		}
		entry, ok, e := d.layoutEntry(id)
		if e != nil {
			return nil, reset, e
		}
		if !ok {
			return nil, reset, nil
		}
		old, found := layoutSource{}, false
		if previous != nil {
			old, found = previous.entries[id]
		}
		if !found || !bytes.Equal(old.raw, entry.raw) {
			supported, e := d.checkLocalLayoutRecord(ctx, id)
			if e != nil {
				return nil, reset, e
			}
			if !supported {
				return nil, reset, nil
			}
		}
		next.entries[id] = entry
	}
	var assign func(ID, int) (ID, bool)
	assign = func(id ID, depth int) (ID, bool) {
		if depth > 256 {
			return ID{}, false
		}
		e, ok := next.entries[id]
		if !ok {
			return ID{}, false
		}
		if e.boundary {
			return ID{}, false
		}
		if e.assigned {
			return e.island, true
		}
		p, ok := next.entries[e.parent]
		if !ok {
			return ID{}, false
		}
		if p.boundary {
			if p.kind != "CANVAS" {
				return ID{}, false
			}
			e.island = id
		} else {
			e.island, ok = assign(e.parent, depth+1)
			if !ok {
				return ID{}, false
			}
		}
		e.assigned = true
		next.entries[id] = e
		return e.island, true
	}
	for id, e := range next.entries {
		if err := ctx.Err(); err != nil {
			return nil, reset, err
		}
		if !e.boundary {
			if _, ok := assign(id, 0); !ok {
				return nil, reset, nil
			}
		}
	}
	reset.Eligible = true
	if previous == nil {
		return next, reset, nil
	}
	islands := make(map[ID]bool)
	changed := false
	for id, e := range next.entries {
		old, ok := previous.entries[id]
		if ok && old.parent == e.parent && old.island == e.island && old.boundary == e.boundary && old.kind == e.kind && bytes.Equal(old.raw, e.raw) {
			continue
		}
		changed = true
		if e.boundary || ok && old.boundary {
			return next, reset, nil
		}
		islands[e.island] = true
		if ok {
			islands[old.island] = true
		}
	}
	for id, old := range previous.entries {
		if _, ok := next.entries[id]; ok {
			continue
		}
		changed = true
		if old.boundary {
			return next, reset, nil
		}
		islands[old.island] = true
	}
	result := LayoutInvalidation{Eligible: true}
	if changed {
		dirty := map[ID]bool{}
		for id, e := range next.entries {
			if e.boundary || islands[e.island] {
				dirty[id] = true
			}
		}
		for id, e := range previous.entries {
			if e.boundary || islands[e.island] {
				dirty[id] = true
			}
		}
		for id := range dirty {
			result.Dirty = append(result.Dirty, id)
		}
		slices.SortFunc(result.Dirty, func(a, b ID) int {
			if a.Session < b.Session || a.Session == b.Session && a.Local < b.Local {
				return -1
			}
			if a == b {
				return 0
			}
			return 1
		})
	}
	return next, result, nil
}

func (d *Document) layoutEntry(id ID) (layoutSource, bool, error) {
	n, ok := d.nodeValue(id)
	if !ok {
		return layoutSource{}, false, nil
	}
	if n.Internal || n.HasSymbol || n.IsSlotContent || n.ComponentSet || n.OverrideKey != nil || n.hasVariableBindings || n.hasVariableModes {
		return layoutSource{}, false, nil
	}
	boundary := false
	switch n.Kind {
	case "DOCUMENT", "CANVAS":
		boundary = true
		if n.Stack.Direction != "" && n.Stack.Direction != "NONE" {
			return layoutSource{}, false, nil
		}
		if n.Kind == "DOCUMENT" && (id != d.root || n.HasParent) || n.Kind == "CANVAS" && (!n.HasParent || n.Parent != d.root) {
			return layoutSource{}, false, nil
		}
	case "FRAME", "GROUP", "RECTANGLE", "ELLIPSE", "TEXT":
		if !n.HasParent {
			return layoutSource{}, false, nil
		}
	default:
		return layoutSource{}, false, nil
	}
	i, ok := d.compactRecordIndex(id)
	if !ok || i < 0 || i >= len(d.records) {
		return layoutSource{}, false, nil
	}
	entry := layoutSource{raw: d.records[i], parent: n.Parent, boundary: boundary, kind: n.Kind, index: i}
	return entry, true, nil
}
func (d *Document) checkLocalLayoutRecord(ctx context.Context, id ID) (bool, error) {
	supported := true
	e := d.VisitFields(ctx, id, func(f *kiwi.Field, raw []byte) error {
		// Reject any shared resource, component, plugin or unknown field.
		// A new embedded schema feature must be reviewed before cache reuse.
		if !localLayoutField(f.Name) {
			supported = false
			return nil
		}
		if f.Name == "textData" {
			return visitRecord(ctx, f, raw, func(sub *kiwi.Field, _ []byte) error {
				if sub.Name != "characters" {
					supported = false
				}
				return nil
			})
		}
		return nil
	})
	if e != nil {
		return false, e
	}
	if !supported {
		return false, nil
	}
	return true, nil
}

// Only literal geometry and local typography fields participate in this
// cache. Paint is always resolved anew, but its top-level payload may exist.
func localLayoutField(name string) bool {
	switch name {
	case "guid", "phase", "type", "name", "visible", "parentIndex", "size", "transform",
		"opacity", "cornerRadius", "frameMaskDisabled", "locked", "mask", "maskType", "blendMode",
		"horizontalConstraint", "verticalConstraint", "cornerSmoothing", "rectangleCornerRadiiIndependent",
		"rectangleTopLeftCornerRadius", "rectangleTopRightCornerRadius", "rectangleBottomLeftCornerRadius", "rectangleBottomRightCornerRadius",
		"minSize", "maxSize", "targetAspectRatio", "fillPaints", "strokePaints", "strokeWeight", "strokeAlign", "strokeCap", "strokeJoin", "dashPattern",
		"borderStrokeWeightsIndependent", "borderTopWeight", "borderRightWeight", "borderBottomWeight", "borderLeftWeight",
		"textData", "fontSize", "fontName", "textAutoResize", "textAlignHorizontal", "textAlignVertical", "textDecoration", "textCase", "maxLines", "textTruncation",
		"lineHeight", "letterSpacing", "paragraphSpacing", "paragraphIndent", "listSpacing", "hangingList", "resizeToFit", "backgroundColor",
		"stackJustify", "stackCounterAlign", "stackVerticalPadding", "stackHorizontalPadding", "stackPadding", "stackMode", "stackSpacing", "stackCounterSpacing", "stackPrimarySizing", "stackCounterSizing", "stackPrimaryAlignItems", "stackCounterAlignItems", "stackCounterAlignContent",
		"stackPaddingTop", "stackPaddingRight", "stackPaddingBottom", "stackPaddingLeft", "stackWrap", "stackChildPrimaryGrow", "stackChildAlignSelf", "stackPositioning", "stackReverseZIndex":
		return true
	default:
		// Additional stack field spellings are intentionally not admitted by a
		// prefix match; a future dependency-affecting field must be reviewed.
		return false
	}
}
