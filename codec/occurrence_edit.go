package codec

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/godeps/gofig/codec/kiwi"
)

// OccurrenceAppearanceChange 表示写入实例放置记录的外观覆盖。
type OccurrenceAppearanceChange struct {
	Opacity *float32
	Fill    *Color
}

// SetOccurrenceAppearance 修改现有实例后代的透明度或纯色填充，并验证写回后的有效值。
func (d *Document) SetOccurrenceAppearance(
	ctx context.Context,
	path string,
	change OccurrenceAppearanceChange,
) error {
	return d.SetOccurrenceContent(ctx, path, OccurrenceContentChange{Opacity: change.Opacity, Fill: change.Fill})
}

// OccurrenceContentChange 指定实例后代可独立保存的覆盖。空指针保留该字段。
type OccurrenceContentChange struct {
	Text, Name           *string
	FontSize, FontWeight *float32
	Visible              *bool
	Opacity              *float32
	Fill                 *Color
	Format               *OccurrenceTextFormatChange
	resizeText           bool
}

// SetOccurrenceContent 将覆盖保存到路径对应的外层实例放置。
func (d *Document) SetOccurrenceContent(ctx context.Context, path string, change OccurrenceContentChange) error {
	id, relative, err := parseOccurrenceEditPath(path)
	if err != nil {
		return err
	}
	if change == (OccurrenceContentChange{}) {
		return nil
	}
	if opacity := change.Opacity; opacity != nil && (!finite(*opacity) || *opacity < 0 || *opacity > 1) {
		return errors.New("实例子层透明度必须介于 0 和 1 之间")
	}
	if change.Fill != nil && !validColor(*change.Fill) {
		return errors.New("实例子层填充颜色无效")
	}
	target, err := d.occurrenceContentTarget(ctx, id, path, change)
	if err != nil {
		return err
	}
	if change.Fill != nil && !supportsOccurrenceSolidFill(target.Layer) {
		return errors.New("该实例子层的填充需要额外保真编辑能力")
	}
	if change.Opacity != nil || change.Visible != nil {
		for _, edit := range target.Edits {
			bindings, err := edit.PropertyVariableEntries()
			if err != nil {
				return err
			}
			if change.Opacity != nil && bindings["OPACITY"] != nil {
				return errors.New("实例子层透明度由变量覆盖控制")
			}
			if change.Visible != nil && bindings["VISIBLE"] != nil {
				return errors.New("实例子层可见性由变量覆盖控制")
			}
		}
	}
	patch, err := d.occurrenceContentPatch(ctx, id, target, change)
	if err != nil {
		return err
	}
	return d.commitOccurrenceContent(ctx, id, relative, patch, func() error {
		return d.checkOccurrenceContent(ctx, id, path, change)
	})
}

func (d *Document) commitOccurrenceContent(
	ctx context.Context, id ID, relative string, patch occurrenceContentPatch, check func() error,
) error {
	next, err := d.rewriteOccurrenceContent(ctx, id, relative, patch)
	if err != nil {
		return err
	}
	index := d.nodeRef(id).recordIndex
	original := d.records[index]
	d.records[index] = next
	if err := check(); err != nil {
		d.records[index] = original
		return err
	}
	d.edited = true
	return nil
}

func (d *Document) occurrenceAppearanceTarget(ctx context.Context, id ID, path string) (InstanceOccurrence, error) {
	return d.occurrenceContentTarget(ctx, id, path, OccurrenceContentChange{})
}

func (d *Document) occurrenceContentTarget(
	ctx context.Context, id ID, path string, change OccurrenceContentChange,
) (InstanceOccurrence, error) {
	target, _, err := d.occurrenceContentTargetWithParent(ctx, id, path, change)
	return target, err
}

func (d *Document) occurrenceContentTargetWithParent(
	ctx context.Context, id ID, path string, change OccurrenceContentChange,
) (InstanceOccurrence, Node, error) {
	var target InstanceOccurrence
	var parent, targetParent Node
	var protected bool
	for node := d.nodeRef(id); node != nil && node.HasParent; node = d.nodeRef(node.Parent) {
		if node.Locked || node.Internal || node.IsMask || d.IsBooleanOperand(node.ID) {
			return target, targetParent, errors.New("实例放置被锁定或需要重算蒙版或布尔轮廓")
		}
	}
	err := d.WalkInstance(ctx, id, func(layer InstanceOccurrence, children func() error) error {
		prior, priorParent := protected, parent
		protected = prior || layer.Layer.Locked || layer.Layer.Internal
		protected = protected || layer.Layer.IsMask || d.IsBooleanOperand(layer.Layer.ID)
		defer func() { protected, parent = prior, priorParent }()
		if layer.Path == path {
			if protected {
				return errors.New("实例子层不可编辑或需要重算蒙版或布尔轮廓")
			}
			relayout := change.Visible != nil && *change.Visible != layer.Layer.Visible
			relayout = relayout || change.resizeText || change.editsText() && occurrenceTextAutoSize(layer.Layer)
			if relayout && (parent.IsFittedGroup() || parent.autoLayout() && !layer.Layer.LayoutAbsolute) {
				return errors.New("实例子层的覆盖需要重排父容器")
			}
			target, targetParent = layer, parent
		}
		parent = layer.Layer
		return children()
	})
	if err != nil {
		return InstanceOccurrence{}, Node{}, err
	}
	if target.Path == "" {
		return InstanceOccurrence{}, Node{}, errors.New("实例子层不存在")
	}
	return target, targetParent, nil
}

