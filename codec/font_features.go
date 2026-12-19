package codec

import (
	"context"
	"strings"

	"github.com/godeps/gofig/codec/kiwi"
)

// FontFeature 保存四字符 OpenType 标识及其启用状态。
type FontFeature struct {
	Tag     string `json:"tag"`
	Enabled bool   `json:"enabled"`
}

var fontBooleans = [...]struct{ field, tag string }{
	{"fontVariantCommonLigatures", "LIGA"}, {"fontVariantContextualLigatures", "CALT"},
	{"fontVariantDiscretionaryLigatures", "DLIG"}, {"fontVariantHistoricalLigatures", "HLIG"},
	{"fontVariantOrdinal", "ORDN"}, {"fontVariantSlashedZero", "ZERO"},
}

var fontChoices = [...]struct {
	field string
	tags  map[string][]string
}{
	{"fontVariantNumericFigure", map[string][]string{"LINING": {"LNUM"}, "OLDSTYLE": {"ONUM"}}},
	{"fontVariantNumericSpacing", map[string][]string{"PROPORTIONAL": {"PNUM"}, "TABULAR": {"TNUM"}}},
	{"fontVariantNumericFraction", map[string][]string{"DIAGONAL": {"FRAC"}, "STACKED": {"AFRC"}}},
	{"fontVariantPosition", map[string][]string{"SUB": {"SUBS"}, "SUPER": {"SUPS"}}},
	{"fontVariantCaps", map[string][]string{
		"SMALL": {"SMCP"}, "PETITE": {"PCAP"}, "ALL_SMALL": {"SMCP", "C2SC"},
		"ALL_PETITE": {"PCAP", "C2PC"}, "UNICASE": {"UNIC"}, "TITLING": {"TITL"},
	}},
}

func fontFeatureTags(field string) []string {
	for _, option := range fontBooleans {
		if field == option.field {
			return []string{option.tag}
		}
	}
	for _, option := range fontChoices {
		if field == option.field {
			var tags []string
			for _, set := range option.tags {
				tags = append(tags, set...)
			}
			return tags
		}
	}
	return nil
}

// ApplyFontFeatures 按原稿显式设置的特性组替换对应标签，保留无关的继承设置。
func (e InstanceEdit) ApplyFontFeatures(prior []FontFeature) []FontFeature {
	replaced := make(map[string]bool, len(e.FontFeatures)+len(e.FontFeatureTags))
	for _, tag := range e.FontFeatureTags {
		replaced[tag] = true
	}
	for _, feature := range e.FontFeatures {
		replaced[feature.Tag] = true
	}
	out := make([]FontFeature, 0, len(prior)+len(e.FontFeatures))
	for _, feature := range prior {
		if !replaced[feature.Tag] {
			out = append(out, feature)
		}
	}
	return append(out, e.FontFeatures...)
}

func readFontFeatures(ctx context.Context, fields []kiwi.EncodedField) ([]FontFeature, error) {
	var decoded map[string]any
	for _, field := range fields {
		if !IsFontFeatureField(field.Field.Name) {
			continue
		}
		if decoded == nil {
			decoded = make(map[string]any)
		}
		value, err := field.Field.DecodeValue(ctx, field.Data, 512)
		if err != nil {
			return nil, err
		}
		decoded[field.Field.Name] = value
	}
	return FontFeaturesFromFields(decoded), nil
}

// IsFontFeatureField 判断 Kiwi 字段是否影响 OpenType 字形特性。
func IsFontFeatureField(field string) bool {
	if !strings.HasPrefix(field, "fontVariant") {
		return field == "toggledOnOTFeatures" || field == "toggledOffOTFeatures"
	}
	for _, option := range fontBooleans {
		if option.field == field {
			return true
		}
	}
	for _, option := range fontChoices {
		if option.field == field {
			return true
		}
	}
	return false
}

// FontFeaturesFromFields 解释整层文字或字形区间的 OpenType 属性。
func FontFeaturesFromFields(fields map[string]any) []FontFeature {
	var features []FontFeature
	seen := make(map[string]bool)
	add := func(tag string, enabled bool) {
		if len(tag) == 4 && !seen[tag] {
			features = append(features, FontFeature{Tag: tag, Enabled: enabled})
			seen[tag] = true
		}
	}
	for _, option := range fontBooleans {
		if value, exists := fields[option.field].(bool); exists {
			add(option.tag, value)
		}
	}
	for _, option := range fontChoices {
		if value, exists := fields[option.field].(string); exists {
			for _, tag := range option.tags[value] {
				add(tag, true)
			}
		}
	}
	for _, option := range [...]struct {
		field   string
		enabled bool
	}{{"toggledOnOTFeatures", true}, {"toggledOffOTFeatures", false}} {
		if choices, ok := fields[option.field].([]any); ok {
			for _, value := range choices {
				if tag, ok := value.(string); ok {
					add(strings.ToUpper(tag), option.enabled)
				}
			}
		}
	}
	return features
}
