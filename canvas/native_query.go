package canvas

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"math"
	"slices"
	"strings"

	figcodec "github.com/godeps/gofig/codec"
)

// 读工具按当前工作页索引原件；搜索只展开命中结果，不加载未命中图层的绘制资源。
func (s *nativeSession) getSelection(arguments jsontext.Value) (Reply, error) {
	input := struct {
		Depth int `json:"depth"`
	}{Depth: 1}
	if err := readNativeArgs(arguments, &input); err != nil || input.Depth < 0 {
		return Reply{}, errors.New("Selection depth must be a non-negative integer.")
	}
	result := make([]nativeNodeInfo, 0, len(s.selection))
	styles := figcodec.NewStyleResolver(s.doc)
	budget := 1000
	for _, id := range s.selection {
		if budget == 0 {
			break
		}
		reader, resolver := s, styles
		if slot, ok := s.generatedSlot(id); ok {
			var err error
			reader, err = s.generatedReader(slot.owner, map[uint32]figcodec.ID{slot.slot: id})
			if err != nil {
				return Reply{}, err
			}
			resolver = figcodec.NewStyleResolver(reader.doc)
		}
		info, err := reader.inspectLayer(id, input.Depth, resolver, &budget)
		if err != nil {
			return Reply{}, err
		}
		result = append(result, info)
	}
	return marshalNativeReply(map[string]any{"selection": result})
}

func (s *nativeSession) getNode(arguments jsontext.Value) (Reply, error) {
	var input struct {
		ID    string   `json:"id"`
		Depth *float64 `json:"depth"`
	}
	if err := readNativeArgs(arguments, &input); err != nil {
		return Reply{}, err
	}
	depth := -1
	if input.Depth != nil {
		// TS 在逐层遍历时比较 currentDepth >= depth，负数等同 0，小数在下一层停止。
		depth = int(min(1000, max(0, math.Ceil(*input.Depth))))
	}
	reader, id, err := s.layerReader(input.ID)
	if err != nil {
		return Reply{}, err
	}
	budget := 1000
	styles := figcodec.NewStyleResolver(reader.doc)
	if strings.Contains(input.ID, "/") {
		owner, err := reader.occurrenceOwner(input.ID)
		if err != nil {
			return Reply{}, err
		}
		info, err := reader.inspectOccurrence(owner, input.ID, depth, styles, &budget)
		if err != nil {
			return Reply{}, err
		}
		return marshalNativeReply(info)
	}
	info, err := reader.inspectLayer(id, depth, styles, &budget)
	if err != nil {
		return Reply{}, err
	}
	return marshalNativeReply(info)
}

func publicNodeKind(node figcodec.Node) string {
	switch {
	case node.ComponentSet:
		return "COMPONENT_SET"
	case node.Kind == "SYMBOL":
		return "COMPONENT"
	case node.Kind == "REGULAR_POLYGON":
		return "POLYGON"
	case node.Kind == "TEXT_PATH":
		return "TEXT"
	default:
		return node.SceneKind()
	}
}

