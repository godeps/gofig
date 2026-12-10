package codec

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/godeps/gofig/codec/kiwi"
)

type occurrenceContentPatch struct {
	fields       map[string]any
	paints       map[string][]any
	textData     []byte
	unbind       []string
	textFormat   bool
	direction    *string
	clearDerived []string
}

func (patch occurrenceContentPatch) invalidatesText() bool {
	return patch.textData != nil || patch.textFormat
}

func (c OccurrenceContentChange) editsText() bool {
	return c.Text != nil || c.FontSize != nil || c.FontWeight != nil
}

func occurrenceTextAutoSize(node Node) bool {
	return node.TextFormat.AutoResize == "WIDTH_AND_HEIGHT" || node.TextFormat.AutoResize == "HEIGHT"
}

// OccurrenceCharacters 返回实例覆盖中的字面文字。
func (o InstanceOccurrence) OccurrenceCharacters() string {
	for _, edit := range slices.Backward(o.Edits) {
		if text, ok := edit.TextData["characters"].(string); ok && !edit.IsDerivedRecord() {
			return text
		}
	}
	return o.Layer.Text
}

func (d *Document) occurrenceContentPatch(
	ctx context.Context, owner ID, target InstanceOccurrence, change OccurrenceContentChange,
) (occurrenceContentPatch, error) {
	patch := occurrenceContentPatch{fields: make(map[string]any)}
	if change.Fill != nil {
		patch.paints = map[string][]any{"fillPaints": {solidPaint(*change.Fill)}}
	}
	if change.Name != nil {
		if !utf8.ValidString(*change.Name) || len(*change.Name) > 4096 || strings.ContainsRune(*change.Name, 0) {
			return patch, errors.New("实例子层名称无效或超出长度")
		}
		patch.fields["name"] = *change.Name
	}
	if change.Visible != nil {
		patch.fields["visible"] = *change.Visible
	}
	if change.Opacity != nil {
		patch.fields["opacity"] = *change.Opacity
	}
	if !change.editsText() && change.Format == nil {
		return patch, nil
	}
	node := target.Layer
	if node.Kind != "TEXT" || len(target.FillOutline.Paths) != 0 || len(target.StrokeOutline.Paths) != 0 {
		return patch, errors.New("实例子层需要可重新排版的原生文字")
	}
	text := target.OccurrenceCharacters()
	if change.Text != nil {
		text = *change.Text
		patch.unbind = append(patch.unbind, "TEXT_DATA")
	}
	source := d.nodeRef(node.ID)
	if change.Text == nil {
		bindings, err := d.PropertyBindings(ctx, *source)
		if err != nil {
			return patch, err
		}
		textBinding := bindings["TEXT_DATA"]
		for _, edit := range target.Edits {
			entries, err := edit.PropertyVariableEntries()
			if err != nil {
				return patch, err
			}
			if entry, exists := entries["TEXT_DATA"]; exists {
				textBinding = entry
			}
		}
		if textBinding != nil {
			return patch, errors.New("修改绑定文字的样式需要同时指定实例文字")
		}
	}
	styles := NewStyleResolver(d)
	if err := styles.CheckComponentTextSource(ctx, *source, text); err != nil {
		return patch, fmt.Errorf("不能重新排版实例主文字: %w", err)
	}
	if change.Format != nil {
		change.Format.apply(&patch)
	}
	if !change.editsText() {
		return patch, nil
	}
	raw, err := d.encodeOccurrenceText(ctx, target, text)
	if err != nil {
		return patch, err
	}
	patch.textData = raw
	if change.FontSize == nil && change.FontWeight == nil {
		return patch, nil
	}
	style, err := styles.TextStyle(ctx, node.ID)
	if err != nil {
		return patch, err
	}
	hasPlacedStyle := slices.ContainsFunc(target.Edits, func(edit InstanceEdit) bool {
		return edit.Typography["styleIdForText"] != nil || edit.Typography["fontVariations"] != nil
	})
	if style.Kind != "" || source.HasFontAxes || hasPlacedStyle {
		return patch, errors.New("实例文字的共享样式或可变字体需要额外的排版覆盖")
	}
	if change.FontSize != nil {
		if !finite(*change.FontSize) || *change.FontSize < 1 {
			return patch, errors.New("实例文字字号无效")
		}
		placement, err := d.InstanceGeometry(ctx, owner)
		if err != nil {
			return patch, err
		}
		patch.fields["fontSize"] = *change.FontSize / placement.Scale
		patch.unbind = append(patch.unbind, "FONT_SIZE")
	}
	if change.FontWeight != nil {
		if !finite(*change.FontWeight) || *change.FontWeight < 100 || *change.FontWeight > 900 {
			return patch, errors.New("实例文字字重须在 100 到 900 之间")
		}
		if source.DetachedOpticalSize {
			return patch, errors.New("独立光学字号的字重覆盖需要匹配的具名字形")
		}
		for _, edit := range target.Edits {
			if raw := edit.Typography["fontName"]; raw != nil {
				family, style, err := OccurrenceFontName(raw)
				if err != nil {
					return patch, err
				}
				node.FontFamily, node.FontStyle = family, style
			}
		}
		setLiteralFontWeight(&node, *change.FontWeight)
		patch.fields["fontName"] = map[string]any{
			"family": node.FontFamily, "style": node.FontStyle, "postscript": node.FontPostScript,
		}
		patch.unbind = append(patch.unbind, "FONT_STYLE")
	}
	return patch, nil
}

