package prepare

import (
	"encoding/json/v2"
	"maps"
	"slices"

	figcodec "github.com/godeps/gofig/codec"
)

// 按原准备包键排序声明字段，使内容寻址摘要不受内存表示的影响。
type sourceRecord struct {
	EditedFields [0]string `json:"editedFields"`
	FIG          sourceFIG `json:"fig"`
	Format       any       `json:"format"`
	ID           any       `json:"id"`
	OrderKey     any       `json:"orderKey"`
}

type sourceFIG struct {
	ComponentPropAssignments       []any          `json:"componentPropAssignments"`
	DerivedSymbolData              []any          `json:"derivedSymbolData"`
	DerivedSymbolDataLayoutVersion *int32         `json:"derivedSymbolDataLayoutVersion"`
	Layout                         any            `json:"layout"`
	RawNodeFields                  map[string]any `json:"rawNodeFields"`
	RawSize                        any            `json:"rawSize"`
	RawTransform                   any            `json:"rawTransform"`
	SymbolOverrides                []any          `json:"symbolOverrides"`
	UniformScaleFactor             *float32       `json:"uniformScaleFactor"`
}

var reviewOccurrenceMetadataKeys = []string{
	"transitionType", "transitionInfo", "prototypeInteractions", "exportBackgroundDisabled", "lockMode",
	"gridColumnGap", "gridRowGap", "gridColumnsSizing", "gridRowsSizing", "variableConsumptionMap", "parameterConsumptionMap", "effects",
}

var nativeOccurrenceMetadataKeys = append(slices.Clone(reviewOccurrenceMetadataKeys), "minSize", "maxSize")

var emptySourceFields = map[string]any{}

func (p *sceneProjection) occurrenceMetadataKeys() []string {
	if p.nativeOnly {
		return nativeOccurrenceMetadataKeys
	}
	return reviewOccurrenceMetadataKeys
}

func (p *sceneProjection) projectSource(node figcodec.Node, info projectionFields, occurrence bool) sourceRecord {
	layout := p.sourceLayout(info.layout)
	if occurrence {
		// 派生层只使用这些底层声明，避免先序列化普通源记录再丢弃它。
		var retained map[string]any
		for _, key := range p.occurrenceMetadataKeys() {
			if value, found := info.metadata[key]; found {
				if key == "effects" {
					rows, _ := value.([]any)
					if !hasEffectColorBinding(rows) {
						continue
					}
				}
				if retained == nil {
					retained = make(map[string]any)
				}
				retained[key] = storedValue(value, p.document)
			}
		}
		if retained == nil {
			retained = emptySourceFields
		}
		return sourceRecord{OrderKey: node.Position, FIG: sourceFIG{Layout: layout, RawNodeFields: retained}}
	}
	record := sourceRecord{Format: "fig"}
	metadata := maps.Clone(info.metadata)
	var symbol map[string]any
	if node.Kind == "DOCUMENT" {
		metadata = make(map[string]any, 2)
		for _, key := range []string{"strokeWeight", "strokeJoin"} {
			metadata[key] = storedUndefined
			if value, found := info.metadata[key]; found {
				metadata[key] = value
			}
		}
	} else {
		record.ID, record.OrderKey = node.ID.String(), node.Position
		record.FIG.Layout = layout
		if assignments, ok := info.metadata["componentPropAssignments"].([]any); ok {
			record.FIG.ComponentPropAssignments, _ = storedValue(assignments, p.document).([]any)
		}
		if len(info.symbol) != 0 {
			symbol = storedFields(info.symbol, p.document)
			record.FIG.SymbolOverrides, _ = symbol["symbolOverrides"].([]any)
			if scale, ok := info.symbol["uniformScaleFactor"].(float32); ok {
				record.FIG.UniformScaleFactor = &scale
			}
		}
		record.FIG.DerivedSymbolData, _ = storedValue(info.derivedSymbol, p.document).([]any)
		record.FIG.DerivedSymbolDataLayoutVersion = info.derivedVersion
		if info.rawSize {
			record.FIG.RawSize = map[string]float64{"x": float64(node.Width), "y": float64(node.Height)}
		}
		if info.rawTransform {
			m := node.Transform
			record.FIG.RawTransform = map[string]float64{
				"m00": float64(m[0]), "m01": float64(m[1]), "m02": float64(m[2]),
				"m10": float64(m[3]), "m11": float64(m[4]), "m12": float64(m[5]),
			}
		}
	}
	record.FIG.RawNodeFields = storedFields(metadata, p.document)
	if symbol != nil {
		// 原组件 GUID 与最后选用的变体可以不同，保留原始 symbolData。
		record.FIG.RawNodeFields["symbolData"] = symbol
	}
	return record
}

