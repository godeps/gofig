package codec

import (
	"context"

	"github.com/godeps/gofig/codec/kiwi"
)

// PluginDataEntry 是 FIG 记录中保留的插件字段和原始字符串值。
type PluginDataEntry struct {
	PluginID string `json:"pluginId"`
	Key      string `json:"key"`
	Value    string `json:"value"`
}

// VisitPluginData 由同一个 Kiwi 记录访问器读取原有插件数据。
func VisitPluginData(ctx context.Context, field *kiwi.Field, raw []byte, visit func(PluginDataEntry) error) error {
	return field.VisitRecords(ctx, raw, func(def *kiwi.Definition, encoded []byte) error {
		entry, err := readPluginDataEntry(ctx, def, encoded)
		if err != nil {
			return err
		}
		return visit(entry)
	})
}

func readPluginDataEntry(ctx context.Context, def *kiwi.Definition, raw []byte) (PluginDataEntry, error) {
	var entry PluginDataEntry
	err := def.Visit(ctx, raw, func(field *kiwi.Field, encoded []byte) error {
		var err error
		switch field.Name {
		case "pluginID":
			entry.PluginID, err = readScalar[string](ctx, field, encoded)
		case "key":
			entry.Key, err = readScalar[string](ctx, field, encoded)
		case "value":
			entry.Value, err = readScalar[string](ctx, field, encoded)
		}
		return err
	})
	return entry, err
}
