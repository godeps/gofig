package codec

import (
	"context"
	"errors"
	"fmt"
	"reflect"

	"github.com/godeps/gofig/codec/kiwi"
)

type palettePaintEdit struct {
	index  int
	fields map[string][]byte
	counts map[[3]byte]PaintCount
}

// PaletteChanges 保存实际写入的图层和颜料计数，以及遍历所得的跳过结果。
type PaletteChanges struct {
	Layers  []PaletteLayer
	Updated int
	Counts  map[[3]byte]PaintCount
}

// ReplacePaletteColors 在一个事务内同时替换子树内匹配的纯色。
func (d *Document) ReplacePaletteColors(
	ctx context.Context,
	root ID,
	occurrence string,
	replacements map[[3]byte]Color,
) (PaletteChanges, error) {
	layers, err := NewStyleResolver(d).ReadPalette(ctx, root, occurrence)
	if err != nil {
		return PaletteChanges{}, err
	}
	result := PaletteChanges{Layers: layers}
	err = d.Edit(func(draft *Document) error {
		var err error
		result.Updated, result.Counts, err = draft.replacePaletteColors(ctx, layers, replacements)
		return err
	})
	if err != nil {
		return PaletteChanges{}, err
	}
	return result, nil
}

func (d *Document) replacePaletteColors(
	ctx context.Context,
	layers []PaletteLayer,
	replacements map[[3]byte]Color,
) (int, map[[3]byte]PaintCount, error) {
	counts := make(map[[3]byte]PaintCount)
	instances := make(map[ID][]palettePaintEdit)
	var updated int
	collect := func(edit palettePaintEdit) {
		updated++
		for key, count := range edit.counts {
			total := counts[key]
			total.Fills += count.Fills
			total.Strokes += count.Strokes
			counts[key] = total
		}
	}
	for i, layer := range layers {
		if layer.SkipReason != "" {
			continue
		}
		if err := ctx.Err(); err != nil {
			return 0, nil, err
		}
		edit, err := layer.plan(ctx, i, replacements)
		if err != nil {
			return 0, nil, err
		}
		if len(edit.fields) == 0 {
			continue
		}
		if layer.path != nil {
			instances[layer.owner] = append(instances[layer.owner], edit)
			continue
		}
		for _, fields := range paletteFields {
			if _, changed := edit.fields[fields.value]; changed && d.node.Field(fields.reference) != nil {
				edit.fields[fields.reference] = nil
			}
		}
		node := d.nodeRef(layer.owner)
		next, err := d.node.Rewrite(ctx, d.records[node.recordIndex], edit.fields)
		if err != nil {
			return 0, nil, err
		}
		d.records[node.recordIndex], d.edited = next, true
		collect(edit)
	}
	for id, edits := range instances {
		if err := d.applyPaletteInstance(ctx, id, layers, edits); err != nil {
			if ctx.Err() != nil {
				return 0, nil, ctx.Err()
			}
			for _, edit := range edits {
				layers[edit.index].SkipReason = paletteInstance
			}
			continue
		}
		for _, edit := range edits {
			collect(edit)
		}
	}
	return updated, counts, nil
}

func (layer PaletteLayer) plan(
	ctx context.Context,
	index int,
	replacements map[[3]byte]Color,
) (palettePaintEdit, error) {
	edit := palettePaintEdit{index: index}
	for i, list := range layer.lists {
		for _, solid := range list.solids {
			if _, found := replacements[PaletteRGBKey(solid.color)]; !found {
				continue
			}
			if edit.fields == nil {
				edit.fields = make(map[string][]byte)
				edit.counts = make(map[[3]byte]PaintCount)
			}
			raw, err := list.recolor(ctx, replacements, edit.counts, i == 1)
			if err != nil {
				return palettePaintEdit{}, err
			}
			edit.fields[paletteFields[i].value] = raw
			break
		}
	}
	return edit, nil
}

