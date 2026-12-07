package codec

import (
	"context"

	"github.com/godeps/gofig/codec/kiwi"
)

// ComponentReferences 读取页依赖闭包所需的原始引用，包括当前未启用的默认值和首选项。
func (d *Document) ComponentReferences(ctx context.Context, id ID, resolve *StyleResolver) ([]ID, error) {
	var refs []ID
	add := func(id ID) { refs = append(refs, id) }
	valueRef := func(value any, row map[string]any) {
		literal, _ := value.(map[string]any)
		if id, found := ComponentPropertyID(literal["guidValue"]); found {
			add(id)
		}
		variable, _ := row["varValue"].(map[string]any)
		payload, _ := variable["value"].(map[string]any)
		for _, field := range []string{"symbolIdValue", "slotContentIdValue"} {
			ref, _ := payload[field].(map[string]any)
			if id, found := ComponentPropertyID(ref["guid"]); found {
				add(id)
			}
		}
	}
	var visit func(*kiwi.Field, []byte) error
	visit = func(field *kiwi.Field, raw []byte) error {
		switch field.Name {
		case "symbolData":
			return visitRecord(ctx, field, raw, visit)
		case "symbolOverrides":
			return field.VisitRecords(ctx, raw, func(def *kiwi.Definition, record []byte) error {
				return def.Visit(ctx, record, visit)
			})
		case "symbolID", "overriddenSymbolID":
			id, err := readID(ctx, field, raw)
			if err == nil {
				add(id)
			}
			return err
		case "componentPropAssignments", "componentPropDefs":
			value, err := field.DecodeValue(ctx, raw, 65_536)
			if err != nil {
				return err
			}
			rows, _ := value.([]any)
			for _, entry := range rows {
				row, _ := entry.(map[string]any)
				if field.Name == "componentPropAssignments" {
					valueRef(row["value"], row)
					continue
				}
				if row["type"] == "INSTANCE_SWAP" {
					valueRef(row["initialValue"], row)
				}
				if row["type"] != "INSTANCE_SWAP" && row["type"] != "SLOT" {
					continue
				}
				preferred, _ := row["preferredValues"].(map[string]any)
				assets, _ := preferred["instanceSwapValues"].([]any)
				for _, asset := range assets {
					id, found, exact, err := resolve.Reference(ctx, map[string]any{"assetRef": asset})
					if err != nil {
						return err
					}
					if found && exact {
						add(id)
					}
				}
			}
		}
		return nil
	}
	err := d.VisitFields(ctx, id, visit)
	return refs, err
}

// SourceStyleDependencies 收集原始图层与文字、矢量和放置覆盖声明的样式来源。
// 原生能力检查在投影前建立闭包，审阅转换仍按已产生的场景样式引用决定公开 ID。
func (d *Document) SourceStyleDependencies(ctx context.Context, id ID, styles *StyleResolver) ([]ID, error) {
	var sources []ID
	var visit func(*kiwi.Field, []byte) error
	visit = func(field *kiwi.Field, raw []byte) error {
		switch field.Name {
		case "fillPaints", "strokePaints":
			// 共享样式与字符/矢量覆盖也可以引用图案。复用当前扫描，只有带
			// sourceNodeId 的颜料才解码类型，不为查找引用展开普通渐变或图片。
			return field.VisitRecords(ctx, raw, func(def *kiwi.Definition, record []byte) error {
				var typeField, sourceField *kiwi.Field
				var typeBytes, sourceBytes []byte
				if err := def.Visit(ctx, record, func(f *kiwi.Field, data []byte) error {
					switch f.Name {
					case "type":
						typeField, typeBytes = f, data
					case "sourceNodeId":
						sourceField, sourceBytes = f, data
					}
					return nil
				}); err != nil {
					return err
				}
				if typeField == nil || sourceField == nil {
					return nil
				}
				kind, err := readPaintEnum(ctx, typeField, typeBytes)
				if err != nil || kind != "PATTERN" {
					return err
				}
				source, err := readID(ctx, sourceField, sourceBytes)
				if err == nil {
					sources = append(sources, source)
				}
				return err
			})
		case "styleIdForFill", "styleIdForStrokeFill", "styleIdForText", "styleIdForEffect", "styleIdForGrid":
			value, err := field.DecodeValue(ctx, raw, 65_536)
			if err != nil {
				return err
			}
			ref, _ := value.(map[string]any)
			dependency, found, exact, err := styles.Reference(ctx, ref)
			if err != nil {
				return err
			}
			if found && exact {
				sources = append(sources, dependency)
			}
		case "symbolData", "textData", "derivedTextData", "vectorData":
			return visitRecord(ctx, field, raw, visit)
		case "symbolOverrides", "derivedSymbolData", "styleOverrideTable":
			return field.VisitRecords(ctx, raw, func(def *kiwi.Definition, row []byte) error {
				return def.Visit(ctx, row, visit)
			})
		}
		return nil
	}
	err := d.VisitFields(ctx, id, visit)
	return sources, err
}