func (s *nativeSession) findNodes(arguments jsontext.Value) (Reply, error) {
	var input struct {
		Name  string `json:"name"`
		Type  string `json:"type"`
		Limit *int   `json:"limit"`
	}
	if err := readNativeArgs(arguments, &input); err != nil {
		return Reply{}, err
	}
	if input.Limit != nil && (*input.Limit < 1 || *input.Limit > 200) {
		return Reply{}, errors.New("Layer search limit must be between 1 and 200.")
	}
	needle := strings.ToLower(input.Name)
	root, _ := s.doc.Node(s.page)
	pending := slices.Clone(root.Children)
	slices.Reverse(pending)
	result := make([]map[string]any, 0)
	count, size := 0, 0
	styles := figcodec.NewStyleResolver(s.doc)
	addMatch := func(id string, node figcodec.Node, detail func() (nativeNodeInfo, error)) error {
		kind := publicNodeKind(node)
		if _, fallback := node.NativeFallbackKind(); fallback {
			node.Kind = kind
		}
		if input.Type != "" && input.Type != kind && input.Type != node.Kind || !strings.Contains(strings.ToLower(node.Name), needle) {
			return nil
		}
		count++
		if size >= 62000 || input.Limit != nil && len(result) >= *input.Limit {
			return nil
		}
		entry := map[string]any{"id": id, "name": node.Name, "type": kind}
		// limit 是已有 Go 查询扩展。显式使用时保留旧客户端读取的几何和文字字段。
		if input.Limit != nil {
			info, err := detail()
			if err != nil {
				return err
			}
			b, err := json.Marshal(info)
			if err != nil {
				return err
			}
			if err := json.Unmarshal(b, &entry); err != nil {
				return err
			}
			entry["type"] = kind
		}
		raw, err := json.Marshal(entry)
		if err != nil {
			return err
		}
		size += len(raw) + 1
		if size <= 62000 {
			result = append(result, entry)
		}
		return nil
	}
	for len(pending) > 0 {
		if err := s.ctx.Err(); err != nil {
			return Reply{}, err
		}
		id := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		node, ok := s.doc.Node(id)
		if !ok || node.Internal {
			continue
		}
		for _, child := range slices.Backward(s.doc.SceneSourceChildren(node)) {
			pending = append(pending, child)
		}
		if err := addMatch(id.String(), node, func() (nativeNodeInfo, error) {
			return s.nodeInfo(id, 0, new(1))
		}); err != nil {
			return Reply{}, err
		}
		if node.Kind != "INSTANCE" || !s.canEdit(id) {
			continue
		}
		start, priorCount, priorSize := len(result), count, size
		err := s.walkNativeOccurrences(id, styles, func(
			layer figcodec.InstanceOccurrence,
			scope nativeOccurrenceScope,
			children func() error,
		) error {
			if layer.Path != id.String() {
				if err := addMatch(layer.Path, layer.Layer, func() (nativeNodeInfo, error) {
					return s.occurrenceNodeInfo(layer, scope, styles)
				}); err != nil {
					return err
				}
			}
			return children()
		})
		if err != nil {
			if s.ctx.Err() != nil {
				return Reply{}, s.ctx.Err()
			}
			// 不完整的组件展开不提供后代 ID，但仍可搜索页面上的真实图层。
			result, count, size = result[:start], priorCount, priorSize
		}
	}
	return marshalNativeReply(map[string]any{"nodes": result, "count": count, "truncated": count > len(result)})
}

