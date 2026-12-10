package codec

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"

	"github.com/godeps/gofig/codec/kiwi"
)

// SetTextTypography 修改整层字号和字重，保留原有的字符级覆盖。
func (d *Document) SetTextTypography(ctx context.Context, id ID, size, weight *float32) error {
	node := d.mutableNode(id)
	if node == nil || node.Kind != "TEXT" {
		return errors.New("字号和字重需要原生文字图层")
	}
	style, err := NewStyleResolver(d).TextStyle(ctx, id)
	if err != nil {
		return err
	}
	next := style.ApplyText(*node)
	values := make(map[string]any)
	var literals []string
	if size != nil {
		if !finite(*size) || *size < 1 {
			return errors.New("FIG 字号无效")
		}
		next.FontSize = *size
		values["fontSize"] = *size
		literals = append(literals, "FONT_SIZE")
	}
	if weight != nil {
		if !finite(*weight) || *weight < 100 || *weight > 900 {
			return errors.New("FIG 字重须在 100 到 900 之间")
		}
		setLiteralFontWeight(&next, *weight)
		values["fontName"] = map[string]any{"family": next.FontFamily, "style": next.FontStyle, "postscript": next.FontPostScript}
		literals = append(literals, "FONT_STYLE")
	}
	if err := d.checkTextRunEdit(ctx, *node, false); err != nil {
		return err
	}
	if style.Kind == "TEXT" && style.Node.Kind == "TEXT" {
		values["styleIdForText"] = nil
		for key, value := range style.Fields {
			switch key {
			case "styleType", "fillPaints", "effects", "layoutGrids":
				continue
			}
			if _, exists := values[key]; !exists {
				values[key] = value
			}
		}
	}
	updates, err := d.unbindProperties(ctx, node, literals...)
	if err != nil {
		return err
	}
	raw := d.records[node.recordIndex]
	textData, err := lookupField(ctx, d.node, raw, "textData")
	if err != nil {
		return err
	}
	if textData != nil {
		updates["textData"], err = updateLiteralText(ctx, d.node.Field("textData").RecordDefinition(), textData, node.Text)
		if err != nil {
			return err
		}
	}
	if err := d.invalidateTextLayout(ctx, raw, updates); err != nil {
		return err
	}
	patched, err := d.encodePatch(ctx, node, values, updates)
	if err != nil {
		return err
	}
	if err := d.checkPlacedBooleanEdits(ctx, d.nodeRef(node.Parent)); err != nil {
		return fmt.Errorf("修改文字尺寸: %w", err)
	}
	d.records[node.recordIndex], d.edited = patched, true
	*node = next
	d.invalidateBooleansAbove(node)
	return nil
}

// FIG 的 fontName 保存命名字形。无精确字形时沿用 Core 导出的标准字重档位。
func setLiteralFontWeight(node *Node, weight float32) {
	namedWeight := float32(math.Round(float64(weight)/100) * 100)
	before := node.FontStyle
	if !applyFontWeight(node, namedWeight) {
		_, italic := RecordedFontFace(node.FontFamily, before, nil)
		node.FontStyle, node.FontPostScript = "Regular", ""
		if italic {
			node.FontStyle = "Regular Italic"
		}
		applyFontWeight(node, namedWeight)
	}
	if node.FontStyle != before && node.FontFamily == "Inter" {
		node.FontStyle = strings.NewReplacer("ExtraLight", "Extra Light", "SemiBold", "Semi Bold", "ExtraBold", "Extra Bold").Replace(node.FontStyle)
	}
}

// textFillUpdates 清除字符区间的独立填充，使整层使用新填充。
func (d *Document) textFillUpdates(ctx context.Context, node *Node) (map[string][]byte, error) {
	if node.Kind != "TEXT" {
		return nil, nil
	}
	textField := d.node.Field("textData")
	if textField == nil || textField.RecordDefinition() == nil {
		return nil, nil
	}
	raw, err := lookupField(ctx, d.node, d.records[node.recordIndex], textField.Name)
	if err != nil || raw == nil {
		return nil, err
	}
	text := textField.RecordDefinition()
	rawTable, err := lookupField(ctx, text, raw, "styleOverrideTable")
	if err != nil || rawTable == nil {
		return nil, err
	}
	table := text.Field("styleOverrideTable")
	var rows [][]byte
	var changed bool
	err = table.VisitRecords(ctx, rawTable, func(def *kiwi.Definition, row []byte) error {
		fields := map[string][]byte{}
		err := def.Visit(ctx, row, func(field *kiwi.Field, _ []byte) error {
			if field.Name == "fillPaints" || field.Name == "styleIdForFill" {
				fields[field.Name] = nil
			}
			return nil
		})
		if err != nil {
			return err
		}
		if len(fields) != 0 {
			next, err := def.Rewrite(ctx, row, fields)
			if err != nil {
				return err
			}
			row, changed = next, true
		}
		rows = append(rows, row)
		return nil
	})
	if err != nil || !changed {
		return nil, err
	}
	encoded, err := table.EncodeRecords(rows)
	if err != nil {
		return nil, err
	}
	patched, err := text.Rewrite(ctx, raw, map[string][]byte{table.Name: encoded})
	return map[string][]byte{textField.Name: patched}, err
}
