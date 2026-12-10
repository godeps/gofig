package codec

import (
	"context"
	"fmt"
	"math"
	"slices"
	"strconv"

	"github.com/godeps/gofig/codec/kiwi"
)

func (r *ComponentDefinitionResolver) routePropertySwaps(ctx context.Context, routing *instanceRouting, prefix string, owner ID,
	definition *Node, overrides []any, explicit map[string]*Node) error {
	if definition == nil {
		return fmt.Errorf("实例 %s 的组件属性缺少主组件", owner)
	}
	d := r.document
	superseded := make(map[ID][]ID)
	bindings, err := r.instancePropertyBindings(ctx, owner, definition.ID, overrides, superseded)
	if err != nil {
		return err
	}
	hasSwap := false
	for _, value := range bindings {
		hasSwap = hasSwap || value.Symbol != nil
	}
	if !hasSwap {
		return nil
	}
	pending := slices.Clone(definition.Children)
	for len(pending) != 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
		id := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		node := d.nodeRef(id)
		if node == nil {
			return fmt.Errorf("组件属性的图层 %s 缺失", id)
		}
		if node.Kind != "INSTANCE" {
			pending = append(pending, node.Children...)
			continue
		}
		refs, err := d.componentReferences(ctx, id)
		if err != nil {
			return err
		}
		var selected *ID
		var previousTargets []ID
		for _, ref := range refs {
			if ref.Field != "OVERRIDDEN_SYMBOL_ID" {
				continue
			}
			previousTargets = append(previousTargets, superseded[ref.ID]...)
			if value := bindings[ref.ID]; value.Symbol != nil {
				if selected != nil {
					previousTargets = append(previousTargets, *selected)
				}
				selected = value.Symbol
			}
		}
		if selected == nil {
			continue
		}
		// 属性赋值先于同一放置中保存的显式替换应用。
		layer := id.String()
		key := prefix + layer
		selectedComponent := d.nodeRef(*selected)
		target := explicit[layer]
		if target == nil {
			target = selectedComponent
		}
		if target == nil || target.Kind != "SYMBOL" {
			return fmt.Errorf("组件属性的替换目标 %s 无效", *selected)
		}
		// 被显式替换盖过的属性值仍能解释旧子层地址。
		if previous := routing.properties[key]; previous != nil {
			previousTargets = append(previousTargets, previous.ID)
		}
		previousTargets = append(previousTargets, *selected)
		for _, id := range previousTargets {
			if previous := d.nodeRef(id); previous != nil && previous.Kind == "SYMBOL" {
				routing.rememberComponent(key, id, target.ID)
			}
		}
		if *selected != node.MainSymbol || len(overrides) != 0 {
			routing.properties[key] = target
		}
	}
	return nil
}

func (d *Document) visitComponentRows(ctx context.Context, id ID, name string, visit func(map[string]any)) error {
	return d.VisitFields(ctx, id, func(field *kiwi.Field, raw []byte) error {
		if field.Name != name {
			return nil
		}
		value, err := field.DecodeValue(ctx, raw, 65_536)
		if err != nil {
			return err
		}
		rows, _ := value.([]any)
		for _, item := range rows {
			if row, ok := item.(map[string]any); ok {
				visit(row)
			}
		}
		return nil
	})
}

// ComponentPropertyValue 是 FIG 字面量或变量记录中直接保存的组件属性值。
// TextData 保留审阅投影使用的文字样式范围，读取者不得修改。
type ComponentPropertyValue struct {
	Assigned bool // 标记实例声明，供准备包记录可重放的可见性覆盖。
	Visible  *bool
	Text     *string
	TextData map[string]any
	Symbol   *ID
	Slot     bool
	// SlotContent 是实例拥有的内部内容框；nil 表示继续使用组件的默认内容。
	SlotContent *ID
}

// Literal 返回场景属性元数据使用的字符串。
func (v ComponentPropertyValue) Literal() (string, bool) {
	switch {
	case v.Visible != nil:
		return strconv.FormatBool(*v.Visible), true
	case v.Text != nil:
		return *v.Text, true
	case v.Symbol != nil:
		return v.Symbol.String(), true
	case v.Slot:
		return "", true
	}
	return "", false
}

// ComponentPropertyID 解码属性或结构引用的 GUID。
func ComponentPropertyID(value any) (ID, bool) {
	fields, _ := value.(map[string]any)
	session, sessionOK := fields["sessionID"].(uint32)
	local, localOK := fields["localID"].(uint32)
	id := ID{Session: session, Local: local}
	return id, sessionOK && localOK && id != (ID{Session: math.MaxUint32, Local: math.MaxUint32})
}

// ReadComponentPropertyValue 按 FIG 的字面量优先级读取定义默认值或实例赋值。
func ReadComponentPropertyValue(row map[string]any, field string) ComponentPropertyValue {
	literal, _ := row[field].(map[string]any)
	if value := componentPropertyValue(literal); value.hasValue() {
		return value
	}
	variable, _ := row["varValue"].(map[string]any)
	// 别名与表达式需要求值，不能把它们当成字面量。
	switch variable["dataType"] {
	case "ALIAS", "EXPRESSION", "PROP_REF":
		return ComponentPropertyValue{}
	}
	data, _ := variable["value"].(map[string]any)
	return componentPropertyValue(data)
}

