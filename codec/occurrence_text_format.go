package codec

import (
	"context"
	"errors"
	"fmt"
	"slices"
)

// OccurrenceTextFormatChange 指定放置文字要保存的排版覆盖。空指针保留继承值。
type OccurrenceTextFormatChange struct {
	Horizontal, Vertical, AutoResize, Direction, Decoration, Case *string
}

func (change OccurrenceTextFormatChange) apply(patch *occurrenceContentPatch) {
	for _, field := range []struct {
		name  string
		value *string
	}{
		{name: "textAlignHorizontal", value: change.Horizontal},
		{name: "textAlignVertical", value: change.Vertical},
		{name: "textDecoration", value: change.Decoration},
		{name: "textCase", value: change.Case},
	} {
		if field.value != nil {
			patch.fields[field.name] = *field.value
		}
	}
	if change.AutoResize != nil {
		mode := *change.AutoResize
		patch.fields["textTruncation"] = truncationName(mode == "TRUNCATE")
		if mode == "TRUNCATE" {
			mode = "NONE"
		}
		patch.fields["textAutoResize"] = mode
	}
	patch.direction = change.Direction
	patch.textFormat = change != (OccurrenceTextFormatChange{})
}

// ApplyTextFormat 将排版字段应用到继承格式。字体、样式链接及其他排版属性由调用方解析。
func (edit InstanceEdit) ApplyTextFormat(format TextFormat) (TextFormat, error) {
	for _, field := range []struct {
		name    string
		target  *string
		choices []string
	}{
		{name: "textAlignHorizontal", target: &format.Horizontal, choices: []string{"LEFT", "CENTER", "RIGHT", "JUSTIFIED"}},
		{name: "textAlignVertical", target: &format.Vertical, choices: []string{"TOP", "CENTER", "BOTTOM"}},
		{name: "textAutoResize", target: &format.AutoResize, choices: []string{"NONE", "WIDTH_AND_HEIGHT", "HEIGHT", "TRUNCATE"}},
		{name: "textDecoration", target: &format.Decoration, choices: []string{"NONE", "UNDERLINE", "STRIKETHROUGH"}},
		{name: "textCase", target: &format.Case, choices: []string{"ORIGINAL", "UPPER", "LOWER", "TITLE"}},
	} {
		value, declared := edit.Typography[field.name]
		if !declared {
			continue
		}
		if text, ok := value.(string); ok && slices.Contains(field.choices, text) {
			*field.target = text
			continue
		}
		return format, fmt.Errorf("实例排版字段 %q 无效", field.name)
	}
	if mode, declared := edit.Typography["textTruncation"]; declared {
		if mode != "ENDING" && mode != "DISABLED" {
			return format, errors.New("实例文字截断方式无效")
		}
		format.Truncate = mode == "ENDING"
	}
	for _, entry := range edit.PluginData {
		if entry.PluginID == "open-pencil" && entry.Key == "textDirection" {
			if !slices.Contains([]string{"AUTO", "LTR", "RTL"}, entry.Value) {
				return format, errors.New("实例文字方向无效")
			}
			format.Direction = entry.Value
		}
	}
	return format, nil
}

// SetsTextDirection 报告该覆盖是否声明了文字方向。
func (edit InstanceEdit) SetsTextDirection() bool {
	return slices.ContainsFunc(edit.PluginData, func(entry PluginDataEntry) bool {
		return entry.PluginID == "open-pencil" && entry.Key == "textDirection"
	})
}

// SetOccurrenceTextSize 保存重新测量的局部文字框，拒绝需要重排父容器的尺寸变化。
func (d *Document) SetOccurrenceTextSize(ctx context.Context, path string, width, height float32) error {
	owner, relative, err := parseOccurrenceEditPath(path)
	if err != nil {
		return err
	}
	if !finite(width) || !finite(height) || width < 0 || height < 0 {
		return errors.New("实例文字尺寸无效")
	}
	target, err := d.occurrenceAppearanceTarget(ctx, owner, path)
	if err != nil {
		return err
	}
	if target.Layer.Kind != "TEXT" || !target.Layer.HasSize {
		return errors.New("实例尺寸编辑需要有尺寸的文字层")
	}
	if width == target.Layer.Width && height == target.Layer.Height {
		return nil
	}
	if _, err := d.occurrenceContentTarget(ctx, owner, path, OccurrenceContentChange{resizeText: true}); err != nil {
		return err
	}
	key, err := d.instanceGeometryWritePath(ctx, owner, relative)
	if err != nil {
		return err
	}
	index := d.nodeRef(owner).recordIndex
	original := d.records[index]
	patch := map[string]any{"size": map[string]any{"x": width, "y": height}}
	next, err := d.encodeDerivedInstanceGeometry(ctx, original, key, patch)
	if err != nil {
		return err
	}
	d.records[index] = next
	saved, err := d.occurrenceAppearanceTarget(ctx, owner, path)
	if err != nil || saved.Layer.Width != width || saved.Layer.Height != height {
		d.records[index] = original
		if err != nil {
			return err
		}
		return errors.New("实例文字尺寸覆盖未生效")
	}
	d.edited = true
	return nil
}