func (list palettePaintList) recolor(
	ctx context.Context,
	replacements map[[3]byte]Color,
	counts map[[3]byte]PaintCount,
	stroke bool,
) ([]byte, error) {
	var records [][]byte
	var solids int
	err := list.field.VisitRecords(ctx, list.raw, func(def *kiwi.Definition, raw []byte) error {
		position := len(records)
		records = append(records, raw)
		if solids >= len(list.solids) || list.solids[solids].index != position {
			return nil
		}
		solid := list.solids[solids]
		solids++
		key := PaletteRGBKey(solid.color)
		color, replace := replacements[key]
		if !replace {
			return nil
		}
		color.A = solid.color.A
		if !validColor(color) || def.Field("color") == nil {
			return errors.New("FIG 纯色无法安全替换")
		}
		value := map[string]any{"r": color.R, "g": color.G, "b": color.B, "a": color.A}
		encoded, err := def.Field("color").EncodeValue(ctx, value)
		if err != nil {
			return err
		}
		patch := map[string][]byte{"color": encoded}
		if solid.detach {
			opacity := def.Field("opacity")
			if opacity == nil || def.Field("colorVar") == nil {
				return errors.New("FIG 颜料缺少可分离的颜色变量字段")
			}
			patch["colorVar"] = nil
			patch["opacity"], err = opacity.EncodeValue(ctx, solid.opacity)
			if err != nil {
				return err
			}
		}
		records[position], err = def.Rewrite(ctx, raw, patch)
		if err != nil {
			return err
		}
		count := counts[key]
		if stroke {
			count.Strokes++
		} else {
			count.Fills++
		}
		counts[key] = count
		return nil
	})
	if err != nil {
		return nil, err
	}
	return list.field.EncodeRecords(records)
}

func (d *Document) applyPaletteInstance(
	ctx context.Context,
	id ID,
	layers []PaletteLayer,
	edits []palettePaintEdit,
) error {
	record, err := d.paletteInstanceRecord(ctx, id)
	if err != nil {
		return err
	}
	def := record.array.RecordArrayElement()
	expected := make(map[string]map[string][]byte, len(edits))
	for _, edit := range edits {
		layer := layers[edit.index]
		position, exists := record.last[InstancePathKey(layer.path)]
		var original []byte
		if exists {
			original = record.rows[position]
		}
		row, err := instancePaletteRow(ctx, def, layer.path, original, edit.fields)
		if err != nil {
			return err
		}
		if exists {
			record.rows[position] = row
		} else {
			if len(record.rows) >= paletteLimit {
				return kiwi.ErrLimit
			}
			record.rows = append(record.rows, row)
		}
		expected[layer.ID] = edit.fields
	}
	raw, err := record.array.EncodeRecords(record.rows)
	if err != nil {
		return err
	}
	symbol, err := record.definition.Rewrite(ctx, record.symbol, map[string][]byte{record.array.Name: raw})
	if err != nil {
		return err
	}
	index := d.nodeRef(id).recordIndex
	original := d.records[index]
	next, err := d.node.Rewrite(ctx, original, map[string][]byte{"symbolData": symbol})
	if err != nil {
		return err
	}
	d.records[index] = next
	if err := d.checkPaletteInstance(ctx, id, def, expected); err != nil {
		d.records[index] = original
		return err
	}
	d.edited = true
	return nil
}

func instancePaletteRow(
	ctx context.Context,
	def *kiwi.Definition,
	path []ID,
	row []byte,
	paints map[string][]byte,
) ([]byte, error) {
	if def == nil {
		return nil, errPaletteOverride
	}
	var err error
	if row == nil {
		guids := make([]any, len(path))
		for i, id := range path {
			guids[i] = encodeID(id)
		}
		row, err = def.Build(ctx, map[string]any{"guidPath": map[string]any{"guids": guids}})
		if err != nil {
			return nil, err
		}
	}
	patch := make(map[string][]byte, 2*len(paints))
	for _, fields := range paletteFields {
		raw, changed := paints[fields.value]
		if !changed {
			continue
		}
		ref := def.Field(fields.reference)
		if ref == nil {
			return nil, errPaletteOverride
		}
		// 同一行写入清除标记和新颜料，可覆盖内层放置或历史行的共享样式。
		patch[fields.reference], err = ref.EncodeValue(ctx, map[string]any{"guid": encodeID(unsetVectorStyleGUID)})
		if err != nil {
			return nil, err
		}
		patch[fields.value] = raw
	}
	return def.Rewrite(ctx, row, patch)
}

func (d *Document) checkPaletteInstance(
	ctx context.Context,
	id ID,
	def *kiwi.Definition,
	expected map[string]map[string][]byte,
) error {
	resolver := NewStyleResolver(d)
	err := d.WalkInstance(ctx, id, func(layer InstanceOccurrence, children func() error) error {
		changes, found := expected[layer.Path]
		if found {
			for i, fields := range paletteFields {
				raw, changed := changes[fields.value]
				if !changed {
					continue
				}
				want, err := readPaints(ctx, def.Field(fields.value), raw)
				if err != nil {
					return err
				}
				got, err := resolver.OccurrencePaints(ctx, layer, i == 1)
				if err != nil || !reflect.DeepEqual(got, want) {
					return fmt.Errorf("实例 %s 的颜料覆盖未生效", layer.Path)
				}
			}
			delete(expected, layer.Path)
		}
		return children()
	})
	if err != nil {
		return err
	}
	if len(expected) != 0 {
		return errPaletteOverride
	}
	return nil
}