func componentPropertyValue(data map[string]any) ComponentPropertyValue {
	if visible, ok := data["boolValue"].(bool); ok {
		return ComponentPropertyValue{Visible: &visible}
	}
	if text, ok := data["textValue"].(string); ok {
		return ComponentPropertyValue{Text: &text}
	}
	for _, field := range []string{"textValue", "textDataValue"} {
		textData, _ := data[field].(map[string]any)
		if text, ok := textData["characters"].(string); ok {
			return ComponentPropertyValue{Text: &text, TextData: textData}
		}
	}
	if symbol, ok := ComponentPropertyID(data["guidValue"]); ok {
		return ComponentPropertyValue{Symbol: &symbol}
	}
	symbol, _ := data["symbolIdValue"].(map[string]any)
	if id, ok := ComponentPropertyID(symbol["guid"]); ok {
		return ComponentPropertyValue{Symbol: &id}
	}
	slot, declared := data["slotContentIdValue"].(map[string]any)
	if !declared {
		return ComponentPropertyValue{}
	}
	value := ComponentPropertyValue{Slot: true}
	if id, ok := ComponentPropertyID(slot["guid"]); ok {
		value.SlotContent = &id
	}
	return value
}

func (v ComponentPropertyValue) hasValue() bool {
	return v.Visible != nil || v.Text != nil || v.Symbol != nil || v.Slot
}

// ComponentPropertyAssignments 读取同一记录中的赋值，后写入的同名属性优先。
func ComponentPropertyAssignments(rows []any) map[ID]ComponentPropertyValue {
	return mergeComponentAssignments(nil, rows, true, nil)
}

func mergeComponentAssignments(values map[ID]ComponentPropertyValue, rows []any, assigned bool, superseded map[ID][]ID) map[ID]ComponentPropertyValue {
	for _, item := range rows {
		row, _ := item.(map[string]any)
		id, ok := ComponentPropertyID(row["defID"])
		if !ok {
			continue
		}
		if values == nil {
			values = make(map[ID]ComponentPropertyValue)
		}
		if old := values[id]; superseded != nil && old.Symbol != nil {
			superseded[id] = append(superseded[id], *old.Symbol)
		}
		value := ReadComponentPropertyValue(row, "value")
		value.Assigned = assigned
		values[id] = value
	}
	return values
}

// CheckComponentPropertyAssignments 检查原生路径能否解释保存的赋值类型。
func CheckComponentPropertyAssignments(rows []any) error {
	for _, item := range rows {
		row, _ := item.(map[string]any)
		id, ok := ComponentPropertyID(row["defID"])
		value := ReadComponentPropertyValue(row, "value")
		switch {
		case !ok || !value.hasValue():
			return fmt.Errorf("组件属性 %s 的赋值缺少受支持的字面量", id)
		}
	}
	return nil
}

// ComponentPropertyReference 标识一条活动的参数映射。
type ComponentPropertyReference struct {
	ID    ID
	Field string
}

// ComponentPropertyReferences 使用当前 FIG 的参数映射，与 TS 导入器一致。
// 旧 componentPropRefs 记录只用于保留源文件。
func ComponentPropertyReferences(parameters map[string]any) []ComponentPropertyReference {
	rows, _ := parameters["entries"].([]any)
	var refs []ComponentPropertyReference
	for _, item := range rows {
		row, _ := item.(map[string]any)
		data, _ := row["variableData"].(map[string]any)
		if data["dataType"] != "PROP_REF" {
			continue
		}
		value, _ := data["value"].(map[string]any)
		ref, _ := value["propRefValue"].(map[string]any)
		id, valid := ComponentPropertyID(ref["defId"])
		field, _ := row["variableField"].(string)
		if !valid {
			field = ""
		}
		refs = append(refs, ComponentPropertyReference{ID: id, Field: field})
	}
	return refs
}

func (d *Document) componentReferences(ctx context.Context, id ID) ([]ComponentPropertyReference, error) {
	var refs []ComponentPropertyReference
	err := d.VisitFields(ctx, id, func(field *kiwi.Field, raw []byte) error {
		if field.Name != "parameterConsumptionMap" {
			return nil
		}
		value, err := field.DecodeValue(ctx, raw, 65_536)
		parameters, _ := value.(map[string]any)
		refs = ComponentPropertyReferences(parameters)
		return err
	})
	return refs, err
}

// CheckNative 验证此引用所驱动的图层及字段可由原生路径解释。
func (ref ComponentPropertyReference) CheckNative(kind string) error {
	switch ref.Field {
	case "VISIBLE":
		return nil
	case "TEXT_DATA":
		if kind == "TEXT" {
			return nil
		}
	case "SLOT_CONTENT_ID":
		if kind == "FRAME" {
			return nil
		}
	case "OVERRIDDEN_SYMBOL_ID":
		if kind == "INSTANCE" {
			return nil
		}
	}
	return fmt.Errorf("组件属性 %s 的 %q 引用需要额外图层语义", ref.ID, ref.Field)
}

