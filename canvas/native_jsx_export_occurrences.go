package canvas

import (
	"errors"
	"strings"
	"sync"

	figcodec "github.com/godeps/gofig/codec"
)

type nativeJSXOccurrence struct {
	layer figcodec.InstanceOccurrence
	scope nativeOccurrenceScope
}

func (e *nativeJSXExport) rootJSXOccurrence(layer figcodec.InstanceOccurrence, parent figcodec.ID) *nativeJSXOccurrence {
	scope := sync.OnceValues(func() (*figcodec.VariableScope, error) {
		ctx := e.session.ctx
		variables, err := e.styles.Variables(ctx, nil)
		if err != nil {
			return nil, err
		}
		current, err := variables.Scope(ctx, parent)
		if err != nil {
			return nil, err
		}
		if layer.Definition != (figcodec.ID{}) {
			current, err = variables.LocalScope(ctx, current, layer.Definition)
			if err != nil {
				return nil, err
			}
		}
		current, err = variables.LocalScope(ctx, current, layer.Layer.ID)
		if err != nil {
			return nil, err
		}
		for _, edit := range layer.Edits {
			current = current.WithModes(edit.VariableModes)
		}
		return current, nil
	})
	return &nativeJSXOccurrence{layer: layer, scope: scope}
}

func (s *nativeSession) exportNativeOccurrenceJSX(path string) (Reply, error) {
	owner, err := s.occurrenceOwner(path)
	if err != nil {
		return Reply{}, err
	}
	export := nativeJSXExport{session: s, styles: figcodec.NewStyleResolver(s.doc)}
	name, err := export.occurrenceSubtree(owner, path, figcodec.Node{})
	if err != nil {
		return Reply{}, err
	}
	return export.reply(path, name)
}

func (e *nativeJSXExport) occurrenceSubtree(owner figcodec.ID, path string, outerParent figcodec.Node) (string, error) {
	s := e.session
	var parent *figcodec.Node
	var name string
	complete := errors.New("JSX subtree exported")
	err := s.walkNativeOccurrences(owner, e.styles, func(layer figcodec.InstanceOccurrence, scope nativeOccurrenceScope, children func() error) error {
		if parent == nil && layer.Path != path {
			// 普通容器的后代沿用实例前缀。只跳过与目标无关的嵌套实例。
			if layer.Definition != (figcodec.ID{}) && !strings.HasPrefix(path, layer.Path+"/") {
				return nil
			}
			return children()
		}
		node := layer.Layer
		source, _ := s.doc.Node(node.ID)
		if layer.Definition != (figcodec.ID{}) {
			node.Kind, node.ComponentSet = "FRAME", false
		}
		oldParent := parent
		parentNode := outerParent
		if parent == nil {
			name = node.Name
		} else {
			parentNode = *parent
		}
		parent = &node
		defer func() { parent = oldParent }()
		placed := &nativeJSXOccurrence{layer: layer, scope: scope}
		if err := e.element(node, source, parentNode, placed, children); err != nil {
			return err
		}
		if oldParent == nil {
			return complete
		}
		return nil
	})
	if errors.Is(err, complete) {
		return name, nil
	}
	if err != nil {
		return "", err
	}
	return "", errNativeOccurrenceNotFound
}

func (e *nativeJSXExport) layerEffects(id figcodec.ID, placed *nativeJSXOccurrence) ([]figcodec.Effect, error) {
	ctx := e.session.ctx
	if placed == nil {
		return e.styles.Effects(ctx, id)
	}
	scope, err := placed.scope()
	if err != nil {
		return nil, err
	}
	return e.styles.OccurrenceEffects(ctx, placed.layer, scope)
}

func (e *nativeJSXExport) strokeStyle(node figcodec.Node, placed *nativeJSXOccurrence) (nativeJSXStrokeStyle, error) {
	var occurrence *figcodec.InstanceOccurrence
	if placed != nil {
		occurrence = &placed.layer
	}
	shape, err := e.session.doc.StrokeAttributes(e.session.ctx, node, occurrence)
	if err != nil {
		return nativeJSXStrokeStyle{}, err
	}
	if shape.MiterLimit != nil && *shape.MiterLimit != 4 && node.StrokeJoin == "MITER" {
		e.warn("JSX uses its default miter limit for custom miter joins.")
	}
	if shape.Brush {
		e.warn("JSX exports the brush stroke's base stroke properties.")
	}
	style := nativeJSXStrokeStyle{cap: strings.ToLower(shape.Cap), dash: shape.Dashes, sides: shape.Sides}
	// Figma's reader promotes the first authored vertex join only when the
	// source and its placement do not set a node join. Caps remain per vertex.
	if !shape.ExplicitJoin && node.Kind == "VECTOR" && node.StrokeJoin == "MITER" {
		network, err := e.session.doc.VectorNetwork(e.session.ctx, node.ID)
		if err != nil {
			return style, err
		}
		if network != nil {
			for _, v := range network.Vertices {
				if v.StrokeJoin != "" {
					style.join = v.StrokeJoin
					break
				}
			}
		}
	}
	return style, nil
}
