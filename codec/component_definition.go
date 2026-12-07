package codec

import (
	"context"
	"errors"
	"fmt"
	"maps"

	"github.com/godeps/gofig/codec/kiwi"
)

// ErrComponentDefinition 表示源稿的上级属性定义缺失或不唯一。
var ErrComponentDefinition = errors.New("组件属性定义无法解析")

// ComponentDefinitionResolver 在一次读取中缓存源属性定义及祖先继承关系。
type ComponentDefinitionResolver struct {
	document *Document
	resolved map[ID][]any
}

// NewComponentDefinitionResolver 建立与原件绑定的读取视图。
func NewComponentDefinitionResolver(document *Document) *ComponentDefinitionResolver {
	return &ComponentDefinitionResolver{document: document, resolved: make(map[ID][]any)}
}

// Complete 按最近源祖先补全声明，供已经解码该行的投影与属性编辑共用。
func (r *ComponentDefinitionResolver) Complete(ctx context.Context, node Node, declared []any) ([]any, error) {
	if defs, cached := r.resolved[node.ID]; cached {
		return defs, nil
	}
	defs := make([]any, 0, len(declared))
	for _, row := range declared {
		definition, _ := row.(map[string]any)
		completed := maps.Clone(definition)
		if completed["initialValue"] == nil {
			variable, _ := completed["varValue"].(map[string]any)
			if value, ok := variable["value"].(map[string]any); ok {
				if symbol, _ := value["symbolIdValue"].(map[string]any); symbol["guid"] != nil {
					value = map[string]any{"guidValue": symbol["guid"]}
				}
				completed["initialValue"] = value
			}
		}
		if parentProperty, linked := ComponentPropertyID(completed["parentPropDefId"]); linked {
			parent, err := r.findAncestorProperty(ctx, node, parentProperty)
			if err != nil {
				return nil, err
			}
			inherited := maps.Clone(parent)
			maps.Copy(inherited, completed)
			completed = inherited
		}
		defs = append(defs, completed)
	}
	r.resolved[node.ID] = defs
	return defs, nil
}

func (r *ComponentDefinitionResolver) findAncestorProperty(ctx context.Context, child Node, property ID) (map[string]any, error) {
	for child.HasParent {
		parent, found := r.document.Node(child.Parent)
		if !found {
			break
		}
		defs, err := r.Read(ctx, parent)
		if err != nil {
			return nil, err
		}
		var match map[string]any
		for _, row := range defs {
			definition, _ := row.(map[string]any)
			if id, ok := ComponentPropertyID(definition["id"]); ok && id == property {
				if match != nil {
					return nil, fmt.Errorf("%w: 祖先 %s 的组件属性 %s 不唯一", ErrComponentDefinition, parent.ID, property)
				}
				match = definition
			}
		}
		if match != nil {
			return match, nil
		}
		child = parent
	}
	return nil, fmt.Errorf("%w: 无法找到组件属性 %s 的祖先定义", ErrComponentDefinition, property)
}

// Read 从原件读取并补全一个图层的组件属性声明。
func (r *ComponentDefinitionResolver) Read(ctx context.Context, node Node) ([]any, error) {
	if defs, cached := r.resolved[node.ID]; cached {
		return defs, nil
	}
	var declared []any
	if err := r.document.VisitFields(ctx, node.ID, func(field *kiwi.Field, raw []byte) error {
		if field.Name != "componentPropDefs" {
			return nil
		}
		value, err := field.DecodeValue(ctx, raw, 65_536)
		declared, _ = value.([]any)
		return err
	}); err != nil {
		return nil, err
	}
	return r.Complete(ctx, node, declared)
}