func (s *nativeSession) inspectLayer(id figcodec.ID, depth int, styles *figcodec.StyleResolver, budget *int) (nativeNodeInfo, error) {
	node, err := s.currentLayout().Node(s.ctx, id)
	if err != nil {
		return nativeNodeInfo{}, err
	}
	if err := node.SizingError(); err != nil {
		return nativeNodeInfo{}, err
	}
	if node.Kind == "INSTANCE" {
		if !s.canEdit(id) {
			depth = 0
		}
		return s.inspectOccurrence(id, id.String(), depth, styles, budget)
	}
	info, err := s.nodeInfo(id, 0, budget)
	if err != nil {
		return nativeNodeInfo{}, err
	}
	info.Kind = publicNodeKind(node)
	props := nativeLayerProperties(node)
	if err := s.generatedLayerProperties(node, props); err != nil {
		return nativeNodeInfo{}, err
	}
	if info.Kind == "TEXT" {
		styled, err := styles.TextNode(s.ctx, node)
		if err != nil {
			return nativeNodeInfo{}, err
		}
		info.Characters = styled.Text
		props["fontFamily"], props["fontSize"] = styled.FontFamily, styled.FontSize
		props["fontWeight"], props["italic"] = figcodec.RecordedFontFace(styled.FontFamily, styled.FontStyle, nil)
		format := styled.TextFormat
		props["textAlignHorizontal"], props["textAlignVertical"], props["textAutoResize"], props["textDirection"] = format.Horizontal, format.Vertical, format.AutoResize, format.Direction
		if format.Decoration != "" && format.Decoration != "NONE" {
			props["textDecoration"] = format.Decoration
		}
		if format.MaxLines > 0 {
			props["maxLines"] = format.MaxLines
		}
		if styled.LetterSpacing.Value != 0 {
			props["letterSpacing"] = styled.LetterSpacing
		}
		if styled.LineHeight.Unit != "" {
			props["lineHeight"] = styled.LineHeight
		}
	}
	maskSource := s.doc.InMaskSource(id)
	for _, field := range []string{"fills", "strokes"} {
		paints, err := styles.Paints(s.ctx, id, field == "strokes")
		if err != nil {
			return nativeNodeInfo{}, err
		}
		if len(paints) == 0 {
			continue
		}
		result := make([]map[string]any, 0, len(paints))
		for _, paint := range paints {
			var alias figcodec.ID
			if paint.Bound {
				variables, err := styles.Variables(s.ctx, nil)
				if err != nil {
					return nativeNodeInfo{}, err
				}
				scope, err := variables.Scope(s.ctx, id)
				if err != nil {
					return nativeNodeInfo{}, err
				}
				paint, alias, err = scope.ResolvePaintColor(paint)
				if err != nil {
					return nativeNodeInfo{}, err
				}
			}
			if maskSource {
				paint = paint.MaskSourcePaint()
			}
			result = append(result, queryPaint(paint, alias))
		}
		props[field] = result
	}
	if err := s.appendQueryProperties(&info, node, styles, props); err != nil {
		return nativeNodeInfo{}, err
	}
	info.Properties = props
	if depth != 0 {
		for _, child := range s.doc.SceneSourceChildren(node) {
			if _, reachable := s.readSources[child]; s.dependencyView && !reachable {
				continue
			}
			// 每个图层的必填字段已超过 64 个字符。前 1000 个足以填满协议响应。
			if *budget == 0 {
				break
			}
			next, err := s.inspectLayer(child, depth-1, styles, budget)
			if err != nil {
				return nativeNodeInfo{}, err
			}
			info.Children = append(info.Children, next)
		}
	}
	return info, nil
}

func nativeLayerProperties(node figcodec.Node) map[string]any {
	props := make(map[string]any)
	if node.Opacity != 1 {
		props["opacity"] = node.Opacity
	}
	if !node.Visible {
		props["visible"] = false
	}
	if node.Radius > 0 {
		props["cornerRadius"] = node.Radius
	}
	if node.Stack.Direction != "" && node.Stack.Direction != "NONE" {
		props["layoutMode"], props["layoutDirection"], props["itemSpacing"] = node.Stack.Direction, node.Stack.Flow, node.Stack.Gap
	}
	return props
}

func queryPaint(p figcodec.Paint, alias figcodec.ID) map[string]any {
	blend := p.BlendMode
	if blend == "" {
		blend = "NORMAL"
	}
	v := map[string]any{"type": p.Kind, "opacity": p.Opacity, "visible": p.Visible, "blendMode": blend}
	if p.Kind == "SOLID" {
		v["color"] = map[string]float32{"r": p.Color.R, "g": p.Color.G, "b": p.Color.B}
		v["opacity"] = p.Opacity * p.Color.A
		bindings := map[string]any{}
		if alias != (figcodec.ID{}) {
			bindings["color"] = map[string]string{"type": "VARIABLE_ALIAS", "id": alias.String()}
		}
		v["boundVariables"] = bindings
	}
	if g := p.Gradient; g != nil {
		stops := make([]map[string]any, 0, len(g.Stops))
		for _, st := range g.Stops {
			stops = append(stops, map[string]any{"position": st.Position, "color": canvasColor(st.Color)})
		}
		v["gradientStops"] = stops
		v["gradientTransform"] = [][]float32{g.Transform[:3], g.Transform[3:]}
	}
	if p.Kind == "IMAGE" {
		v["imageHash"], v["scaleMode"] = p.ImageHash, p.ImageMode
		v["rotation"], v["scalingFactor"] = p.ImageRotation, p.ImageScale
		if m := p.ImageTransform; m != nil {
			v["imageTransform"] = [][]float32{m[:3], m[3:]}
		}
	}
	return v
}
