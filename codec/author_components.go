package codec

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"slices"
	"strings"
)

// DeclareDesignContainer 将新建且已经完成子项布局的 Frame 写为原生区域、组件、组件集或组件实例。
func (d *Document) DeclareDesignContainer(ctx context.Context, id ID, kind string, definition *ID, exposed bool) error {
	n := d.nodeRef(id)
	if n == nil || n.Kind != "FRAME" {
		return errors.New("原生组件或区域要求已经创建的 Frame")
	}
	fields := map[string]any{}
	switch kind {
	case "SECTION", "SYMBOL":
		fields["type"] = kind
	case "COMPONENT_SET":
		fields["isStateGroup"] = true
	case "INSTANCE":
		if definition == nil || d.nodeRef(*definition) == nil || d.nodeRef(*definition).Kind != "SYMBOL" || d.Within(*definition, id) || len(n.Children) != 0 {
			return errors.New("实例来源必须是有效且不包含自身的主组件")
		}
		fields["type"] = "INSTANCE"
		if exposed {
			fields["propsAreBubbled"] = true
		}
		fields["symbolData"] = map[string]any{"symbolID": encodeID(*definition)}
	default:
		return errors.New("未知设计容器类型")
	}
	// 整个引用图在编辑事务内验证；成环或无效资源不会留下半个实例。
	return d.Edit(func(doc *Document) error {
		layer := doc.mutableNode(id)
		if err := doc.patchFields(ctx, layer, fields); err != nil {
			return err
		}
		if kind == "COMPONENT_SET" {
			layer.ComponentSet = true
			return doc.defineVariantAxes(ctx, layer)
		}
		layer.Kind = kind
		if kind == "INSTANCE" {
			layer.MainSymbol, layer.HasSymbol = *definition, true
			return doc.ValidateMutationComponents(ctx)
		}
		if kind == "SYMBOL" && len(layer.Children) > 0 {
			return doc.ValidateMutationComponents(ctx)
		}
		return nil
	})
}

type variantAxis struct {
	id      ID
	name    string
	options []string
}

func (d *Document) defineVariantAxes(ctx context.Context, set *Node) error {
	axes := make(map[string]*variantAxis)
	var ordered []*variantAxis
	for _, id := range set.Children {
		n := d.nodeRef(id)
		if n.Kind != "SYMBOL" {
			continue
		}
		var specs []any
		for entry := range strings.SplitSeq(n.Name, ",") {
			key, value, ok := strings.Cut(entry, "=")
			key, value = strings.TrimSpace(key), strings.TrimSpace(value)
			if !ok || key == "" || value == "" {
				continue
			}
			axis := axes[key]
			if axis == nil {
				// 属性 GUID 不属于图层序列。使用独立随机命名空间，重新打开后分配新图层也不会复用。
				var guid [8]byte
				rand.Read(guid[:])
				axis = &variantAxis{id: ID{Session: binary.LittleEndian.Uint32(guid[:4]) | 1<<31, Local: binary.LittleEndian.Uint32(guid[4:])}, name: key}
				axes[key] = axis
				ordered = append(ordered, axis)
			}
			if !slices.Contains(axis.options, value) {
				axis.options = append(axis.options, value)
			}
			specs = append(specs, map[string]any{"propDefId": encodeID(axis.id), "value": value})
		}
		if len(specs) > 0 {
			if err := d.patchFields(ctx, d.mutableNode(id), map[string]any{"variantPropSpecs": specs}); err != nil {
				return err
			}
		}
	}
	if len(ordered) == 0 {
		return nil
	}
	defs := make([]any, 0, len(ordered))
	for _, axis := range ordered {
		value := axis.options[0]
		options := make([]any, len(axis.options))
		for i, v := range axis.options {
			options[i] = v
		}
		defs = append(defs, map[string]any{"id": encodeID(axis.id), "type": "VARIANT", "name": axis.name,
			"initialValue":    map[string]any{"textValue": map[string]any{"characters": value}},
			"varValue":        map[string]any{"value": map[string]any{"textValue": value}, "dataType": "STRING", "resolvedDataType": "STRING"},
			"preferredValues": map[string]any{"stringValues": options}})
	}
	return d.patchFields(ctx, set, map[string]any{"componentPropDefs": defs})
}

// ComponentPropertiesForAuthoring 读取主组件及其组件集可供实例赋值的定义。
func (d *Document) ComponentPropertiesForAuthoring(ctx context.Context, definition ID) ([]map[string]any, error) {
	var defs []map[string]any
	err := NewComponentDefinitionResolver(d).propertyDefinitions(ctx, definition, func(row map[string]any) {
		if row["isDeleted"] != true {
			defs = append(defs, row)
		}
	})
	return defs, err
}

// AssignInstanceSwap 写入当前实例的组件替换属性，不移动主组件或兄弟放置。
func (d *Document) AssignInstanceSwap(ctx context.Context, instance, property, target ID) error {
	n, ok := d.Node(instance)
	master, found := d.Node(target)
	if !ok || n.Kind != "INSTANCE" || n.Locked || n.Internal || !found || master.Kind != "SYMBOL" {
		return errors.New("组件替换需要有效的实例和目标主组件")
	}
	defs, err := d.ComponentPropertiesForAuthoring(ctx, n.MainSymbol)
	if err != nil {
		return err
	}
	valid := slices.ContainsFunc(defs, func(v map[string]any) bool {
		id, ok := ComponentPropertyID(v["id"])
		return ok && id == property && v["type"] == "INSTANCE_SWAP"
	})
	if !valid {
		return errors.New("组件属性不是实例替换")
	}
	return d.Edit(func(doc *Document) error {
		idx := doc.nodeRef(instance).recordIndex
		updated, err := doc.patchComponentAssignment(ctx, doc.records[idx], property, map[string]any{"guidValue": encodeID(target)})
		if err != nil {
			return err
		}
		doc.records[idx] = updated
		doc.edited = true
		if err := doc.ValidateMutationComponents(ctx); err != nil {
			return err
		}
		return doc.WalkInstance(ctx, instance, func(_ InstanceOccurrence, children func() error) error { return children() })
	})
}