func supportsOccurrenceSolidFill(node Node) bool {
	switch node.Kind {
	case "RECTANGLE", "ROUNDED_RECTANGLE", "ELLIPSE", "STAR", "REGULAR_POLYGON", "FRAME":
		return true
	default:
		return false
	}
}

func (d *Document) rewriteOccurrenceContent(
	ctx context.Context,
	id ID,
	relative string,
	patch occurrenceContentPatch,
) ([]byte, error) {
	geometry, err := d.InstanceGeometry(ctx, id)
	if err != nil {
		return nil, err
	}
	geometry, err = d.ResolveInstanceEdits(ctx, geometry)
	if err != nil {
		return nil, err
	}
	path, err := paletteOverridePath(geometry, id.String()+"/"+relative)
	if err != nil {
		return nil, err
	}
	record, err := d.paletteInstanceRecord(ctx, id)
	if err != nil {
		return nil, err
	}
	def := record.array.RecordArrayElement()
	if def == nil {
		return nil, errors.New("文件 schema 缺少实例覆盖记录")
	}
	position, exists := record.last[InstancePathKey(path)]
	var row []byte
	if exists {
		row = record.rows[position]
	}
	paints := make(map[string][]byte)
	for name, values := range patch.paints {
		paints[name], err = encodeOccurrenceField(ctx, def, name, values)
		if err != nil {
			return nil, err
		}
	}
	row, err = instancePaletteRow(ctx, def, path, row, paints)
	if err != nil {
		return nil, err
	}
	row, err = patch.rewrite(ctx, def, row)
	if err != nil {
		return nil, err
	}
	if exists {
		record.rows[position] = row
	} else {
		if len(record.rows) >= min(paletteLimit, 20_000) {
			return nil, kiwi.ErrLimit
		}
		record.rows = append(record.rows, row)
	}
	if patch.invalidatesText() && def.Field("derivedTextData") != nil {
		key := InstancePathKey(path)
		for i, prior := range record.rows {
			if i == position && exists {
				continue
			}
			guid, err := lookupField(ctx, def, prior, "guidPath")
			if err != nil {
				return nil, err
			}
			ids, err := readInstancePath(ctx, def.Field("guidPath"), guid)
			if err != nil {
				return nil, err
			}
			if InstancePathKey(ids) == key {
				record.rows[i], err = def.Rewrite(ctx, prior, map[string][]byte{"derivedTextData": nil})
				if err != nil {
					return nil, err
				}
			}
		}
	}
	raw, err := record.array.EncodeRecords(record.rows)
	if err != nil {
		return nil, err
	}
	symbol, err := record.definition.Rewrite(ctx, record.symbol, map[string][]byte{record.array.Name: raw})
	if err != nil {
		return nil, err
	}
	original := d.records[d.nodeRef(id).recordIndex]
	clearDerived := patch.clearDerived
	if patch.invalidatesText() {
		clearDerived = append(clearDerived, "derivedTextData")
	}
	if len(clearDerived) != 0 {
		original, err = d.clearOccurrenceDerivedFields(ctx, original, geometry.Derived[relative].Path, clearDerived)
		if err != nil {
			return nil, err
		}
	}
	return d.node.Rewrite(ctx, original, map[string][]byte{"symbolData": symbol})
}

func encodeOccurrenceField(ctx context.Context, def *kiwi.Definition, name string, value any) ([]byte, error) {
	field := def.Field(name)
	if field == nil {
		return nil, fmt.Errorf("实例覆盖记录缺少字段 %q", name)
	}
	return field.EncodeValue(ctx, value)
}

func (d *Document) checkOccurrenceContent(
	ctx context.Context,
	id ID,
	path string,
	change OccurrenceContentChange,
) error {
	target, err := d.occurrenceAppearanceTarget(ctx, id, path)
	if err != nil {
		return err
	}
	if change.Opacity != nil && target.Layer.Opacity != *change.Opacity {
		return errors.New("实例子层透明度覆盖未生效")
	}
	if change.Name != nil && target.Layer.Name != *change.Name {
		return errors.New("实例子层名称覆盖未生效")
	}
	if change.Visible != nil && target.Layer.Visible != *change.Visible {
		return errors.New("实例子层可见性覆盖未生效")
	}
	if change.Text != nil && target.OccurrenceCharacters() != *change.Text {
		return errors.New("实例子层文字覆盖未生效")
	}
	styles := NewStyleResolver(d)
	if change.Fill != nil {
		paints, err := styles.OccurrencePaints(ctx, target, false)
		if err != nil {
			return err
		}
		if len(paints) != 1 || paints[0].Kind != "SOLID" || paints[0].Bound || paints[0].Color != *change.Fill {
			return errors.New("实例子层填充覆盖未生效")
		}
	}
	return d.checkOccurrencePresentation(ctx, target)
}

func (d *Document) checkOccurrencePresentation(ctx context.Context, target InstanceOccurrence) error {
	if !target.HasDerivedPresentation() {
		return nil
	}
	strokes, err := NewStyleResolver(d).OccurrencePaints(ctx, target, true)
	if err != nil {
		return err
	}
	return target.CheckDerivedPresentation(ctx, d, slices.ContainsFunc(strokes, func(paint Paint) bool {
		return paint.Visible && (paint.Opacity > 0 || paint.Bound)
	}))
}
