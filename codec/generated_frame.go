package codec

import (
	"context"
	"fmt"
	"strings"

	"github.com/godeps/gofig/codec/kiwi"
)

// GeneratedFrame holds the fields of a FigJam generated layer and the virtual slots
// owned by its template. Neither projected records nor synthetic children are saved.
type GeneratedFrame struct {
	Fields map[string]any
	Slots  map[uint32]GeneratedSlot
}

// GeneratedSlot separates user-authored overrides from cached placement, glyphs and routes.
type GeneratedSlot struct {
	Authored map[string]any
	Derived  map[string]any
}

// Record returns the properties consumed by a virtual layer. Only layout and shape caches
// come from the derived record; painting and editable text belong to the authored record.
func (s GeneratedSlot) Record() map[string]any {
	record := make(map[string]any, len(s.Authored)+4)
	for key, value := range s.Authored {
		if key != "guidPath" {
			record[key] = value
		}
	}
	for _, name := range []string{"size", "transform", "vectorData", "derivedTextData"} {
		if v, found := s.Derived[name]; found {
			record[name] = v
		}
	}
	return record
}

// GeneratedFrame reads FigJam's virtual slot records (session 40000000) for sticky notes,
// shapes with text and connectors. Ordinary source layers do not have generated frames.
func (d *Document) GeneratedFrame(ctx context.Context, id ID) (*GeneratedFrame, error) {
	n, ok := d.Node(id)
	if !ok {
		return nil, fmt.Errorf("missing FIG layer %s", id)
	}
	if !n.IsGeneratedFrame() {
		return nil, nil
	}
	frame := &GeneratedFrame{Fields: make(map[string]any), Slots: make(map[uint32]GeneratedSlot)}
	err := d.VisitFields(ctx, id, func(field *kiwi.Field, raw []byte) error {
		switch field.Name {
		case "nodeGenerationData", "derivedImmutableFrameData":
			value, err := field.DecodeValue(ctx, raw, 4_000_000)
			if err != nil {
				return err
			}
			record, _ := value.(map[string]any)
			entries, _ := record["overrides"].([]any)
			for _, item := range entries {
				entry, _ := item.(map[string]any)
				key, ok := generatedSlotKey(entry)
				if !ok {
					continue
				}
				slot := frame.Slots[key]
				if field.Name == "nodeGenerationData" {
					slot.Authored = entry
				} else {
					slot.Derived = entry
				}
				frame.Slots[key] = slot
			}
		default:
			if generatedConnectorField(field.Name) || strings.HasPrefix(field.Name, "shape") ||
				field.Name == "hideAuthor" || field.Name == "autoRename" {
				value, err := field.DecodeValue(ctx, raw, 100_000)
				if err != nil {
					return err
				}
				frame.Fields[field.Name] = value
			}
		}
		return nil
	})
	for key, appearance := range d.generatedAppearance[id] {
		slot := frame.Slots[key]
		if slot.Authored != nil {
			for field, value := range appearance {
				if value == nil {
					delete(slot.Authored, field)
				} else {
					slot.Authored[field] = value
				}
			}
			frame.Slots[key] = slot
		}
	}
	return frame, err
}

func generatedSlotKey(entry map[string]any) (uint32, bool) {
	path, _ := entry["guidPath"].(map[string]any)
	guids, _ := path["guids"].([]any)
	if len(guids) != 1 {
		return 0, false
	}
	id, ok := styleGUID(guids[0])
	return id.Local, ok && id.Session == 40_000_000
}

func generatedConnectorField(name string) bool {
	return strings.HasPrefix(name, "connector")
}

// GeneratedNode decodes a virtual slot with the same scalar, text and font defaults as a real
// source layer, using its owner's id for resource and variable resolution.
func (d *Document) GeneratedNode(ctx context.Context, owner ID, slot GeneratedSlot, kind string) (Node, error) {
	record := slot.Record()
	record["type"], record["guid"] = kind, encodeID(owner)
	var fields []kiwi.EncodedField
	for name, value := range record {
		field := d.node.Field(name)
		if field == nil {
			continue
		}
		encoded, err := field.EncodeValue(ctx, value)
		if err != nil {
			return Node{}, err
		}
		fields = append(fields, kiwi.EncodedField{Field: field, Data: encoded})
	}
	node, _, err := readNode(ctx, fields)
	if err != nil {
		return Node{}, err
	}
	return *node, nil
}

// GeneratedGeometry reads a cached fill or stroke outline from the generated slot.
// The original blob table remains authoritative, including the saved connector arrowheads.
func (d *Document) GeneratedGeometry(ctx context.Context, slot GeneratedSlot, stroke bool) ([]GeometryPath, error) {
	name := "fillGeometry"
	if stroke {
		name = "strokeGeometry"
	}
	raw, ok := slot.Derived[name]
	if !ok {
		return nil, nil
	}
	field := d.node.Field(name)
	if field == nil {
		return nil, fmt.Errorf("missing native %s field", name)
	}
	encoded, err := field.EncodeValue(ctx, raw)
	if err != nil {
		return nil, err
	}
	return d.readGeometry(ctx, field, encoded)
}

// GeneratedNetwork reads the routed centerline of a connector when the saved stroke outline is absent.
func (d *Document) GeneratedNetwork(ctx context.Context, slot GeneratedSlot, width, height float32) (*VectorNetwork, error) {
	raw, ok := slot.Derived["vectorData"]
	if !ok {
		return nil, nil
	}
	field := d.node.Field("vectorData")
	if field == nil {
		return nil, fmt.Errorf("missing native vectorData field")
	}
	encoded, err := field.EncodeValue(ctx, raw)
	if err != nil {
		return nil, err
	}
	return d.readVectorData(ctx, field, encoded, VectorPoint{X: float64(width), Y: float64(height)}, false)
}
