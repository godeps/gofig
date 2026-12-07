package canvas

import (
	"errors"
	"strings"
	"sync"

	figcodec "github.com/godeps/gofig/codec"
)

var errNativeOccurrenceNotFound = errors.New("The requested instance layer was not found in the selected layers.")

type nativeOccurrenceScope func() (*figcodec.VariableScope, error)

func (s *nativeSession) occurrenceOwner(path string) (figcodec.ID, error) {
	owner, relative, found := strings.Cut(path, "/")
	id, err := figcodec.ParseID(owner)
	if err != nil || !found || relative == "" || len(path) > 8192 || !s.canEdit(id) {
		return figcodec.ID{}, errNativeOccurrenceNotFound
	}
	node, ok := s.doc.Node(id)
	if !ok || node.Internal || node.Kind != "INSTANCE" {
		return figcodec.ID{}, errNativeOccurrenceNotFound
	}
	return id, nil
}

// 子层路径来自 codec，页面选择和权限由拥有该路径的真实放置决定。
func (s *nativeSession) walkNativeOccurrences(
	owner figcodec.ID,
	styles *figcodec.StyleResolver,
	visit func(figcodec.InstanceOccurrence, nativeOccurrenceScope, func() error) error,
) error {
	placement, _ := s.doc.Node(owner)
	scope := sync.OnceValues(func() (*figcodec.VariableScope, error) {
		variables, err := styles.Variables(s.ctx, nil)
		if err != nil {
			return nil, err
		}
		return variables.Scope(s.ctx, placement.Parent)
	})
	return s.doc.WalkInstance(s.ctx, owner, func(layer figcodec.InstanceOccurrence, children func() error) error {
		if layer.Layer.Internal {
			return nil
		}
		if layer.Path == owner.String() && layer.Definition == (figcodec.ID{}) {
			// 源字段与根覆盖仍由放置解释。只叠加本次页面布局实际改动的几何。
			current, err := s.currentLayout().Node(s.ctx, owner)
			if err != nil {
				return err
			}
			if current.Width != placement.Width {
				layer.Layer.Width = current.Width
			}
			if current.Height != placement.Height {
				layer.Layer.Height = current.Height
			}
			if current.Transform != placement.Transform {
				layer.Layer.Transform = current.Transform
			}
		}
		parentScope := scope
		scope = sync.OnceValues(func() (*figcodec.VariableScope, error) {
			current, err := parentScope()
			if err != nil {
				return nil, err
			}
			variables, err := styles.Variables(s.ctx, nil)
			if err != nil {
				return nil, err
			}
			if layer.Definition != (figcodec.ID{}) {
				current, err = variables.LocalScope(s.ctx, current, layer.Definition)
				if err != nil {
					return nil, err
				}
			}
			current, err = variables.LocalScope(s.ctx, current, layer.Layer.ID)
			if err != nil {
				return nil, err
			}
			for _, edit := range layer.Edits {
				current = current.WithModes(edit.VariableModes)
			}
			return current, nil
		})
		defer func() { scope = parentScope }()
		return visit(layer, scope, children)
	})
}

func (s *nativeSession) inspectOccurrence(
	owner figcodec.ID,
	path string,
	depth int,
	styles *figcodec.StyleResolver,
	budget *int,
) (nativeNodeInfo, error) {
	var result nativeNodeInfo
	var parent *nativeNodeInfo
	currentDepth := depth
	done := errors.New("instance subtree inspected")
	err := s.walkNativeOccurrences(owner, styles, func(
		layer figcodec.InstanceOccurrence,
		scope nativeOccurrenceScope,
		children func() error,
	) error {
		if depth >= 0 && currentDepth < 0 {
			return children()
		}
		if parent == nil {
			if layer.Path != path {
				return children()
			}
		}
		if *budget == 0 {
			return nil
		}
		*budget -= 1
		info, err := s.occurrenceNodeInfo(layer, scope, styles)
		if err != nil {
			return err
		}
		previousParent, previousDepth := parent, currentDepth
		root := parent == nil
		if root {
			result = info
			parent = &result
		} else {
			parent.Children = append(parent.Children, info)
			parent = &parent.Children[len(parent.Children)-1]
		}
		defer func() { parent, currentDepth = previousParent, previousDepth }()
		currentDepth--
		if depth != 0 {
			if err := children(); err != nil {
				return err
			}
		}
		if root {
			return done
		}
		return nil
	})
	if errors.Is(err, done) {
		return result, nil
	}
	if err != nil {
		return nativeNodeInfo{}, err
	}
	return nativeNodeInfo{}, errNativeOccurrenceNotFound
}

