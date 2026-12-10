package codec

import (
	"context"
	"errors"
	"slices"

	"github.com/godeps/gofig/codec/kiwi"
)

// TextFormat 保存整层的文字排版属性。
type TextFormat struct {
	Horizontal string
	Vertical   string
	AutoResize string
	Direction  string
	Decoration string
	Appearance DecorationAppearance
	Case       string
	Truncate   bool
	MaxLines   int32
}

// OccurrenceMaxLines 读取放置上的行数声明。明确的零值清除从内层继承的限制。
func (edit InstanceEdit) OccurrenceMaxLines(kind string) (lines int32, declared bool, err error) {
	value, declared := edit.Presentation["maxLines"]
	if !declared {
		return 0, false, nil
	}
	lines, ok := value.(int32)
	if !ok || lines < 0 || edit.IsDerivedRecord() || kind != "TEXT" && kind != "VECTOR" {
		return 0, true, errors.New("实例字段 maxLines 的来源、类型或行数无效")
	}
	return lines, true, nil
}

// EffectiveLineLimit 区分关闭截断、按文本框截断和显式行数限制。
func (f TextFormat) EffectiveLineLimit() int32 {
	if !f.Truncate {
		return -1
	}
	return f.MaxLines
}

// TextLength 保存归一化的 FIG 文字长度。空单位表示自动行高。
type TextLength struct {
	Value float32 `json:"value"`
	Unit  string  `json:"unit"`
}

// Pixels 使用当前字号求得像素长度。自动行高用零交给字体决定。
func (length TextLength) Pixels(fontSize float32) float32 {
	switch length.Unit {
	case "PIXELS":
		return length.Value
	case "PERCENT":
		return length.Value * fontSize / 100
	default:
		return 0
	}
}

func defaultTextFormat() TextFormat {
	return TextFormat{Horizontal: "LEFT", Vertical: "TOP", AutoResize: "NONE", Direction: "AUTO", Decoration: "NONE", Case: "ORIGINAL"}
}

func readTextFormat(ctx context.Context, node *Node, fields []kiwi.EncodedField) (TextFormat, error) {
	format := defaultTextFormat()
	for _, item := range fields {
		if decorationField(item.Field.Name) {
			v, err := item.Field.DecodeValue(ctx, item.Data, 65_536)
			if err != nil {
				return format, err
			}
			if !format.Appearance.apply(item.Field.Name, v) {
				format.Appearance.Unsupported = true
			}
			continue
		}
		var value *string
		switch item.Field.Name {
		case "textAlignHorizontal":
			value = &format.Horizontal
		case "textAlignVertical":
			value = &format.Vertical
		case "textAutoResize":
			value = &format.AutoResize
		case "textDecoration":
			value = &format.Decoration
		case "textCase":
			value = &format.Case
		case "lineHeight", "letterSpacing":
			length, err := readTextLength(ctx, item.Field, item.Data)
			if err != nil {
				return format, err
			}
			if item.Field.Name == "letterSpacing" {
				if length.Unit != "PIXELS" {
					length.Unit = "PERCENT"
				}
				node.LetterSpacing = length
			} else {
				switch {
				case length.Unit == "PERCENT" && length.Value == 100:
					// FIG 使用 100% 保存自动行高。
				case length.Unit == "RAW":
					node.LineHeight = TextLength{Unit: "PERCENT", Value: length.Value * 100}
				default:
					node.LineHeight = length
				}
			}
		case "textTruncation":
			mode, err := readEnum(ctx, item.Field, item.Data)
			if err != nil {
				return format, err
			}
			format.Truncate = mode == "ENDING"
		case "maxLines":
			lines, err := readScalar[int32](ctx, item.Field, item.Data)
			if err != nil {
				return format, err
			}
			format.MaxLines = max(0, lines)
		case "pluginData":
			err := item.Field.VisitRecords(ctx, item.Data, func(def *kiwi.Definition, raw []byte) error {
				key, direction, err := textDirectionEntry(ctx, def, raw)
				if key && slices.Contains([]string{"AUTO", "LTR", "RTL"}, direction) {
					format.Direction = direction
				}
				return err
			})
			if err != nil {
				return format, err
			}
		}
		if value != nil {
			decoded, err := readEnum(ctx, item.Field, item.Data)
			if err != nil {
				return format, err
			}
			*value = decoded
		}
	}
	return format, nil
}

func readTextLength(ctx context.Context, field *kiwi.Field, raw []byte) (TextLength, error) {
	var length TextLength
	err := visitRecord(ctx, field, raw, func(item *kiwi.Field, value []byte) error {
		var err error
		switch item.Name {
		case "value":
			length.Value, err = readScalar[float32](ctx, item, value)
		case "units":
			length.Unit, err = readEnum(ctx, item, value)
		}
		return err
	})
	return length, err
}

func textDirectionEntry(ctx context.Context, def *kiwi.Definition, raw []byte) (bool, string, error) {
	entry, err := readPluginDataEntry(ctx, def, raw)
	return entry.PluginID == "open-pencil" && entry.Key == "textDirection", entry.Value, err
}