func (p *sceneProjection) sourceLayout(fields map[string]any) map[string]any {
	if len(fields) == 0 {
		return defaultSourceLayout
	}
	explicit := storedFields(fields, nil)
	key, err := json.Marshal(explicit, json.Deterministic(true))
	if err == nil {
		if shared := p.sourceLayouts[string(key)]; shared != nil {
			return shared
		}
	}
	layout := maps.Clone(defaultSourceLayout)
	maps.Copy(layout, explicit)
	if err == nil && len(p.sourceLayouts) < 2048 {
		if p.sourceLayouts == nil {
			p.sourceLayouts = make(map[string]map[string]any)
		}
		p.sourceLayouts[string(key)] = layout
	}
	return layout
}

func occurrenceSource(node figcodec.Node, layer map[string]any, keys ...string) sourceRecord {
	previous, _ := layer["source"].(sourceRecord)
	_, hasArchivedEffects := previous.FIG.RawNodeFields["effects"]
	if !hasArchivedEffects && previous.Format == nil && previous.ID == nil && previous.OrderKey == node.Position {
		// 源声明由所有复用它的组件实例共享，编辑时再复制。
		return previous
	}
	next := sourceRecord{OrderKey: node.Position, FIG: sourceFIG{Layout: previous.FIG.Layout, UniformScaleFactor: previous.FIG.UniformScaleFactor}}
	if next.FIG.Layout == nil {
		next.FIG.Layout = defaultSourceLayout
	}
	if len(keys) == 0 {
		keys = reviewOccurrenceMetadataKeys
	}
	for _, key := range keys {
		// 效果声明由原始图层及实例覆盖保存，副本只投影当前效果。
		if key == "effects" {
			continue
		}
		if value, found := previous.FIG.RawNodeFields[key]; found {
			if next.FIG.RawNodeFields == nil {
				next.FIG.RawNodeFields = make(map[string]any)
			}
			next.FIG.RawNodeFields[key] = value
		}
	}
	if next.FIG.RawNodeFields == nil {
		next.FIG.RawNodeFields = emptySourceFields
	}
	return next
}

func (p *sceneProjection) instanceSourceOverrides(edit figcodec.InstanceEdit) map[string]any {
	if len(edit.Prototype) == 0 && len(edit.Presentation) == 0 {
		return nil
	}
	fields := storedFields(edit.Prototype, p.document)
	for _, key := range []string{"exportBackgroundDisabled", "lockMode", "gridColumnGap", "gridRowGap", "gridColumnsSizing", "gridRowsSizing"} {
		if value, found := edit.Presentation[key]; found {
			fields[key] = storedValue(value, p.document)
		}
	}
	return fields
}

func applyOccurrenceSourceOverrides(node figcodec.Node, layer, fields map[string]any) {
	if record, _ := layer["source"].(sourceRecord); len(fields) == 0 || record.Format == "fig" {
		// 原始覆盖已记录在所属实例的 symbolData 中。只修改副本的有效声明。
		return
	}
	maps.Copy(editOccurrenceSourceFields(node, layer), fields)
}

func editOccurrenceSourceFields(node figcodec.Node, layer map[string]any) map[string]any {
	source := occurrenceSource(node, layer)
	source.FIG.RawNodeFields = maps.Clone(source.FIG.RawNodeFields)
	layer["source"] = source
	return source.FIG.RawNodeFields
}
