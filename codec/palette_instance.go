package codec

import (
	"bytes"
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"sync"

	"github.com/godeps/gofig/codec/kiwi"
)

func (r *paletteReader) instance(ctx context.Context, node Node, target string) error {
	d := r.styles.document
	start, visited := len(r.layers), r.visited
	selected := target == ""
	parentScope := func() (*VariableScope, error) {
		variables, err := r.styles.Variables(ctx, nil)
		if err != nil {
			return nil, err
		}
		return variables.Scope(ctx, node.Parent)
	}
	var inherited string
	var geometry InstanceGeometry
	err := d.WalkInstance(ctx, node.ID, func(layer InstanceOccurrence, children func() error) error {
		if err := r.visit(ctx); err != nil {
			return err
		}
		reason, err := r.protection(ctx, layer.Layer, inherited)
		if err != nil {
			return err
		}
		// 放置变量作用域依次叠加定义、源图层和实例路径声明。
		outer := parentScope
		scope := sync.OnceValues(func() (*VariableScope, error) {
			current, err := outer()
			if err != nil {
				return nil, err
			}
			variables := r.styles.variables
			if layer.Definition != (ID{}) {
				current, err = variables.LocalScope(ctx, current, layer.Definition)
				if err != nil {
					return nil, err
				}
			}
			current, err = variables.LocalScope(ctx, current, layer.Layer.ID)
			if err != nil {
				return nil, err
			}
			for _, edit := range layer.Edits {
				current = current.WithModes(edit.VariableModes)
			}
			return current, nil
		})
		picked := selected || layer.Path == target
		if picked {
			r.layers = append(r.layers, PaletteLayer{ID: layer.Path, Name: layer.Layer.Name, SkipReason: reason, owner: node.ID})
			entry := &r.layers[len(r.layers)-1]
			if reason == "" {
				if geometry.Overrides == nil {
					geometry, err = d.InstanceGeometry(ctx, node.ID)
					if err != nil {
						return err
					}
					geometry, err = d.ResolveInstanceEdits(ctx, geometry)
					if err != nil {
						return err
					}
				}
				entry.path, err = paletteOverridePath(geometry, layer.Path)
				if err != nil {
					return err
				}
				if err := r.readLayer(ctx, entry, layer.Layer, &layer, scope); err != nil {
					return err
				}
			}
		}
		priorReason, priorSelected := inherited, selected
		inherited, parentScope, selected = reason, scope, picked
		err = children()
		inherited, parentScope, selected = priorReason, outer, priorSelected
		return err
	})
	if err == nil {
		if len(r.layers) == start {
			return errors.New("The palette root does not exist in this instance.")
		}
		return nil
	}
	if ctx.Err() != nil || errors.Is(err, errPaletteLimit) || errors.Is(err, kiwi.ErrLimit) {
		return err
	}
	if target != "" {
		return errors.New("The palette root is in an unsupported instance.")
	}
	// 展开失败时仍报告已经访问的放置以及真实子记录。未解析路径没有可报告的图层。
	if len(r.layers) == start {
		if r.visited == visited {
			if err := r.visit(ctx); err != nil {
				return err
			}
		}
		r.layers = append(r.layers, PaletteLayer{ID: node.ID.String(), Name: node.Name, SkipReason: paletteInstance})
	}
	for i := start; i < len(r.layers); i++ {
		entry := &r.layers[i]
		if entry.SkipReason == "" {
			entry.SkipReason = paletteInstance
		}
		entry.lists = [2]palettePaintList{}
	}
	for _, id := range slices.Backward(node.Children) {
		child, _ := d.Node(id)
		if err := r.layer(ctx, child, paletteInstance, ""); err != nil {
			return err
		}
	}
	return nil
}

func paletteOverridePath(geometry InstanceGeometry, fullPath string) ([]ID, error) {
	_, relative, found := strings.Cut(fullPath, "/")
	if !found {
		relative = geometry.Definition.String()
	}
	if edit, ok := geometry.Overrides[relative]; ok {
		return edit.Path, nil
	}
	if edit, ok := geometry.Derived[relative]; ok {
		return edit.Path, nil
	}
	var path []ID
	for segment := range strings.SplitSeq(relative, "/") {
		id, err := ParseID(segment)
		if err != nil {
			return nil, err
		}
		path = append(path, id)
	}
	return path, nil
}

