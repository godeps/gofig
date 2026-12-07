package preview

import (
	"context"
	"reflect"

	figcodec "github.com/godeps/gofig/codec"
	"github.com/godeps/gofig/codec/kiwi"
)

// Figma 也把未改变的源文字、字形缓存和变量表写到实例覆盖中。
// 原生绘制已读取这些源字段，完全相同的副本无需第二次排版或绑定。
func (b *frameBuilder) checkInstanceSourceEdit(ctx context.Context, node figcodec.Node, edit figcodec.InstanceEdit) error {
	if edit.TextData != nil || edit.TextMetrics != nil || edit.Parameters != nil || edit.Consumption != nil {
		err := b.doc.VisitFields(ctx, node.ID, func(field *kiwi.Field, raw []byte) error {
			var saved *map[string]any
			switch field.Name {
			case "textData":
				saved = &edit.TextData
			case "derivedTextData":
				saved = &edit.TextMetrics
			case "parameterConsumptionMap":
				saved = &edit.Parameters
			case "variableConsumptionMap":
				saved = &edit.Consumption
			default:
				return nil
			}
			if *saved == nil {
				return nil
			}
			source, err := field.DecodeValue(ctx, raw, 65_536)
			if err == nil && reflect.DeepEqual(source, *saved) {
				*saved = nil
			}
			return err
		})
		if err != nil {
			return err
		}
	}
	return checkInstanceEdit(node, edit)
}
