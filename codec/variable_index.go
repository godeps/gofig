package codec

import (
	"context"
	"fmt"
	"slices"

	"github.com/godeps/gofig/codec/kiwi"
)

// VariableIndex 解析同一文档内的集合、版本化引用和用户选择的模式。
type VariableIndex struct {
	resources map[ID]VariableResource
	keys      map[string]map[string]ID
}

// IndexVariables 用源文档记录创建独立变量索引。
func IndexVariables(source []VariableResource) (*VariableIndex, error) {
	index := &VariableIndex{resources: make(map[ID]VariableResource, len(source)), keys: make(map[string]map[string]ID)}
	for _, item := range source {
		index.resources[item.ID] = item
		if item.Key == "" {
			continue
		}
		versions := index.keys[item.Key]
		if versions == nil {
			versions = make(map[string]ID)
			index.keys[item.Key] = versions
		}
		if previous, exists := versions[item.Version]; exists && previous != item.ID {
			return nil, fmt.Errorf("变量资源的版本标识重复")
		}
		versions[item.Version] = item.ID
	}
	return index, nil
}

// Resource 获取 FIG ID 对应的本地资源。
func (index *VariableIndex) Resource(id ID) (VariableResource, bool) {
	item, found := index.resources[id]
	return item, found
}

// Resolve 按原始 GUID，或已发布标识及版本，解析同一文档里的资源。
func (index *VariableIndex) Resolve(ref ResourceRef) (VariableResource, bool) {
	if ref.GUID != nil {
		return index.Resource(*ref.GUID)
	}
	versions := index.keys[ref.Key]
	if id, found := versions[ref.Version]; found {
		return index.Resource(id)
	}
	if ref.Version == "" && len(versions) == 1 {
		for _, id := range versions {
			return index.Resource(id)
		}
	}
	return VariableResource{}, false
}

// Collection 返回变量所属的集合。
func (index *VariableIndex) Collection(variable VariableResource) (VariableResource, bool) {
	if variable.Collection.GUID == nil && variable.Collection.Key == "" {
		return index.Resource(variable.Parent)
	}
	return index.Resolve(variable.Collection)
}

// Value 获取当前变量的字面量。跨集合别名各自按集合的模式解析。
func (index *VariableIndex) Value(variable VariableResource, modes map[ID]ID) (VariableValue, error) {
	return index.value(variable, func(collection ID) (ID, bool) {
		mode, found := modes[collection]
		return mode, found
	})
}

func (index *VariableIndex) value(variable VariableResource, selected func(ID) (ID, bool)) (VariableValue, error) {
	var chain [64]ID
	for depth := range chain {
		if slices.Contains(chain[:depth], variable.ID) {
			return VariableValue{}, fmt.Errorf("变量别名循环: %s", variable.ID)
		}
		chain[depth] = variable.ID
		collection, found := index.Collection(variable)
		if !found || collection.Kind != "VARIABLE_SET" || len(collection.Modes) == 0 || collection.ExtendedModes {
			return VariableValue{}, fmt.Errorf("变量 %s 缺少受支持的集合或模式", variable.ID)
		}
		mode, specified := selected(collection.ID)
		value, present := variable.Values[mode]
		if !specified || !present {
			value, present = variable.Values[collection.Modes[0].ID]
		}
		// 与 TS 的 Object.values(valuesByMode).at(0) 一致，按稿件保存顺序回退。
		if !present && len(variable.valueOrder) != 0 {
			value, present = variable.Values[variable.valueOrder[0]]
		}
		if !present {
			return VariableValue{}, fmt.Errorf("变量没有可用的模式值: %s", variable.ID)
		}
		if value.Type != "ALIAS" {
			if value.Type != variable.ValueType || !validVariableLiteral(value) {
				return VariableValue{}, fmt.Errorf("变量表达式或字面量类型不支持: %s", variable.ID)
			}
			return value, nil
		}
		if value.Alias == nil {
			return VariableValue{}, fmt.Errorf("变量缺少别名目标: %s", variable.ID)
		}
		next, found := index.Resolve(*value.Alias)
		if !found || next.Kind != "VARIABLE" || next.ValueType != variable.ValueType {
			return VariableValue{}, fmt.Errorf("变量别名目标缺失或类型不符: %s", variable.ID)
		}
		variable = next
	}
	return VariableValue{}, fmt.Errorf("变量别名链超限: %w", kiwi.ErrLimit)
}

func validVariableLiteral(value VariableValue) bool {
	switch value.Type {
	case "COLOR":
		color, ok := value.Value.(Color)
		return ok && validColor(color)
	case "FLOAT":
		number, ok := value.Value.(float32)
		return ok && finite(number)
	case "STRING":
		_, ok := value.Value.(string)
		return ok
	case "BOOLEAN":
		_, ok := value.Value.(bool)
		return ok
	default:
		return false
	}
}

// VariableModes 获取一个图层为其子树指定的模式，包括文档未附带定义的 GUID。
func (d *Document) VariableModes(ctx context.Context, id ID, index *VariableIndex) (map[ID]ID, error) {
	if node := d.nodeRef(id); node != nil && !node.hasVariableModes {
		return nil, nil
	}
	var selections []VariableModeSelection
	err := d.VisitFields(ctx, id, func(field *kiwi.Field, raw []byte) error {
		if field.Name != "variableModeBySetMap" {
			return nil
		}
		modes, err := readVariableModeSelections(ctx, field, raw)
		selections = append(selections, modes...)
		return err
	})
	return index.ModeIDs(selections), err
}