func (d *Document) encodeOccurrenceText(ctx context.Context, target InstanceOccurrence, text string) ([]byte, error) {
	field := d.node.Field("textData")
	if field == nil || field.RecordDefinition() == nil {
		return nil, errors.New("文件 schema 缺少文字数据")
	}
	def := field.RecordDefinition()
	data := target.PropertyTextData
	for _, edit := range slices.Backward(target.Edits) {
		if edit.TextData != nil && !edit.IsDerivedRecord() {
			data = edit.TextData
			break
		}
	}
	var raw []byte
	var err error
	if data != nil {
		if RequiresPlacedTextDrawing(data) {
			return nil, errors.New("实例分段文字需要重新生成字符样式排版")
		}
		raw, err = def.Build(ctx, data)
	} else {
		source := d.nodeRef(target.Layer.ID)
		raw, err = lookupField(ctx, d.node, d.records[source.recordIndex], field.Name)
	}
	if err != nil {
		return nil, err
	}
	if raw == nil {
		raw = []byte{0}
	}
	return updateLiteralText(ctx, def, raw, text)
}

func (patch occurrenceContentPatch) rewrite(
	ctx context.Context, def *kiwi.Definition, row []byte,
) ([]byte, error) {
	fields := make(map[string][]byte, len(patch.fields)+3)
	for key, value := range patch.fields {
		raw, err := encodeOccurrenceField(ctx, def, key, value)
		if err != nil {
			return nil, err
		}
		fields[key] = raw
	}
	if patch.textData != nil {
		if def.Field("textData") == nil {
			return nil, errors.New("文件 schema 缺少实例文字覆盖")
		}
		fields["textData"] = patch.textData
	}
	if patch.invalidatesText() && def.Field("derivedTextData") != nil {
		fields["derivedTextData"] = nil
	}
	if patch.direction != nil {
		raw, err := patchDirectionEntry(ctx, def, row, "textDirection", *patch.direction, true)
		if err != nil {
			return nil, err
		}
		fields["pluginData"] = raw
	}
	if len(patch.unbind) != 0 {
		raw, err := occurrenceTextUnbind(ctx, def, row, patch.unbind)
		if err != nil {
			return nil, err
		}
		fields["parameterConsumptionMap"] = raw
	}
	if len(fields) == 0 {
		return row, nil
	}
	return def.Rewrite(ctx, row, fields)
}

func occurrenceTextUnbind(ctx context.Context, def *kiwi.Definition, row []byte, literals []string) ([]byte, error) {
	const fieldName = "parameterConsumptionMap"
	field := def.Field(fieldName)
	if field == nil || field.RecordDefinition() == nil {
		return nil, errors.New("文件 schema 不支持清除实例文字变量绑定")
	}
	raw, err := lookupField(ctx, def, row, fieldName)
	if err != nil {
		return nil, err
	}
	group := make(map[string]any)
	if raw != nil {
		value, err := field.DecodeValue(ctx, raw, 65_536)
		if err != nil {
			return nil, err
		}
		group = value.(map[string]any)
	}
	rows, _ := group["entries"].([]any)
	rows = slices.DeleteFunc(rows, func(item any) bool {
		entry, _ := item.(map[string]any)
		name, _ := entry["variableField"].(string)
		return slices.Contains(literals, name)
	})
	for _, name := range literals {
		// 空的 variableData 显式覆盖内层消费表中的绑定。
		rows = append(rows, map[string]any{"variableField": name})
	}
	group["entries"] = rows
	return field.EncodeValue(ctx, group)
}

func (d *Document) clearOccurrenceDerivedFields(
	ctx context.Context, original []byte, path []ID, names []string,
) ([]byte, error) {
	field := d.node.Field("derivedSymbolData")
	if field == nil || len(path) == 0 {
		return original, nil
	}
	raw, err := lookupField(ctx, d.node, original, field.Name)
	if err != nil || raw == nil {
		return original, err
	}
	records := make([][]byte, 0)
	var changed bool
	err = field.VisitRecords(ctx, raw, func(def *kiwi.Definition, row []byte) error {
		guid, err := lookupField(ctx, def, row, "guidPath")
		if err != nil {
			return err
		}
		current, err := readInstancePath(ctx, def.Field("guidPath"), guid)
		if err != nil {
			return err
		}
		if slices.Equal(current, path) {
			clear := make(map[string][]byte, len(names))
			for _, name := range names {
				if def.Field(name) != nil {
					clear[name] = nil
				}
			}
			row, err = def.Rewrite(ctx, row, clear)
			if err != nil {
				return err
			}
			changed = true
		}
		records = append(records, row)
		return nil
	})
	if err != nil || !changed {
		return original, err
	}
	next, err := field.EncodeRecords(records)
	if err != nil {
		return nil, err
	}
	return d.node.Rewrite(ctx, original, map[string][]byte{field.Name: next})
}