func (r *paletteReader) occurrenceList(ctx context.Context, layer InstanceOccurrence, fields paintFields) (palettePaintList, error) {
	source := layer.FillSource
	if fields == strokeFields {
		source = layer.StrokeSource
	}
	for _, edit := range slices.Backward(layer.Edits) {
		paints, ref, later, only := edit.FillPaints, edit.FillStyle, edit.FillAfterStyle, edit.FillStyleOnly
		if fields == strokeFields {
			paints, ref, later, only = edit.StrokePaints, edit.StrokeStyle, edit.StrokeAfterStyle, edit.StrokeStyleOnly
		}
		// 同行样式优先，后续记录中的显式颜料优先于更早保存的样式。
		if later && paints != nil {
			return r.rawOccurrencePaints(ctx, layer.Path, edit.Path, fields, paints)
		}
		if ref != nil {
			style, err := r.styles.resolveStyle(ctx, ref, "FILL")
			if err != nil {
				return palettePaintList{}, err
			}
			if _, ok := style.Fields["fillPaints"]; ok {
				return r.layerList(ctx, style.Node.ID, fillFields, false)
			}
			if only && !activeVectorStyleReference(ref) {
				return r.layerList(ctx, source, fields, true)
			}
		}
		if paints != nil {
			return r.rawOccurrencePaints(ctx, layer.Path, edit.Path, fields, paints)
		}
		if ref != nil {
			if activeVectorStyleReference(ref) {
				return palettePaintList{}, errPaletteOverride
			}
			return r.layerList(ctx, source, fields, false)
		}
	}
	return r.layerList(ctx, source, fields, true)
}

func (r *paletteReader) rawOccurrencePaints(
	ctx context.Context,
	path string,
	rawPath []ID,
	fields paintFields,
	effective []Paint,
) (palettePaintList, error) {
	if len(effective) == 0 {
		return palettePaintList{}, nil
	}
	var source palettePaintList
	key := InstancePathKey(rawPath)
	for segment := range strings.SplitSeq(path, "/") {
		id, err := ParseID(segment)
		if err != nil {
			return palettePaintList{}, err
		}
		if node := r.styles.document.nodeRef(id); node == nil || node.Kind != "INSTANCE" {
			continue
		}
		record := r.instances[id]
		if record == nil {
			record, err = r.styles.document.paletteInstanceRecord(ctx, id)
			if err != nil {
				return palettePaintList{}, err
			}
			r.instances[id] = record
		}
		candidate := record.paints[key][fields]
		if candidate.raw == nil {
			continue
		}
		decoded, err := readPaints(ctx, candidate.field, candidate.raw)
		if err != nil {
			return palettePaintList{}, err
		}
		if !reflect.DeepEqual(decoded, effective) {
			continue
		}
		// 多个原始记录可能投影为相同外观。只有原始载荷也一致时才能复制其中一份。
		if source.raw != nil && !bytes.Equal(source.raw, candidate.raw) {
			return palettePaintList{}, errPaletteOverride
		}
		source = candidate
	}
	if source.raw == nil {
		return palettePaintList{}, errPaletteOverride
	}
	return source, nil
}

type paletteInstanceRecord struct {
	symbol     []byte
	definition *kiwi.Definition
	array      *kiwi.Field
	rows       [][]byte
	paints     map[string]map[paintFields]palettePaintList
	last       map[string]int
}

func (d *Document) paletteInstanceRecord(ctx context.Context, id ID) (*paletteInstanceRecord, error) {
	field := d.node.Field("symbolData")
	if field == nil {
		return nil, errPaletteOverride
	}
	symbol, err := lookupField(ctx, d.node, d.records[d.nodeRef(id).recordIndex], field.Name)
	if err != nil {
		return nil, err
	}
	def := field.RecordDefinition()
	if symbol == nil || def == nil || def.Field("symbolOverrides") == nil {
		return nil, errPaletteOverride
	}
	result := &paletteInstanceRecord{
		symbol: symbol, definition: def, array: def.Field("symbolOverrides"),
		paints: make(map[string]map[paintFields]palettePaintList), last: make(map[string]int),
	}
	raw, err := lookupField(ctx, def, symbol, result.array.Name)
	if err != nil || raw == nil {
		return result, err
	}
	err = result.array.VisitRecords(ctx, raw, func(def *kiwi.Definition, row []byte) error {
		if len(result.rows) >= paletteLimit {
			return kiwi.ErrLimit
		}
		result.rows = append(result.rows, row)
		pathField := def.Field("guidPath")
		pathRaw, err := lookupField(ctx, def, row, "guidPath")
		if err != nil || pathField == nil || pathRaw == nil {
			return errPaletteOverride
		}
		path, err := readInstancePath(ctx, pathField, pathRaw)
		if err != nil {
			return err
		}
		key := InstancePathKey(path)
		result.last[key] = len(result.rows) - 1
		return def.Visit(ctx, row, func(field *kiwi.Field, encoded []byte) error {
			for _, fields := range paletteFields {
				if field.Name == fields.value {
					if result.paints[key] == nil {
						result.paints[key] = make(map[paintFields]palettePaintList)
					}
					result.paints[key][fields] = palettePaintList{field: field, raw: encoded}
				}
			}
			return nil
		})
	})
	return result, err
}