// VariableModeSelection 保存放置实例或普通图层上的一个集合模式选择。
type VariableModeSelection struct {
	Set  ResourceRef
	Mode ID
}

// ModeIDs 转换集合引用，并保留没有随稿件保存定义的直接 GUID。
func (index *VariableIndex) ModeIDs(selections []VariableModeSelection) map[ID]ID {
	result := make(map[ID]ID, len(selections))
	for _, selection := range selections {
		if selection.Set.GUID != nil {
			result[*selection.Set.GUID] = selection.Mode
		} else if collection, found := index.Resolve(selection.Set); found && collection.Kind == "VARIABLE_SET" {
			result[collection.ID] = selection.Mode
		}
	}
	return result
}

func readVariableModeSelections(ctx context.Context, field *kiwi.Field, raw []byte) ([]VariableModeSelection, error) {
	selections := make([]VariableModeSelection, 0)
	err := visitRecord(ctx, field, raw, func(list *kiwi.Field, raw []byte) error {
		if list.Name != "entries" {
			return fmt.Errorf("图层变量模式包含未知字段 %q", list.Name)
		}
		return list.VisitRecords(ctx, raw, func(def *kiwi.Definition, raw []byte) error {
			selection, found, err := readNodeMode(ctx, def, raw)
			if err == nil && found {
				selections = append(selections, selection)
			}
			return err
		})
	})
	return selections, err
}

// EffectiveVariableModes 收集模式覆盖，最近的图层先决定一个集合的模式。
func (d *Document) EffectiveVariableModes(ctx context.Context, id ID, index *VariableIndex) (map[ID]ID, error) {
	result := make(map[ID]ID)
	for node := d.nodeRef(id); node != nil; node = d.nodeRef(node.Parent) {
		modes, err := d.VariableModes(ctx, node.ID, index)
		if err != nil {
			return nil, err
		}
		for set, mode := range modes {
			if _, exists := result[set]; !exists {
				result[set] = mode
			}
		}
		if !node.HasParent {
			break
		}
	}
	return result, nil
}

// ResolvePaintColor 返回当前模式解析后的颜料及绑定的源变量。原记录不变。
func (index *VariableIndex) ResolvePaintColor(paint Paint, modes map[ID]ID) (Paint, ID, error) {
	return index.resolvePaintColor(paint, func(variable VariableResource) (VariableValue, error) {
		return index.Value(variable, modes)
	})
}

// ResolvePaintColor 使用当前图层或实例的模式解析颜料及渐变锚点。
func (scope *VariableScope) ResolvePaintColor(paint Paint) (Paint, ID, error) {
	return scope.resolver.index.resolvePaintColor(paint, scope.Value)
}

func (index *VariableIndex) resolvePaintColor(paint Paint, value func(VariableResource) (VariableValue, error)) (Paint, ID, error) {
	if !paint.Bound {
		return paint, ID{}, nil
	}
	if paint.StopBindings && !paint.OtherBinding && paint.ColorBinding == nil && paint.Gradient != nil {
		gradient := *paint.Gradient
		gradient.Stops = slices.Clone(gradient.Stops)
		for i, stop := range gradient.Stops {
			if stop.Binding == nil {
				continue
			}
			color, _, err := index.boundColor(*stop.Binding, value)
			if err != nil {
				return Paint{}, ID{}, fmt.Errorf("渐变锚点 %d: %w", i, err)
			}
			gradient.Stops[i].Color = color
		}
		paint.Gradient, paint.Bound = &gradient, false
		return paint, ID{}, nil
	}
	if paint.ColorBinding == nil || paint.OtherBinding || paint.Kind != "SOLID" {
		return Paint{}, ID{}, fmt.Errorf("填充或描边使用尚未支持的变量绑定")
	}
	color, id, err := index.boundColor(*paint.ColorBinding, value)
	if err != nil {
		return Paint{}, ID{}, err
	}
	// 纯色的 alpha 使用颜料透明度，渐变的 alpha 各自保存在锚点中。
	paint.Opacity, color.A = color.A, 1
	paint.Color, paint.Bound = color, false
	return paint, id, nil
}

func (index *VariableIndex) boundColor(ref ResourceRef, resolve func(VariableResource) (VariableValue, error)) (Color, ID, error) {
	variable, exists := index.Resolve(ref)
	if !exists || variable.Kind != "VARIABLE" || variable.ValueType != "COLOR" {
		return Color{}, ID{}, fmt.Errorf("颜色变量引用缺失或类型无效")
	}
	value, err := resolve(variable)
	if err != nil {
		return Color{}, ID{}, err
	}
	return value.Value.(Color), variable.ID, nil
}

func readNodeMode(ctx context.Context, def *kiwi.Definition, raw []byte) (VariableModeSelection, bool, error) {
	var result VariableModeSelection
	var hasMode bool
	err := def.Visit(ctx, raw, func(field *kiwi.Field, raw []byte) error {
		var err error
		switch field.Name {
		case "variableSetID":
			result.Set, err = readResourceRef(ctx, field, raw)
		case "variableModeID":
			result.Mode, err = readID(ctx, field, raw)
			hasMode = err == nil
		default:
			return fmt.Errorf("图层变量模式包含暂未支持的扩展集合")
		}
		return err
	})
	return result, hasMode, err
}
