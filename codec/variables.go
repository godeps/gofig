package codec

import (
	"context"
	"errors"
	"fmt"
	"sort"

	"github.com/godeps/gofig/codec/kiwi"
)

// ResourceRef 以 FIG GUID 或带版本的已发布资源标识引用变量或集合。
type ResourceRef struct {
	GUID    *ID
	Key     string
	Version string
}

// VariableMode 是变量集合的一列和它保存的顺序。
type VariableMode struct {
	ID       ID
	Name     string
	Position string
}

// VariableValue 保存原生模式中的字面量或变量别名。
type VariableValue struct {
	Type         string
	Value        any
	Alias        *ResourceRef
	resolvedType string
}

// VariableResource 是 FIG 原生集合或变量中与解析、展示及绑定相关的属性。
type VariableResource struct {
	ID             ID
	Kind           string
	Name           string
	Parent         ID
	Description    string
	Key            string
	Version        string
	Published      bool
	ValueType      string
	Collection     ResourceRef
	Modes          []VariableMode
	Values         map[ID]VariableValue
	valueOrder     []ID
	Plugins        []PluginDataEntry
	Scopes         []string
	CodeSyntax     map[string]string
	ExtendedModes  bool
	UnsupportedKey string
}

// A scan of variable definitions or mode ancestry needs only these fields.
// Respect overlay updates and tombstones without materializing cold rows.
type variableNodeInfo struct {
	kind, name          string
	parent              ID
	hasParent, hasModes bool
}

func (d *Document) variableNode(id ID) (variableNodeInfo, bool) {
	if n, found := d.nodes[id]; found {
		if n == nil {
			return variableNodeInfo{}, false
		}
		return variableNodeInfo{n.Kind, n.Name, n.Parent, n.HasParent, n.hasVariableModes}, true
	}
	if n := d.compact.get(id); n != nil {
		return variableNodeInfo{n.Kind, n.Name, n.Parent, n.HasParent, n.hasVariableModes}, true
	}
	return variableNodeInfo{}, false
}

// VariableResources 读取文档内变量及集合的原始含义。未支持的资源不会静默转成字面量。
func (d *Document) VariableResources(ctx context.Context) ([]VariableResource, error) {
	var result []VariableResource
	for i, id := range d.order {
		if i&1023 == 0 {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
		}
		node, ok := d.variableNode(id)
		if !ok || (node.kind != "VARIABLE" && node.kind != "VARIABLE_SET") {
			continue
		}
		resource := VariableResource{ID: id, Kind: node.kind, Name: node.name, Parent: node.parent, Published: true}
		if err := d.VisitFields(ctx, id, func(field *kiwi.Field, raw []byte) error {
			return resource.readField(ctx, field, raw)
		}); err != nil {
			return nil, fmt.Errorf("变量资源 %s: %w", id, err)
		}
		sort.SliceStable(resource.Modes, func(i, j int) bool {
			first, second := resource.Modes[i].Position, resource.Modes[j].Position
			return first != "" && (second == "" || first < second)
		})
		result = append(result, resource)
	}
	return result, nil
}

func (resource *VariableResource) readField(ctx context.Context, field *kiwi.Field, raw []byte) error {
	var err error
	switch field.Name {
	case "guid", "phase", "type", "name", "parentIndex", "sortPosition", "isCollectionExtendable",
		"userFacingVersion", "visible", "internalOnly", "opacity", "locked", "strokeJoin", "strokeAlign", "strokeWeight",
		"publishID", "publishedVersion", "sourceLibraryKey", "isSoftDeleted":
	case "variableResolvedType":
		resource.ValueType, err = readEnum(ctx, field, raw)
	case "variableSetID":
		resource.Collection, err = readResourceRef(ctx, field, raw)
	case "variableSetModes":
		return field.VisitRecords(ctx, raw, func(def *kiwi.Definition, raw []byte) error {
			if len(resource.Modes) >= 2048 {
				return kiwi.ErrLimit
			}
			mode, extended, err := readVariableMode(ctx, def, raw)
			resource.Modes = append(resource.Modes, mode)
			resource.ExtendedModes = resource.ExtendedModes || extended
			return err
		})
	case "variableDataValues":
		resource.Values, resource.valueOrder, err = readModeValues(ctx, field, raw)
	case "isPublishable":
		resource.Published, err = readScalar[bool](ctx, field, raw)
	case "key":
		resource.Key, err = readScalar[string](ctx, field, raw)
	case "version":
		resource.Version, err = readScalar[string](ctx, field, raw)
	case "variableScopes":
		resource.Scopes, err = field.EnumNames(ctx, raw, 256)
	case "codeSyntax":
		resource.CodeSyntax, err = readCodeSyntax(ctx, field, raw)
	case "description", "symbolDescription":
		value, readErr := readScalar[string](ctx, field, raw)
		if field.Name == "description" || resource.Description == "" {
			resource.Description = value
		}
		err = readErr
	case "pluginData":
		return VisitPluginData(ctx, field, raw, func(entry PluginDataEntry) error {
			if len(resource.Plugins) >= 1024 {
				return kiwi.ErrLimit
			}
			resource.Plugins = append(resource.Plugins, entry)
			return nil
		})
	default:
		resource.UnsupportedKey = field.Name
	}
	return err
}

