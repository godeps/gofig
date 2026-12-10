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

// InspectPages scans the structural index without retaining editable node state.
func InspectPages(ctx context.Context, archive *Archive) ([]PageSummary, error) {
	result, e := scanDirectory(ctx, archive, nil)
	return result.pages, e
}

// LookupLayer decodes one requested layer and verifies the document's wire
// stream and structural index. It does not run the full semantic decoder on
// unrelated nodes. Use OpenDocument for edits or complete semantic validation.
func LookupLayer(ctx context.Context, archive *Archive, id ID) (Node, int, bool, error) {
	result, e := scanDirectory(ctx, archive, &id)
	if e != nil {
		return Node{}, 0, false, e
	}
	if result.selected == nil {
		return Node{}, result.count, false, nil
	}
	return *result.selected, result.count, true, nil
}

type directoryResult struct {
	pages    []PageSummary
	selected *Node
	count    int
}

func scanDirectory(ctx context.Context, archive *Archive, selected *ID) (directoryResult, error) {
	var result directoryResult
	canvas, e := archive.ReadCanvas(ctx)
	if e != nil {
		return result, e
	}
	schema, e := decodeCanvasSchema(ctx, canvas)
	if e != nil {
		return result, e
	}
	message, e := schema.Message("Message")
	if e != nil {
		return result, e
	}
	records := make([]pageRecord, 0)
	index := map[ID]int{}
	recordIndex := 0
	e = message.ScanRecordArrayWithCount(ctx, canvas.Data, "nodeChanges", func(count uint32) {
		hint := min(int(count), max(65536, len(canvas.Data)/64))
		records = make([]pageRecord, 0, hint)
		index = make(map[ID]int, hint)
	}, func(_ *kiwi.Definition, _ []byte, fields []kiwi.EncodedField) error {
		rawIndex := recordIndex
		recordIndex++
		var row pageRecord
		var hasID bool
		var phase string
		var nameField *kiwi.Field
		var nameBytes []byte
		for _, f := range fields {
			var err error
			switch f.Field.Name {
			case "name":
				nameField, nameBytes = f.Field, f.Data
			case "guid":
				row.id, err = readID(ctx, f.Field, f.Data)
				hasID = err == nil
			case "phase":
				phase, err = readEnum(ctx, f.Field, f.Data)
			case "type":
				row.kind, err = readEnum(ctx, f.Field, f.Data)
			case "parentIndex":
				err = visitRecord(ctx, f.Field, f.Data, func(field *kiwi.Field, raw []byte) error {
					var e error
					switch field.Name {
					case "guid":
						row.parent, e = readID(ctx, field, raw)
						row.hasParent = e == nil
					case "position":
						row.position, e = readScalar[string](ctx, field, raw)
					}
					return e
				})
			case "internalOnly":
				row.internal, err = readScalar[bool](ctx, f.Field, f.Data)
			case "isSlotContent":
				row.slot, err = readScalar[bool](ctx, f.Field, f.Data)
			}
			if err != nil {
				return fmt.Errorf("page directory field %s: %w", f.Field.Name, err)
			}
		}
		if !hasID || phase == "REMOVED" {
			return nil
		}
		if _, ok := index[row.id]; ok {
			return fmt.Errorf("duplicate FIG node %s", row.id)
		}
		if row.kind == "CANVAS" && nameField != nil {
			var err error
			row.name, err = readScalar[string](ctx, nameField, nameBytes)
			if err != nil {
				return err
			}
		}
		if selected != nil && row.id == *selected {
			node, removed, err := readNode(ctx, fields)
			if err != nil {
				return err
			}
			if node == nil || removed {
				return errors.New("selected FIG record differs from structural index")
			}
			node.recordIndex = rawIndex
			result.selected = node
		}
		index[row.id] = len(records)
		records = append(records, row)
		return nil
	}, nil)
	if e != nil {
		return result, e
	}
	root := -1
	for i := range records {
		if e := ctx.Err(); e != nil {
			return result, e
		}
		n := &records[i]
		if n.kind == "DOCUMENT" {
			if root != -1 || n.hasParent {
				return result, errors.New("FIG root is not unique or has a parent")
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
		return result, errors.New("FIG document root missing")
	}
	// Identical depth/cycle semantics to Document.validateParents, but use
	// record-local state rather than a second map and per-node child slices.
	path := make([]int, 0, 32)
	for i := range records {
		if e := ctx.Err(); e != nil {
			return result, e
		}
		path = path[:0]
		depth := 0
		current := i
		for {
			n := &records[current]
			if n.state != 0 {
				if n.state == 1 {
					return result, fmt.Errorf("FIG parent cycle: %s", n.id)
				}
				depth = n.depth
				break
			}
			n.state = 1
			path = append(path, current)
			if len(path) > 256 {
				return result, errors.New("FIG parent depth exceeds 256")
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
				return result, errors.New("FIG parent depth exceeds 256")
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
		return result, errors.New("FIG page missing")
	}
	slices.SortStableFunc(pages, func(a, b int) int { return strings.Compare(records[a].position, records[b].position) })
	out := make([]PageSummary, 0, len(pages))
	for _, i := range pages {
		n := records[i]
		out = append(out, PageSummary{ID: n.id.String(), Name: n.name, Internal: n.internal, Layers: n.children})
	}
	result.pages = out
	result.count = len(records)
	if result.selected != nil {
		// Same source-order and slot-content filtering as linkHierarchy.
		for _, n := range records {
			if n.hasParent && n.parent == result.selected.ID && !(result.selected.Kind == "CANVAS" && n.slot) {
				result.selected.Children = append(result.selected.Children, n.id)
			}
		}
		slices.SortStableFunc(result.selected.Children, func(a, b ID) int { return strings.Compare(records[index[a]].position, records[index[b]].position) })
	}
	return result, nil
}