func (s *nativeSession) occurrenceNodeInfo(
	layer figcodec.InstanceOccurrence,
	scope nativeOccurrenceScope,
	styles *figcodec.StyleResolver,
) (nativeNodeInfo, error) {
	node := layer.Layer
	if err := node.SizingError(); err != nil {
		return nativeNodeInfo{}, err
	}
	position, _, _ := nativeJSXPlacement(node)
	info := nativeNodeInfo{
		ID: layer.Path, Kind: publicNodeKind(node), Name: node.Name,
		X: position[0], Y: position[1], Width: node.Width, Height: node.Height,
		SizeLimits: node.SizeLimits, TargetAspectRatio: node.TargetAspectRatio, ChildCount: len(node.Children),
	}
	if layer.Definition != (figcodec.ID{}) {
		info.Kind = "INSTANCE"
	}
	props := nativeLayerProperties(node)
	if info.Kind == "TEXT" {
		styled, err := s.projectOccurrenceText(layer, styles)
		if err != nil {
			return nativeNodeInfo{}, err
		}
		info.Characters = styled.Text
		props["fontFamily"], props["fontSize"] = styled.FontFamily, styled.FontSize
		props["fontWeight"], props["italic"] = figcodec.RecordedFontFace(styled.FontFamily, styled.FontStyle, nil)
		format := styled.TextFormat
		props["textAlignHorizontal"], props["textAlignVertical"] = format.Horizontal, format.Vertical
		props["textAutoResize"], props["textDirection"] = format.AutoResize, format.Direction
		if format.Truncate {
			props["textAutoResize"] = "TRUNCATE"
		}
		if format.Decoration != "" && format.Decoration != "NONE" {
			props["textDecoration"] = format.Decoration
		}
		if format.Case != "ORIGINAL" {
			info.TextCase = format.Case
		}
	}
	if node.IsPolygon() {
		info.PointCount = &node.PointCount
		if node.Kind == "STAR" {
			info.StarInnerRadius = &node.StarInnerRadius
		}
	}
	if node.SupportsRectCorners() {
		radii := node.ResolvedCornerRadii()
		info.Corners = &nativeCorners{
			Radius: node.Radius, TopLeftRadius: radii[0], TopRightRadius: radii[1],
			BottomRightRadius: radii[2], BottomLeftRadius: radii[3],
			IndependentCorners: node.IndependentCorners, Smoothing: node.CornerSmoothing,
		}
	}
	for _, field := range []string{"fills", "strokes"} {
		paints, err := styles.OccurrencePaints(s.ctx, layer, field == "strokes")
		if err != nil {
			return nativeNodeInfo{}, err
		}
		if len(paints) == 0 {
			continue
		}
		items := make([]map[string]any, 0, len(paints))
		for _, paint := range paints {
			var alias figcodec.ID
			if paint.Bound {
				variables, err := scope()
				if err != nil {
					return nativeNodeInfo{}, err
				}
				paint, alias, err = variables.ResolvePaintColor(paint)
				if err != nil {
					return nativeNodeInfo{}, err
				}
			}
			items = append(items, queryPaint(paint, alias))
		}
		props[field] = items
	}
	// 布局展开把已解析的实例当作 FRAME 布置，公开属性仍属于源 INSTANCE。
	if source, ok := s.doc.Node(node.ID); ok {
		if err := s.doc.QueryComponentProperties(s.ctx, source, props, layer.Edits...); err != nil {
			return nativeNodeInfo{}, err
		}
	}
	info.Properties = props
	return info, nil
}