func readCodeSyntax(ctx context.Context, field *kiwi.Field, raw []byte) (map[string]string, error) {
	values := make(map[string]string)
	err := visitRecord(ctx, field, raw, func(list *kiwi.Field, raw []byte) error {
		if list.Name != "entries" {
			return fmt.Errorf("变量代码语法有未知字段 %q", list.Name)
		}
		return list.VisitRecords(ctx, raw, func(def *kiwi.Definition, raw []byte) error {
			if len(values) >= 64 {
				return kiwi.ErrLimit
			}
			var platform, value string
			err := def.Visit(ctx, raw, func(field *kiwi.Field, raw []byte) error {
				var err error
				switch field.Name {
				case "platform":
					platform, err = readEnum(ctx, field, raw)
				case "value":
					value, err = readScalar[string](ctx, field, raw)
				default:
					return fmt.Errorf("变量代码语法条目有未知字段 %q", field.Name)
				}
				return err
			})
			if err == nil && platform != "" && value != "" {
				values[platform] = value
			}
			return err
		})
	})
	return values, err
}

func readVariableMode(ctx context.Context, def *kiwi.Definition, raw []byte) (VariableMode, bool, error) {
	var mode VariableMode
	var extended bool
	err := def.Visit(ctx, raw, func(item *kiwi.Field, raw []byte) error {
		var err error
		switch item.Name {
		case "id":
			mode.ID, err = readID(ctx, item, raw)
		case "name":
			mode.Name, err = readScalar[string](ctx, item, raw)
		case "sortPosition":
			mode.Position, err = readScalar[string](ctx, item, raw)
		case "parentVariableSetId", "parentModeId":
			extended = true
		default:
			return fmt.Errorf("变量模式含有未知字段 %q", item.Name)
		}
		return err
	})
	return mode, extended, err
}

func readResourceRef(ctx context.Context, field *kiwi.Field, raw []byte) (ResourceRef, error) {
	var ref ResourceRef
	err := visitRecord(ctx, field, raw, func(item *kiwi.Field, raw []byte) error {
		switch item.Name {
		case "guid":
			id, err := readID(ctx, item, raw)
			ref.GUID = &id
			return err
		case "assetRef":
			return visitRecord(ctx, item, raw, func(entry *kiwi.Field, raw []byte) error {
				var err error
				switch entry.Name {
				case "key":
					ref.Key, err = readScalar[string](ctx, entry, raw)
				case "version":
					ref.Version, err = readScalar[string](ctx, entry, raw)
				}
				return err
			})
		default:
			return fmt.Errorf("变量引用含有未知字段 %q", item.Name)
		}
	})
	return ref, err
}

func readModeValues(ctx context.Context, field *kiwi.Field, raw []byte) (map[ID]VariableValue, []ID, error) {
	var order []ID
	values := make(map[ID]VariableValue)
	err := visitRecord(ctx, field, raw, func(field *kiwi.Field, raw []byte) error {
		if field.Name != "entries" {
			return fmt.Errorf("变量值含有未知模式字段 %q", field.Name)
		}
		return field.VisitRecords(ctx, raw, func(def *kiwi.Definition, raw []byte) error {
			if len(values) >= 2048 {
				return kiwi.ErrLimit
			}
			var id ID
			var value VariableValue
			err := def.Visit(ctx, raw, func(item *kiwi.Field, raw []byte) error {
				var err error
				switch item.Name {
				case "modeID":
					id, err = readID(ctx, item, raw)
				case "variableData":
					value, err = readVariableValue(ctx, item, raw)
				default:
					return fmt.Errorf("变量模式值含有未知字段 %q", item.Name)
				}
				return err
			})
			if err != nil {
				return err
			}
			if _, exists := values[id]; exists || value.Type == "" {
				return errors.New("FIG 变量模式重复或缺少类型")
			}
			order = append(order, id)
			values[id] = value
			return nil
		})
	})
	return values, order, err
}

func readVariableValue(ctx context.Context, field *kiwi.Field, raw []byte) (VariableValue, error) {
	var value VariableValue

	err := visitRecord(ctx, field, raw, func(item *kiwi.Field, raw []byte) error {
		var err error
		switch item.Name {
		case "dataType":
			value.Type, err = readEnum(ctx, item, raw)
		case "resolvedDataType":
			value.resolvedType, err = readEnum(ctx, item, raw)
		case "value":
			return visitRecord(ctx, item, raw, func(field *kiwi.Field, raw []byte) error {
				var err error
				switch field.Name {
				case "boolValue", "textValue", "floatValue":
					value.Value, err = field.Scalar(ctx, raw)
				case "colorValue":
					value.Value, err = readColor(ctx, field, raw)
				case "alias":
					ref, readErr := readResourceRef(ctx, field, raw)
					value.Alias, err = &ref, readErr
				case "expressionValue":
					// 表达式仍保存在底层 FIG 记录中，投影器会显式拒绝该模式。
				default:
					return fmt.Errorf("变量值含有未支持的字段 %q", field.Name)
				}
				return err
			})
		default:
			return fmt.Errorf("变量值结构含有未知字段 %q", item.Name)
		}
		return err
	})
	if value.Type == "" {
		value.Type = value.resolvedType
	}
	return value, err
}