// SetTextFormat 修改文字层的基础排版属性，保留字符样式及插件数据。
func (d *Document) SetTextFormat(ctx context.Context, id ID, format TextFormat) error {
	node := d.mutableNode(id)
	if node != nil && node.Kind == "TEXT_PATH" {
		return errors.New("路径文字需要额外保真排版能力")
	}
	if node == nil || node.Kind != "TEXT" {
		return errors.New("文字排版需要原生文字图层")
	}
	style, err := NewStyleResolver(d).TextStyle(ctx, id)
	if err != nil {
		return err
	}
	if !SupportsTextCase(format.Case) {
		return errors.New("不支持此文字大小写格式")
	}
	current := style.ApplyText(*node)
	if current.TextFormat == format {
		return nil
	}
	if err := d.checkTextRunEdit(ctx, current, false); err != nil {
		return err
	}
	updates := map[string][]byte{}
	// 修改样式管辖的装饰或大小写时解除引用，同时保留样式提供的其他属性。
	detach := style.Kind == "TEXT" && style.Node.Kind == "TEXT" && (current.TextFormat.Decoration != format.Decoration || current.TextFormat.Case != format.Case)
	if detach {
		updates["styleIdForText"] = nil
		for _, name := range [...]string{"fontName", "fontSize", "lineHeight", "letterSpacing", "textCase",
			"textDecorationStyle", "textDecorationSkipInk", "textDecorationThickness", "textUnderlineOffset", "textDecorationFillPaints"} {
			if value, found := style.Fields[name]; found {
				updates[name], err = d.node.Field(name).EncodeValue(ctx, value)
				if err != nil {
					return err
				}
			}
		}
		if current.TextFormat.Decoration != node.TextFormat.Decoration {
			field := d.node.Field("textDecoration")
			if field == nil {
				return errors.New("文件 schema 缺少共享样式的文字装饰字段")
			}
			updates[field.Name], err = field.EncodeValue(ctx, current.TextFormat.Decoration)
			if err != nil {
				return err
			}
		}
	}
	raw := d.records[node.recordIndex]
	textData, err := lookupField(ctx, d.node, raw, "textData")
	if err != nil {
		return err
	}
	if textData != nil {
		textField := d.node.Field("textData")
		patched, err := updateLiteralText(ctx, textField.RecordDefinition(), textData, node.Text)
		if err != nil {
			return err
		}
		updates["textData"] = patched
	}
	for _, property := range []struct{ name, before, after string }{
		{"textAlignHorizontal", current.TextFormat.Horizontal, format.Horizontal},
		{"textAlignVertical", current.TextFormat.Vertical, format.Vertical},
		{"textAutoResize", current.TextFormat.AutoResize, format.AutoResize},
		{"textDecoration", current.TextFormat.Decoration, format.Decoration},
		{"textCase", current.TextFormat.Case, format.Case},
		{"textTruncation", truncationName(current.TextFormat.Truncate), truncationName(format.Truncate)},
	} {
		if property.before == property.after {
			continue
		}
		field := d.node.Field(property.name)
		if field == nil {
			return errors.New("文件 schema 缺少指定的原生文字排版字段")
		}
		updates[property.name], err = field.EncodeValue(ctx, property.after)
		if err != nil {
			return err
		}
	}
	if format.MaxLines != node.TextFormat.MaxLines {
		field := d.node.Field("maxLines")
		if field == nil {
			return errors.New("文件 schema 缺少文字行数上限字段")
		}
		updates[field.Name] = nil
		if format.MaxLines != 0 {
			updates[field.Name], err = field.EncodeValue(ctx, format.MaxLines)
			if err != nil {
				return err
			}
		}
	}
	if format.Direction != node.TextFormat.Direction {
		updates["pluginData"], err = d.patchDirection(ctx, raw, "textDirection", format.Direction)
		if err != nil {
			return err
		}
	}
	if err := d.invalidateTextLayout(ctx, raw, updates); err != nil {
		return err
	}
	patched, err := d.node.Rewrite(ctx, raw, updates)
	if err != nil {
		return err
	}
	if err := d.checkPlacedBooleanEdits(ctx, d.nodeRef(node.Parent)); err != nil {
		return err
	}
	d.records[node.recordIndex] = patched
	d.edited = true
	if detach {
		*node = current
	} else if style.Kind == "TEXT" && style.Node.Kind == "TEXT" {
		format.Decoration = node.TextFormat.Decoration
		format.Case = node.TextFormat.Case
	}
	node.TextFormat = format
	d.invalidateBooleansAbove(node)
	return nil
}

func truncationName(truncate bool) string {
	if truncate {
		return "ENDING"
	}
	return "DISABLED"
}

func (d *Document) patchDirection(ctx context.Context, node []byte, key, direction string) ([]byte, error) {
	return patchDirectionEntry(ctx, d.node, node, key, direction, false)
}

func patchDirectionEntry(
	ctx context.Context, def *kiwi.Definition, node []byte, key, direction string, explicitAuto bool,
) ([]byte, error) {
	field := def.Field("pluginData")
	if field == nil || !slices.Contains([]string{"AUTO", "LTR", "RTL"}, direction) {
		return nil, errors.New("文件方向无效或当前 schema 不支持保存")
	}
	raw, err := lookupField(ctx, def, node, field.Name)
	if err != nil {
		return nil, err
	}
	var unchanged [][]byte
	if raw != nil {
		if err := field.VisitRecords(ctx, raw, func(def *kiwi.Definition, record []byte) error {
			entry, err := readPluginDataEntry(ctx, def, record)
			if entry.PluginID != "open-pencil" || entry.Key != key {
				unchanged = append(unchanged, record)
			}
			return err
		}); err != nil {
			return nil, err
		}
	}
	if direction == "AUTO" && !explicitAuto {
		if len(unchanged) == 0 {
			return nil, nil
		}
		return field.EncodeRecords(unchanged)
	}
	addition, err := field.EncodeValue(ctx, []any{map[string]any{"pluginID": "open-pencil", "key": key, "value": direction}})
	if err != nil {
		return nil, err
	}
	err = field.VisitRecords(ctx, addition, func(_ *kiwi.Definition, record []byte) error {
		unchanged = append(unchanged, record)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return field.EncodeRecords(unchanged)
}
