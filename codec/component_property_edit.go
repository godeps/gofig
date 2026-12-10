package codec

import (
	"context"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/godeps/gofig/codec/kiwi"
)

// SetComponentProperty 写入单次放置的文字或可见性赋值。它保留主组件、其他放置和未知字段。
func (d *Document) SetComponentProperty(ctx context.Context, instance, property ID, value any) error {
	node, found := d.Node(instance)
	if !found || node.Kind != "INSTANCE" || node.Locked || node.Internal {
		return fmt.Errorf("图层 %s 不是可编辑实例", instance)
	}
	root, err := d.InstanceRoot(ctx, instance)
	if err != nil {
		return err
	}
	var kind string
	if err := NewComponentDefinitionResolver(d).propertyDefinitions(ctx, root.Definition, func(row map[string]any) {
		if id, ok := ComponentPropertyID(row["id"]); ok && id == property && row["isDeleted"] != true && kind == "" {
			kind, _ = row["type"].(string)
		}
	}); err != nil {
		return err
	}
	fields := make(map[string]any, 1)
	switch kind {
	case "TEXT":
		content, ok := value.(string)
		if !ok || len(content) > 1<<20 || !utf8.ValidString(content) || strings.ContainsRune(content, 0) {
			return fmt.Errorf("组件属性 %s 需要有效文字", property)
		}
		fields["textValue"] = map[string]any{"characters": content}
	case "BOOL", "BOOLEAN":
		visible, ok := value.(bool)
		if !ok {
			return fmt.Errorf("组件属性 %s 需要布尔值", property)
		}
		fields["boolValue"] = visible
	default:
		return fmt.Errorf("实例 %s 缺少可编辑的文字或布尔属性 %s", instance, property)
	}

	// 先记住原放置的显示值，避免把不能在原生布局中生效的编辑写进文件。
	before, err := d.componentPropertyTargets(ctx, instance, property)
	if err != nil {
		return err
	}
	if len(before) == 0 {
		return fmt.Errorf("实例 %s 的属性 %s 缺少可编辑图层引用", instance, property)
	}
	if content, ok := value.(string); ok {
		var styled, changed bool
		for _, target := range before {
			styled = styled || HasTextRuns(target.PropertyTextData)
			changed = changed || target.Layer.Text != content
		}
		if styled {
			if changed {
				return fmt.Errorf("组件属性 %s 的分段文字变更需要保存新的放置排版", property)
			}
			return nil
		}
	}
	index := d.nodeRef(instance).recordIndex
	original := d.records[index]
	patched, err := d.patchComponentAssignment(ctx, original, property, fields)
	if err != nil {
		return err
	}
	d.records[index] = patched
	after, err := d.componentPropertyTargets(ctx, instance, property)
	if err == nil {
		err = d.checkEditedComponentTargets(before, after, value)
	}
	if err == nil && kind == "TEXT" {
		patched, err = d.clearEditedPropertyTextLayout(ctx, instance, patched, before, after)
	}
	if err != nil {
		d.records[index] = original
		return err
	}
	d.records[index] = patched
	d.edited = true
	return nil
}

// clearEditedPropertyTextLayout 删除发生字符变化的本次放置缓存，保留该行的其余字段。
func (d *Document) clearEditedPropertyTextLayout(ctx context.Context, instance ID, raw []byte, before, after map[string]InstanceOccurrence) ([]byte, error) {
	var changed []string
	for path, target := range after {
		if target.Layer.Text != before[path].Layer.Text {
			_, relative, _ := strings.Cut(path, "/")
			changed = append(changed, relative)
		}
	}
	if len(changed) == 0 {
		return raw, nil
	}
	field := d.node.Field("derivedSymbolData")
	if field == nil {
		return raw, nil
	}
	data, err := lookupField(ctx, d.node, raw, field.Name)
	if err != nil || data == nil {
		return raw, err
	}
	geometry, err := d.InstanceGeometry(ctx, instance)
	if err != nil {
		return nil, err
	}
	geometry, err = d.ResolveInstanceEdits(ctx, geometry)
	if err != nil {
		return nil, err
	}
	paths := make(map[string]bool, len(changed))
	for _, relative := range changed {
		if edit := geometry.Derived[relative]; edit.TextMetrics != nil {
			paths[InstancePathKey(edit.Path)] = true
		}
	}
	if len(paths) == 0 {
		return raw, nil
	}
	var records [][]byte
	err = field.VisitRecords(ctx, data, func(def *kiwi.Definition, row []byte) error {
		guid, err := lookupField(ctx, def, row, "guidPath")
		if err != nil {
			return err
		}
		path, err := readInstancePath(ctx, def.Field("guidPath"), guid)
		if err != nil {
			return err
		}
		if paths[InstancePathKey(path)] {
			row, err = def.Rewrite(ctx, row, map[string][]byte{"derivedTextData": nil})
			if err != nil {
				return err
			}
		}
		records = append(records, row)
		return nil
	})
	if err != nil {
		return nil, err
	}
	encoded, err := field.EncodeRecords(records)
	if err != nil {
		return nil, err
	}
	return d.node.Rewrite(ctx, raw, map[string][]byte{field.Name: encoded})
}

