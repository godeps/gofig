package codec

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/godeps/gofig/codec/kiwi"
)

// PageSummary is the structural page directory, without decoded paint,
// typography, instance, or layout projections.
type PageSummary struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Internal bool   `json:"internalOnly"`
	Layers   int    `json:"childCount"`
}

// pageRecord holds only fields necessary to verify the parent graph and page
// directory. In particular, a directory query need not allocate a full Node
// or a child slice for every component and instance.
type pageRecord struct {
	id, parent                ID
	kind, name, position      string
	hasParent, internal, slot bool
	children                  int
	state                     uint8
	depth                     int
}

func InspectPages(ctx context.Context, archive *Archive) ([]PageSummary, error) {
	canvas, e := archive.ReadCanvas(ctx)
	if e != nil {
		return nil, e
	}
	schema, e := kiwi.DecodeSchema(ctx, canvas.Schema)
	if e != nil {
		return nil, e
	}
	message, e := schema.Message("Message")
	if e != nil {
		return nil, e
	}
	records := make([]pageRecord, 0)
	index := map[ID]int{}
	e = message.ScanRecordArrayWithCount(ctx, canvas.Data, "nodeChanges", func(count uint32) {
		hint := int(min(count, 65536))
		records = make([]pageRecord, 0, hint)
		index = make(map[ID]int, hint)
	}, func(_ *kiwi.Definition, _ []byte, fields []kiwi.EncodedField) error {
		var node Node
		var hasID bool
		var phase string
		var nameField *kiwi.Field
		var nameBytes []byte
		for _, f := range fields {
			switch f.Field.Name {
			case "name":
				nameField, nameBytes = f.Field, f.Data
			case "guid", "phase", "type", "parentIndex", "internalOnly", "isSlotContent":
				if e := readNodeField(ctx, &node, f, &hasID, &phase); e != nil {
					return fmt.Errorf("page directory field %s: %w", f.Field.Name, e)
				}
			}
		}
		if !hasID || phase == "REMOVED" {
			return nil
		}
		if _, ok := index[node.ID]; ok {
			return fmt.Errorf("duplicate FIG node %s", node.ID)
		}
		if node.Kind == "CANVAS" && nameField != nil {
			var err error
			node.Name, err = readScalar[string](ctx, nameField, nameBytes)
			if err != nil {
				return err
			}
		}
		index[node.ID] = len(records)
		records = append(records, pageRecord{id: node.ID, parent: node.Parent, kind: node.Kind, name: node.Name, position: node.Position, hasParent: node.HasParent, internal: node.Internal, slot: node.IsSlotContent})
		return nil
	}, nil)
	if e != nil {
		return nil, e
	}
	root := -1
	for i := range records {
		if e := ctx.Err(); e != nil {
			return nil, e
		}
		n := &records[i]
		if n.kind == "DOCUMENT" {
			if root != -1 || n.hasParent {
				return nil, errors.New("FIG root is not unique or has a parent")
			}
			root = i
		}
		if n.hasParent {
			if p, ok := index[n.parent]; ok && !(records[p].kind == "CANVAS" && n.slot) {
				records[p].children++
			}
		}
	}
	if root == -1 {
		return nil, errors.New("FIG document root missing")
	}
	// Identical depth/cycle semantics to Document.validateParents, but use
	// record-local state rather than a second map and per-node child slices.
	path := make([]int, 0, 32)
	for i := range records {
		if e := ctx.Err(); e != nil {
			return nil, e
		}
		path = path[:0]
		depth := 0
		current := i
		for {
			n := &records[current]
			if n.state != 0 {
				if n.state == 1 {
					return nil, fmt.Errorf("FIG parent cycle: %s", n.id)
				}
				depth = n.depth
				break
			}
			n.state = 1
			path = append(path, current)
			if len(path) > 256 {
				return nil, errors.New("FIG parent depth exceeds 256")
			}
			if !n.hasParent {
				break
			}
			next, ok := index[n.parent]
			if !ok {
				break
			}
			current = next
		}
		for _, at := range slices.Backward(path) {
			depth++
			if depth > 256 {
				return nil, errors.New("FIG parent depth exceeds 256")
			}
			records[at].depth = depth
			records[at].state = 2
		}
	}
	pages := make([]int, 0)
	for i, n := range records {
		if n.kind == "CANVAS" && n.hasParent && n.parent == records[root].id {
			pages = append(pages, i)
		}
	}
	if len(pages) == 0 {
		return nil, errors.New("FIG page missing")
	}
	slices.SortStableFunc(pages, func(a, b int) int { return strings.Compare(records[a].position, records[b].position) })
	out := make([]PageSummary, 0, len(pages))
	for _, i := range pages {
		n := records[i]
		out = append(out, PageSummary{ID: n.id.String(), Name: n.name, Internal: n.internal, Layers: n.children})
	}
	return out, nil
}
