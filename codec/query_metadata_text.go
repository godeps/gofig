package codec

import (
	"context"
	"errors"
	"slices"

	"github.com/godeps/gofig/codec/kiwi"
)

// QueryLineHeight 返回 FIG 场景的行高。第一行保存的像素行高可能比整层声明更精确。
func (d *Document) QueryLineHeight(ctx context.Context, node Node) (TextLength, error) {
	source := d.nodeRef(node.ID)
	length := node.LineHeight
	if length.Unit != "PIXELS" || source == nil || source.LineHeight != length || source.Text != node.Text {
		return length, nil
	}
	var sourceField, derivedField *kiwi.Field
	var text, derived []byte
	err := d.VisitFields(ctx, node.ID, func(field *kiwi.Field, raw []byte) error {
		switch field.Name {
		case "textData":
			sourceField, text = field, raw
		case "derivedTextData":
			derivedField, derived = field, raw
		}
		return nil
	})
	if err != nil || derivedField == nil {
		return length, err
	}
	first, err := queryFirstBaseline(ctx, derivedField, derived)
	height, ok := first["lineHeight"].(float32)
	if err != nil || !ok || !finite(height) || height >= length.Value {
		return length, err
	}
	// 字符区间有自己的行高时，短的首行不能替换整层行高。
	if sourceField != nil {
		start, _ := first["firstCharacter"].(uint32)
		end, _ := first["endCharacter"].(uint32)
		hasRange, err := queryTextRangeLineHeight(ctx, sourceField, text, start, end)
		if err != nil || hasRange {
			return length, err
		}
	}
	return TextLength{Unit: "PIXELS", Value: height}, nil
}

func queryFirstBaseline(ctx context.Context, field *kiwi.Field, raw []byte) (map[string]any, error) {
	stop := errors.New("已读取首行")
	var first map[string]any
	err := visitRecord(ctx, field, raw, func(field *kiwi.Field, raw []byte) error {
		if field.Name != "baselines" {
			return nil
		}
		return field.VisitRecords(ctx, raw, func(def *kiwi.Definition, data []byte) error {
			row := make(map[string]any, 3)
			err := def.Visit(ctx, data, func(f *kiwi.Field, value []byte) error {
				switch f.Name {
				case "lineHeight", "firstCharacter", "endCharacter":
					scalar, err := f.Scalar(ctx, value)
					row[f.Name] = scalar
					return err
				}
				return nil
			})
			first = row
			if err != nil {
				return err
			}
			return stop
		})
	})
	if errors.Is(err, stop) {
		err = nil
	}
	return first, err
}

func queryTextRangeLineHeight(ctx context.Context, field *kiwi.Field, raw []byte, start, end uint32) (bool, error) {
	if start >= end {
		return false, nil
	}
	var ids []any
	var styles map[uint32]map[string]any
	err := visitRecord(ctx, field, raw, func(field *kiwi.Field, raw []byte) error {
		switch field.Name {
		case "characterStyleIDs", "styleOverrideTable":
			value, err := field.DecodeValue(ctx, raw, 1<<20)
			if field.Name == "characterStyleIDs" {
				ids, _ = value.([]any)
			} else {
				styles = TextStyleTable(map[string]any{"styleOverrideTable": value})
			}
			return err
		}
		return nil
	})
	size := uint32(len(ids))
	return slices.ContainsFunc(ids[min(start, size):min(end, size)], func(value any) bool {
		id, _ := value.(uint32)
		return styles[id]["lineHeight"] != nil
	}), err
}