// IsComponentSet 识别保存为 FRAME 的组件集标记和旧稿中的变体定义。
func IsComponentSet(state bool, definitions []any) bool {
	if state {
		return true
	}
	for _, item := range definitions {
		def, _ := item.(map[string]any)
		if def["type"] == "VARIANT" {
			return true
		}
	}
	return false
}

// FRAME、组件集和分组共用一种 Kiwi 标签。保留组件集身份给原生内容绘制。
func componentSetFields(ctx context.Context, fields []kiwi.EncodedField) (bool, error) {
	for _, item := range fields {
		var set bool
		var err error
		switch item.Field.Name {
		case "isStateGroup":
			set, err = readScalar[bool](ctx, item.Field, item.Data)
		case "componentPropDefs":
			err = item.Field.VisitRecords(ctx, item.Data, func(def *kiwi.Definition, raw []byte) error {
				if set {
					return nil
				}
				field := def.Field("type")
				encoded, err := lookupField(ctx, def, raw, "type")
				if err != nil || encoded == nil {
					return err
				}
				kind, err := readEnum(ctx, field, encoded)
				set = kind == "VARIANT"
				return err
			})
		case "pluginData":
			err = VisitPluginData(ctx, item.Field, item.Data, func(entry PluginDataEntry) error {
				set = set || entry.PluginID == "open-pencil" && entry.Key == "nodeType" && entry.Value == "COMPONENT_SET"
				return nil
			})
		}
		if set || err != nil {
			return set, err
		}
	}
	return false, nil
}

func (r *ComponentDefinitionResolver) propertyDefinitions(ctx context.Context, definition ID, use func(map[string]any)) error {
	d := r.document
	node := d.nodeRef(definition)
	if node == nil || node.Kind != "SYMBOL" {
		return fmt.Errorf("组件属性缺少主组件 %s", definition)
	}
	visit := func(rows []any) {
		for _, item := range rows {
			if row, ok := item.(map[string]any); ok {
				use(row)
			}
		}
	}
	if parent := d.nodeRef(node.Parent); node.HasParent && parent != nil && parent.ComponentSet {
		rows, err := r.Read(ctx, *parent)
		if err != nil {
			return err
		}
		visit(rows)
	}
	rows, err := r.Read(ctx, *node)
	if err != nil {
		return err
	}
	visit(rows)
	return nil
}

func (r *ComponentDefinitionResolver) componentDefaults(ctx context.Context, definition ID, superseded map[ID][]ID) (map[ID]ComponentPropertyValue, error) {
	var values map[ID]ComponentPropertyValue
	err := r.propertyDefinitions(ctx, definition, func(row map[string]any) {
		id, ok := ComponentPropertyID(row["id"])
		if !ok || row["isDeleted"] == true {
			return
		}
		if values == nil {
			values = make(map[ID]ComponentPropertyValue)
		}
		if _, exists := values[id]; !exists {
			values[id] = ReadComponentPropertyValue(row, "initialValue")
		}
	})
	if err != nil {
		return nil, err
	}
	// 主组件也可能保存值声明，优先于定义默认值。
	assignments, err := r.document.instanceAssignments(ctx, definition)
	if err != nil {
		return nil, err
	}
	return mergeComponentAssignments(values, assignments, false, superseded), nil
}

func (d *Document) instanceAssignments(ctx context.Context, instance ID) ([]any, error) {
	var rows []any
	err := d.VisitFields(ctx, instance, func(field *kiwi.Field, raw []byte) error {
		if field.Name != "componentPropAssignments" {
			return nil
		}
		value, err := field.DecodeValue(ctx, raw, 65_536)
		rows, _ = value.([]any)
		return err
	})
	return rows, err
}

// InstancePropertyBindings 读取一次放置所使用的有效组件属性。
func (d *Document) InstancePropertyBindings(ctx context.Context, instance, definition ID, overrides []any) (map[ID]ComponentPropertyValue, error) {
	return NewComponentDefinitionResolver(d).InstancePropertyBindings(ctx, instance, definition, overrides)
}

// InstancePropertyBindings 合并组件集、主组件、实例和外层赋值，后两者按声明层次覆盖默认值。
func (r *ComponentDefinitionResolver) InstancePropertyBindings(ctx context.Context, instance, definition ID, overrides []any) (map[ID]ComponentPropertyValue, error) {
	return r.instancePropertyBindings(ctx, instance, definition, overrides, nil)
}

func (r *ComponentDefinitionResolver) instancePropertyBindings(ctx context.Context, instance, definition ID, overrides []any,
	superseded map[ID][]ID) (map[ID]ComponentPropertyValue, error) {
	values, err := r.componentDefaults(ctx, definition, superseded)
	if err != nil {
		return nil, err
	}
	assignments, err := r.document.instanceAssignments(ctx, instance)
	if err != nil {
		return nil, err
	}
	values = mergeComponentAssignments(values, assignments, true, superseded)
	return mergeComponentAssignments(values, overrides, true, superseded), nil
}