func (d *Document) patchComponentAssignment(ctx context.Context, original []byte, id ID,
	value map[string]any) ([]byte, error) {
	field := d.node.Field("componentPropAssignments")
	if field == nil {
		return nil, fmt.Errorf("文件 schema 不支持写入组件属性赋值")
	}
	var records [][]byte
	var definition *kiwi.Definition
	selected := -1
	raw, err := lookupField(ctx, d.node, original, field.Name)
	if err != nil {
		return nil, err
	}
	if raw != nil {
		err := field.VisitRecords(ctx, raw, func(def *kiwi.Definition, raw []byte) error {
			guid, err := lookupField(ctx, def, raw, "defID")
			if err != nil {
				return err
			}
			if guid != nil {
				assigned, err := readID(ctx, def.Field("defID"), guid)
				if err != nil {
					return err
				}
				if assigned == id {
					definition, selected = def, len(records)
				}
			}
			records = append(records, raw)
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	if selected == -1 {
		row := map[string]any{"defID": encodeID(id), "value": value}
		addition, err := field.EncodeValue(ctx, []any{row})
		if err != nil {
			return nil, err
		}
		err = field.VisitRecords(ctx, addition, func(_ *kiwi.Definition, record []byte) error {
			records = append(records, record)
			return nil
		})
		if err != nil {
			return nil, err
		}
	} else {
		valueField := definition.Field("value")
		if valueField == nil {
			return nil, fmt.Errorf("文件 schema 缺少组件属性字面量字段")
		}
		encoded, err := valueField.EncodeValue(ctx, value)
		if err != nil {
			return nil, err
		}
		changes := map[string][]byte{"value": encoded}
		for _, field := range []string{"varValue", "legacyDerivedTextData"} {
			if definition.Field(field) != nil {
				changes[field] = nil
			}
		}
		records[selected], err = definition.Rewrite(ctx, records[selected], changes)
		if err != nil {
			return nil, err
		}
	}
	encoded, err := field.EncodeRecords(records)
	if err != nil {
		return nil, err
	}
	return d.node.Rewrite(ctx, original, map[string][]byte{field.Name: encoded})
}

func (d *Document) componentPropertyTargets(ctx context.Context, instance, property ID) (map[string]InstanceOccurrence, error) {
	targets := make(map[string]InstanceOccurrence)
	err := d.WalkInstance(ctx, instance, func(occurrence InstanceOccurrence, children func() error) error {
		_, relative, child := strings.Cut(occurrence.Path, "/")
		if !child {
			return children()
		}
		if strings.ContainsRune(relative, '/') {
			return nil // 嵌套实例的属性有独立作用域。
		}
		refs, err := d.componentReferences(ctx, occurrence.Layer.ID)
		if err != nil {
			return err
		}
		for _, ref := range refs {
			if ref.ID == property && (ref.Field == "VISIBLE" || ref.Field == "TEXT_DATA") {
				targets[occurrence.Path] = occurrence
				break
			}
		}
		return children()
	})
	return targets, err
}

func (d *Document) checkEditedComponentTargets(before, after map[string]InstanceOccurrence, value any) error {
	for path, prior := range before {
		target, found := after[path]
		if !found {
			return fmt.Errorf("编辑后的组件属性缺少图层 %s", path)
		}
		old, node := prior.Layer, target.Layer
		if d.IsBooleanOperand(node.ID) && (old.Visible != node.Visible || old.Text != node.Text) {
			return fmt.Errorf("实例操作数 %s 的属性更改需要重算放置的布尔轮廓", path)
		}
		switch value := value.(type) {
		case bool:
			if node.Visible != value {
				return fmt.Errorf("组件属性被图层 %s 的显式可见性覆盖", path)
			}
			if parent := d.nodeRef(node.Parent); parent != nil && old.Visible != node.Visible &&
				!node.LayoutAbsolute && automaticOccurrence(*parent) {
				return fmt.Errorf("组件图层 %s 的可见性变更需要重新计算自动布局", path)
			}
		case string:
			if node.Text != value {
				return fmt.Errorf("组件属性被图层 %s 的显式文字覆盖", path)
			}
			if old.Text != node.Text && (node.TextFormat.AutoResize == "WIDTH_AND_HEIGHT" || node.TextFormat.AutoResize == "HEIGHT") {
				return fmt.Errorf("组件图层 %s 的文字变更需要重新计算放置尺寸", path)
			}
		}
	}
	return nil
}
