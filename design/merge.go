package design

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"maps"
	"slices"
)

type Change struct {
	NodeID string   `json:"nodeId"`
	Kind   string   `json:"kind"`
	Fields []string `json:"fields,omitempty"`
}
type Conflict struct {
	NodeID string         `json:"nodeId"`
	Field  string         `json:"field"`
	Kind   string         `json:"kind"`
	Base   jsontext.Value `json:"base,omitempty"`
	Ours   jsontext.Value `json:"ours,omitempty"`
	Theirs jsontext.Value `json:"theirs,omitempty"`
}
type DiffResult struct {
	Changes       []Change `json:"changes"`
	AddedAssets   []string `json:"addedAssets"`
	RemovedAssets []string `json:"removedAssets"`
}

func fields(n Node) (map[string]jsontext.Value, error) {
	raw, e := canonical(n)
	if e != nil {
		return nil, e
	}
	var f map[string]jsontext.Value
	if e = json.Unmarshal(raw, &f); e != nil {
		return nil, e
	}
	return f, nil
}
func keys[V any](groups ...map[string]V) []string {
	all := map[string]bool{}
	for _, group := range groups {
		for k := range group {
			all[k] = true
		}
	}
	out := make([]string, 0, len(all))
	for k := range all {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}
func equalNode(a Node, hasA bool, b Node, hasB bool) (bool, error) {
	if !hasA || !hasB {
		return hasA == hasB, nil
	}
	x, e := canonical(a)
	if e != nil {
		return false, e
	}
	y, e := canonical(b)
	return bytes.Equal(x, y), e
}
func Diff(ctx context.Context, a, b *Document) (DiffResult, error) {
	result := DiffResult{Changes: []Change{}, AddedAssets: []string{}, RemovedAssets: []string{}}
	if !sameCompatibility(a, b) {
		return result, errors.New("compatibility sources differ")
	}
	if a.manifest.DocumentID != b.manifest.DocumentID {
		return result, errors.New("different native document identities")
	}
	for _, id := range keys(a.nodes, b.nodes) {
		if e := ctx.Err(); e != nil {
			return result, e
		}
		left, hasLeft := a.nodes[id]
		right, hasRight := b.nodes[id]
		switch {
		case !hasLeft:
			result.Changes = append(result.Changes, Change{NodeID: id, Kind: "add"})
		case !hasRight:
			result.Changes = append(result.Changes, Change{NodeID: id, Kind: "remove"})
		default:
			x, e := fields(left)
			if e != nil {
				return result, e
			}
			y, e := fields(right)
			if e != nil {
				return result, e
			}
			var changed []string
			for _, key := range keys(x, y) {
				if !bytes.Equal(x[key], y[key]) {
					changed = append(changed, key)
				}
			}
			if len(changed) > 0 {
				result.Changes = append(result.Changes, Change{NodeID: id, Kind: "update", Fields: changed})
			}
		}
	}
	for _, id := range keys(a.assets, b.assets) {
		_, x := a.assets[id]
		_, y := b.assets[id]
		if !x {
			result.AddedAssets = append(result.AddedAssets, id)
		} else if !y {
			result.RemovedAssets = append(result.RemovedAssets, id)
		}
	}
	return result, nil
}
func asJSON(n Node, ok bool) jsontext.Value {
	if !ok {
		return jsontext.Value("null")
	}
	v, _ := canonical(n)
	return bytes.TrimSpace(v)
}
func value(v jsontext.Value) jsontext.Value {
	if v == nil {
		return jsontext.Value("null")
	}
	return bytes.Clone(v)
}

// Merge uses conservative atomic field boundaries. Parent and order are one
// placement unit. Unresolved conflicts or invalid merged graphs never publish.
func Merge(ctx context.Context, base, ours, theirs *Document, resolutions map[string]string) (*Document, []Conflict, error) {
	for _, d := range []*Document{base, ours, theirs} {
		if e := d.Validate(ctx); e != nil {
			return nil, nil, e
		}
		if !sameCompatibility(base, d) {
			return nil, nil, errors.New("compatibility sources differ")
		}
		if d.manifest.DocumentID != base.manifest.DocumentID {
			return nil, nil, errors.New("different document identities")
		}
	}
	result := &Document{children: &childCache{}, manifest: base.Metadata(), nodes: map[string]Node{}, assets: maps.Clone(base.assets)}
	result.compatibilityObjects = maps.Clone(base.compatibilityObjects)
	// Content-addressed assets are immutable. Retain unreferenced blobs until
	// a separate explicit garbage-collection command is introduced.
	maps.Copy(result.assets, ours.assets)
	maps.Copy(result.assets, theirs.assets)
	conflicts := []Conflict{}
	choose := func(c Conflict) string {
		key := c.NodeID + "." + c.Field
		switch resolutions[key] {
		case "ours":
			return "ours"
		case "theirs":
			return "theirs"
		default:
			conflicts = append(conflicts, c)
			return ""
		}
	}
	for _, id := range keys(base.nodes, ours.nodes, theirs.nodes) {
		if e := ctx.Err(); e != nil {
			return nil, nil, e
		}
		b, bok := base.nodes[id]
		o, ook := ours.nodes[id]
		t, tok := theirs.nodes[id]
		eqOT, e := equalNode(o, ook, t, tok)
		if e != nil {
			return nil, nil, e
		}
		eqBO, e := equalNode(b, bok, o, ook)
		if e != nil {
			return nil, nil, e
		}
		eqBT, e := equalNode(b, bok, t, tok)
		if e != nil {
			return nil, nil, e
		}
		if eqOT || eqBT {
			if ook {
				result.nodes[id] = cloneNode(o)
			}
			continue
		}
		if eqBO {
			if tok {
				result.nodes[id] = cloneNode(t)
			}
			continue
		}
		if !bok || !ook || !tok {
			kind := "delete_update"
			if !bok {
				kind = "add_collision"
			}
			switch choose(Conflict{NodeID: id, Field: "node", Kind: kind, Base: asJSON(b, bok), Ours: asJSON(o, ook), Theirs: asJSON(t, tok)}) {
			case "ours":
				if ook {
					result.nodes[id] = cloneNode(o)
				}
			case "theirs":
				if tok {
					result.nodes[id] = cloneNode(t)
				}
			}
			continue
		}
		bf, e := fields(b)
		if e != nil {
			return nil, nil, e
		}
		of, e := fields(o)
		if e != nil {
			return nil, nil, e
		}
		tf, e := fields(t)
		if e != nil {
			return nil, nil, e
		}
		// Collapse the coupled placement fields into one comparison.
		for _, m := range []map[string]jsontext.Value{bf, of, tf} {
			p := map[string]jsontext.Value{"parent": value(m["parent"]), "order": value(m["order"])}
			raw, e := json.Marshal(p, json.Deterministic(true))
			if e != nil {
				return nil, nil, e
			}
			m["placement"] = raw
			delete(m, "parent")
			delete(m, "order")
		}
		merged := map[string]jsontext.Value{}
		for _, key := range keys(bf, of, tf) {
			bv, ov, tv := bf[key], of[key], tf[key]
			var selected jsontext.Value
			switch {
			case bytes.Equal(ov, tv) || bytes.Equal(bv, tv):
				selected = ov
			case bytes.Equal(bv, ov):
				selected = tv
			default:
				switch choose(Conflict{NodeID: id, Field: key, Kind: "field_update", Base: value(bv), Ours: value(ov), Theirs: value(tv)}) {
				case "ours":
					selected = ov
				case "theirs":
					selected = tv
				}
			}
			if selected != nil {
				merged[key] = selected
			}
		}
		if len(conflicts) > 0 {
			continue
		}
		var placement map[string]jsontext.Value
		if e = json.Unmarshal(merged["placement"], &placement); e != nil {
			return nil, nil, e
		}
		delete(merged, "placement")
		merged["order"] = placement["order"]
		if !bytes.Equal(placement["parent"], []byte("null")) {
			merged["parent"] = placement["parent"]
		}
		raw, e := json.Marshal(merged, json.Deterministic(true))
		if e != nil {
			return nil, nil, e
		}
		var node Node
		if e = json.Unmarshal(raw, &node, json.RejectUnknownMembers(true)); e != nil {
			return nil, nil, e
		}
		result.nodes[id] = node
	}
	if len(conflicts) > 0 {
		return nil, conflicts, nil
	}
	if e := result.Validate(ctx); e != nil {
		return nil, nil, fmt.Errorf("merged graph invalid: %w", e)
	}
	return result, conflicts, nil
}
