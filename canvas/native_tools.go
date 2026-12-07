package canvas

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"slices"
	"strings"

	figcodec "github.com/godeps/gofig/codec"
)

func nativeToolDefinitions() []Tool {
	text := map[string]string{"type": "string"}
	number := map[string]string{"type": "number"}
	boolean := map[string]string{"type": "boolean"}
	depth := map[string]any{"type": "integer", "minimum": 0}
	return []Tool{
		nativeTool("get_selection", "Read the layers in the user's selection.", nil, map[string]any{"depth": depth}),
		nativeTool("get_node", "Read a layer by its FIG ID.", []string{"id"}, map[string]any{"id": text, "depth": number}),
		nativeTool("get_jsx", "Read the static Design JSX of a layer and its child layers.", []string{"id"}, map[string]any{"id": text, "path": text}),
		nativeTool("get_palette", "Read the exact solid fills and strokes on a page or subtree.", nil, map[string]any{"root_id": text}),
		nativeTool("replace_colors", "Replace matching solid paint colors in one page subtree.", []string{"mappings"},
			map[string]any{"root_id": text, "mappings": map[string]any{"type": "array", "minItems": 1, "maxItems": 16,
				"items": map[string]any{"type": "object", "properties": map[string]any{"from": text, "to": text}, "required": []string{"from", "to"}, "additionalProperties": false}}}),
		nativeTool("find_nodes", "Find layers on the current page by type and name.", nil,
			map[string]any{"name": text, "type": text, "limit": map[string]string{"type": "integer"}}),
		nativeTool("set_text", "Replace a text layer's content. Markdown headings, emphasis, code, links, lists and quotes become character styles and paragraphs.", []string{"id", "text"},
			map[string]any{"id": text, "text": text, "markdown": map[string]any{"type": "boolean", "description": "Read the text as Markdown."}}),
		nativeTool("set_variable_mode", "Set a variable collection mode on a layer and its descendants.",
			[]string{"id", "collection_id", "mode_id"}, map[string]any{"id": text, "collection_id": text, "mode_id": text}),
		nativeTool("set_component_property", "Set a selected instance's text or visibility property by its FIG property ID.",
			[]string{"id", "property_id", "value"}, map[string]any{"id": text, "property_id": text,
				"value": map[string]any{"anyOf": []any{text, boolean}}}),
		nativeTool("set_text_properties", "Set the alignment, direction, resizing, case or decoration of a text layer.", []string{"id"},
			map[string]any{"id": text, "align_horizontal": mutationEnum("LEFT", "CENTER", "RIGHT", "JUSTIFIED"),
				"align_vertical": mutationEnum("TOP", "CENTER", "BOTTOM"),
				"auto_resize":    mutationEnum("NONE", "WIDTH_AND_HEIGHT", "HEIGHT", "TRUNCATE"),
				"direction":      mutationEnum("AUTO", "LTR", "RTL"), "text_decoration": mutationEnum("NONE", "UNDERLINE", "STRIKETHROUGH"),
				"text_case": mutationEnum("ORIGINAL", "UPPER", "LOWER", "TITLE")}),
		nativeTool("update_node", "Edit selected layer geometry, name, fill or text. An instance occurrence path supports coordinates and dimensions of a freely positioned child. Editing a single corner enables independent corners unless explicitly disabled.",
			[]string{"id"}, map[string]any{"id": text, "x": mutationNumberSchema(nil, nil), "y": mutationNumberSchema(nil, nil),
				"width": mutationNumberSchema(new(float64(1)), nil), "height": mutationNumberSchema(new(float64(1)), nil),
				"opacity": mutationNumberSchema(new(float64(0)), new(float64(1))), "corner_radius": mutationNumberSchema(new(float64(0)), nil),
				"visible": boolean, "name": text, "text": text, "color": text,
				"text_direction": mutationEnum("AUTO", "LTR", "RTL"), "flow_direction": mutationEnum("AUTO", "LTR", "RTL"),
				"font_size": mutationNumberSchema(new(float64(1)), nil), "font_weight": mutationNumberSchema(new(float64(100)), new(float64(900))),
				"point_count":       map[string]any{"type": "integer", "minimum": 3, "maximum": 60},
				"star_inner_radius": map[string]any{"type": "number", "minimum": 0, "maximum": 1},
				"top_left_radius":   number, "top_right_radius": number, "bottom_right_radius": number, "bottom_left_radius": number,
				"independent_corners": boolean, "corner_smoothing": map[string]any{"type": "number", "minimum": 0, "maximum": 1}}),
		nativeTool("resize_node", "Resize a selected layer to an explicit width and height.",
			[]string{"id", "width", "height"}, map[string]any{"id": text, "width": number, "height": number}),
		nativeTool("delete_node", "Remove a layer and its subtree.", []string{"id"}, map[string]any{"id": text}),
		nativeTool("reparent_node", "Append a layer to a container while retaining its local transform.", []string{"id", "parent_id"},
			map[string]any{"id": text, "parent_id": text}),
		nativeTool("set_fill", "Replace fills with a solid CSS color or a two-stop linear gradient.", []string{"id", "color"},
			map[string]any{"id": text, "color": text, "color_end": text, "gradient": mutationEnum(mutationGradientDirections...)}),
		nativeTool("set_stroke", "Edit a selected layer’s stroke. Omitted weight and alignment preserve outline geometry. Side widths are top, right, bottom, left. Use an empty dash array to clear dashes. Supply a solid CSS color to create a stroke.",
			[]string{"id"}, map[string]any{"id": text, "color": text, "weight": mutationNumberSchema(new(float64(0)), nil),
				"align": mutationEnum("INSIDE", "CENTER", "OUTSIDE"), "cap": mutationEnum("NONE", "ROUND", "SQUARE"), "join": mutationEnum("MITER", "ROUND", "BEVEL"),
				"dash_pattern": map[string]any{"type": "array", "items": number, "maxItems": 65536},
				"side_weights": map[string]any{"type": "array", "items": number, "minItems": 4, "maxItems": 4},
				"independent":  map[string]string{"type": "boolean"}}),
		nativeTool("calc", "Evaluate numeric layout expressions. Use operators + - * / % ** and basic math functions.",
			[]string{"expr"}, map[string]any{"expr": text}),
		nativeTool("export_image", "Render specified visible layers as PNG, JPG or WEBP.", nil,
			map[string]any{"ids": map[string]any{"type": "array", "items": text, "minItems": 1}, "format": map[string]any{"type": "string", "enum": []string{"PNG", "JPG", "WEBP"}, "default": "PNG"}, "path": text, "scale": map[string]any{"type": "number", "default": 1}, "maxEdge": map[string]any{"type": "number", "default": 1280}}),
		nativeTool("set_layout", "Apply native row or column layout to a Frame.", []string{"id"},
			map[string]any{"id": text, "direction": mutationEnum("HORIZONTAL", "VERTICAL"),
				"spacing": mutationNumberSchema(new(float64(0)), nil), "padding": mutationNumberSchema(new(float64(0)), nil),
				"padding_horizontal": mutationNumberSchema(new(float64(0)), nil), "padding_vertical": mutationNumberSchema(new(float64(0)), nil),
				"align":         mutationEnum("MIN", "CENTER", "MAX", "SPACE_BETWEEN", "SPACE_EVENLY"),
				"counter_align": mutationEnum("MIN", "CENTER", "MAX", "STRETCH", "BASELINE"), "flow_direction": mutationEnum("AUTO", "LTR", "RTL")}),
		nativeTool("set_layout_child", "Set FIXED, HUG or FILL sizing, flex growth, self alignment and positioning on a layout child.", []string{"id"},
			map[string]any{"id": text, "sizing_horizontal": mutationEnum("FIXED", "HUG", "FILL"), "sizing_vertical": mutationEnum("FIXED", "HUG", "FILL"),
				"grow": mutationNumberSchema(new(float64(0)), nil), "positioning": mutationEnum("AUTO", "ABSOLUTE"),
				"align_self": mutationEnum("INHERIT", "AUTO", "MIN", "CENTER", "MAX", "STRETCH", "BASELINE")}),
		nativeTool("compose_poster", "Create one frame with a registered image behind independently editable text layers. Use contrasting text colors and coordinates inside the frame.",
			[]string{"name", "imageHash", "width", "height", "textLayers"}, map[string]any{
				"name": text, "imageHash": text, "width": number, "height": number, "textLayers": map[string]any{
					"type": "array", "minItems": 1, "maxItems": 12, "items": map[string]any{
						"type": "object", "additionalProperties": false, "required": []string{"text", "x", "y", "width", "size", "color"},
						"properties": map[string]any{"text": text, "x": number, "y": number, "width": number, "size": number,
							"color": text, "weight": map[string]any{"type": "string", "enum": []string{"regular", "medium", "semibold", "bold"}}},
					},
				},
			}),
		nativeTool("render", "Append static Design JSX as native FIG layers. Use explicit w, h, x and y. Image fills may use registered imageHash values.",
			[]string{"jsx"}, map[string]any{"jsx": text, "parent_id": text, "replace_id": text, "insert_index": map[string]any{"type": "integer", "minimum": 0}, "x": number, "y": number}),
	}
}

func nativeTool(name, description string, required []string, params map[string]any) Tool {
	for key, param := range params {
		params[key] = toolNumberSchema(param)
	}
	schema := map[string]any{"type": "object", "properties": params, "additionalProperties": false}
	if len(required) != 0 {
		schema["required"] = required
	}
	return Tool{Name: name, Description: description, Parameters: schema}
}

func loadSkillTool() Tool {
	return Tool{
		Name:        "load_skill",
		Description: loadSkillDescription,
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"name": map[string]string{"type": "string"},
			},
			"required":             []string{"name"},
			"additionalProperties": false,
			"$schema":              "http://json-schema.org/draft-07/schema#",
		},
	}
}

func (s *nativeSession) tool(name string, arguments jsontext.Value) (Reply, error) {
	switch name {
	case "load_skill":
		if len(s.spec.Skills) == 0 {
			return Reply{}, errors.New("The document tool is unavailable.")
		}
		return s.loadSkill(arguments)
	case "list_pages", "select_page":
		return s.pageTool(name, arguments)
	case "get_selection":
		return s.getSelection(arguments)
	case "get_node":
		return s.getNode(arguments)
	case "get_jsx":
		return s.getJSX(arguments)
	case "get_palette":
		return s.getPalette(arguments)
	case "replace_colors":
		return s.replaceColors(arguments)
	case "find_nodes":
		return s.findNodes(arguments)
	case "set_text":
		return s.setText(arguments)
	case "set_variable_mode":
		return s.setVariableMode(arguments)
	case "set_text_properties":
		return s.setTextProperties(arguments)
	case "set_component_property":
		return s.setComponentProperty(arguments)
	case "update_node":
		return s.updateNode(arguments)
	case "resize_node":
		return s.resizeNode(arguments)
	case "delete_node", "reparent_node":
		return s.modifyLayer(name, arguments)
	case "set_fill":
		return s.setFill(arguments)
	case "set_stroke":
		return s.setStroke(arguments)
	case "calc":
		return nativeCalculate(arguments)
	case "export_image":
		return s.exportImage(arguments)
	case "set_layout":
		return s.setLayout(arguments)
	case "set_layout_child":
		return s.setLayoutChild(arguments)
	case "compose_poster":
		return s.composePoster(arguments)
	case "render":
		return s.render(arguments)
	default:
		return Reply{}, errors.New("The document tool is unavailable.")
	}
}

func (s *nativeSession) loadSkill(arguments jsontext.Value) (Reply, error) {
	var input struct {
		Name *string `json:"name"`
	}
	if err := readNativeArgs(arguments, &input); err != nil {
		return Reply{}, err
	}
	if input.Name == nil {
		return Reply{}, errors.New("Invalid arguments for this document tool.")
	}
	for _, skill := range s.spec.Skills {
		if skill.Name == *input.Name {
			return marshalNativeReply(struct {
				Name         string `json:"name"`
				Instructions string `json:"instructions"`
			}{Name: skill.Name, Instructions: skill.Instructions})
		}
	}
	return marshalNativeReply(struct {
		Error string `json:"error"`
	}{Error: unknownSkill})
}

func (s *nativeSession) resizeNode(arguments jsontext.Value) (Reply, error) {
	var input struct {
		ID     string   `json:"id"`
		Width  *float32 `json:"width"`
		Height *float32 `json:"height"`
	}
	if err := readNativeArgs(arguments, &input); err != nil {
		return Reply{}, err
	}
	if input.Width == nil || input.Height == nil {
		return Reply{}, errors.New("Resizing requires both width and height.")
	}
	id, err := figcodec.ParseID(input.ID)
	if err != nil || !s.canEdit(id) {
		return Reply{}, errors.New("Changes must stay within the selected layers.")
	}
	change := figcodec.GeometryChange{Width: input.Width, Height: input.Height}
	if err := s.doc.Resize(s.ctx, id, change, false, s.canEdit); err != nil {
		return Reply{}, err
	}
	s.revision++
	budget := 1
	return s.nodeReply(id, 0, &budget)
}

func canvasColor(color figcodec.Color) map[string]float32 {
	return map[string]float32{"r": color.R, "g": color.G, "b": color.B, "a": color.A}
}

func (s *nativeSession) setVariableMode(arguments jsontext.Value) (Reply, error) {
	var input struct {
		ID         string `json:"id"`
		Collection string `json:"collection_id"`
		Mode       string `json:"mode_id"`
	}
	if err := readNativeArgs(arguments, &input); err != nil {
		return Reply{}, err
	}
	id, idErr := figcodec.ParseID(input.ID)
	collection, collectionErr := figcodec.ParseID(input.Collection)
	mode, modeErr := figcodec.ParseID(input.Mode)
	if idErr != nil || collectionErr != nil || modeErr != nil || !s.canEdit(id) {
		return Reply{}, errors.New("The mode and collection IDs must be valid, and the mode edit must stay within the selected layers.")
	}
	resources, err := s.doc.VariableResources(s.ctx)
	if err != nil {
		return Reply{}, err
	}
	index, err := figcodec.IndexVariables(resources)
	if err != nil {
		return Reply{}, err
	}
	if err := s.doc.SetVariableMode(s.ctx, id, collection, mode, index); err != nil {
		return Reply{}, err
	}
	s.revision++
	return marshalNativeReply(input)
}

func (s *nativeSession) canEdit(id figcodec.ID) bool {
	if slot, ok := s.generatedSlot(id); ok {
		if !s.doc.Within(s.page, slot.owner) {
			return false
		}
		return len(s.spec.SelectionIDs) == 0 || slices.ContainsFunc(s.selection, func(root figcodec.ID) bool {
			return root == id || s.doc.Within(root, slot.owner)
		})
	}
	if !s.doc.Within(s.page, id) || s.doc.IsUnprojectedInstanceDescendant(id) {
		return false
	}
	if len(s.spec.SelectionIDs) == 0 {
		return true
	}
	return slices.ContainsFunc(s.selection, func(root figcodec.ID) bool { return s.doc.Within(root, id) })
}

type nativeNodeInfo struct {
	Properties map[string]any `json:",embed"`
	ID         string         `json:"id"`
	Kind       string         `json:"type"`
	Name       string         `json:"name"`
	X          float32        `json:"x"`
	Y          float32        `json:"y"`
	Width      float32        `json:"width"`
	Height     float32        `json:"height"`
	figcodec.SizeLimits
	TargetAspectRatio *figcodec.AspectRatioTarget `json:"targetAspectRatio,omitempty"`
	PointCount        *uint32                     `json:"pointCount,omitempty"`
	StarInnerRadius   *float32                    `json:"starInnerRadius,omitempty"`
	Characters        string                      `json:"characters,omitempty"`
	TextCase          string                      `json:"textCase,omitempty"`
	ChildCount        int                         `json:"childCount"`
	Children          []nativeNodeInfo            `json:"children,omitempty"`
	Corners           *nativeCorners              `json:"corners,omitempty"`
}

type nativeCorners struct {
	Radius             float32 `json:"cornerRadius"`
	TopLeftRadius      float32 `json:"topLeftRadius"`
	TopRightRadius     float32 `json:"topRightRadius"`
	BottomRightRadius  float32 `json:"bottomRightRadius"`
	BottomLeftRadius   float32 `json:"bottomLeftRadius"`
	IndependentCorners bool    `json:"independentCorners"`
	Smoothing          float32 `json:"cornerSmoothing"`
}

func (s *nativeSession) nodeReply(id figcodec.ID, depth int, budget *int) (Reply, error) {
	info, err := s.nodeInfo(id, depth, budget)
	if err != nil {
		return Reply{}, err
	}
	return marshalNativeReply(info)
}

func (s *nativeSession) nodeInfo(id figcodec.ID, depth int, budget *int) (nativeNodeInfo, error) {
	node, err := s.currentLayout().Node(s.ctx, id)
	if err != nil {
		return nativeNodeInfo{}, err
	}
	*budget = *budget - 1
	position, _, _ := nativeJSXPlacement(node)
	children := s.doc.SceneSourceChildren(node)
	info := nativeNodeInfo{
		ID: id.String(), Kind: node.Kind, Name: node.Name,
		X: position[0], Y: position[1], Width: node.Width, Height: node.Height,
		SizeLimits: node.SizeLimits, TargetAspectRatio: node.TargetAspectRatio,
		Characters: node.Text, ChildCount: len(children),
	}
	if node.Kind == "TEXT_PATH" {
		box, err := s.doc.PathTextBounds(s.ctx, node)
		if err != nil {
			return nativeNodeInfo{}, err
		}
		info.X += box.X
		info.Y += box.Y
		info.Width, info.Height = box.Width, box.Height
	}
	if node.Kind == "TEXT" {
		info.TextCase = node.TextFormat.Case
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
			Radius: node.Radius, TopLeftRadius: radii[0], TopRightRadius: radii[1], BottomRightRadius: radii[2], BottomLeftRadius: radii[3],
			IndependentCorners: node.IndependentCorners, Smoothing: node.CornerSmoothing,
		}
	}
	if depth > 0 {
		for _, child := range children {
			if *budget <= 0 {
				break
			}
			next, err := s.nodeInfo(child, depth-1, budget)
			if err != nil {
				return nativeNodeInfo{}, err
			}
			info.Children = append(info.Children, next)
		}
	}
	return info, nil
}

func readNativeArgs(arguments jsontext.Value, out any) error {
	if arguments.Kind() != '{' || json.Unmarshal(arguments, out, json.RejectUnknownMembers(true), toolNumbers) != nil {
		return errors.New("Invalid arguments for this document tool.")
	}
	return nil
}

type designRenderMutation struct {
	JSX     string   `json:"jsx"`
	Parent  string   `json:"parent_id"`
	Replace string   `json:"replace_id"`
	Insert  *int     `json:"insert_index"`
	X       *float32 `json:"x"`
	Y       *float32 `json:"y"`
}

func (s *nativeSession) render(arguments jsontext.Value) (Reply, error) {
	var input designRenderMutation
	if err := readNativeArgs(arguments, &input); err != nil {
		return Reply{}, err
	}
	if input.Insert != nil && *input.Insert < 0 && input.Replace == "" {
		return Reply{}, errors.New("Render insertion index must be a non-negative integer.")
	}
	if strings.Contains(input.Parent, "/") || strings.Contains(input.Replace, "/") {
		return s.renderClaimedSlot(input)
	}
	parent := s.page
	if input.Parent != "" {
		var err error
		if parent, err = figcodec.ParseID(input.Parent); err != nil {
			return Reply{}, err
		}
	}
	var replace *figcodec.Node
	if input.Replace != "" {
		id, err := figcodec.ParseID(input.Replace)
		node, found := s.doc.Node(id)
		if slot, ok := s.generatedSlot(id); ok {
			node, found = figcodec.Node{ID: id, Parent: slot.owner, HasParent: true}, true
		}
		if err != nil || !found || !node.HasParent || !s.canEdit(id) || node.Kind == "CANVAS" ||
			input.Parent != "" && (parent != node.Parent || !s.canEdit(parent)) {
			return Reply{}, errors.New("The replaced layer must stay within the selected layers and its original parent.")
		}
		parent, replace = node.Parent, &node
	} else if !s.canEdit(parent) {
		return Reply{}, errors.New("New layers must stay within the selected layers.")
	}
	elements, err := input.elements()
	if err != nil {
		return Reply{}, err
	}

	var roots []figcodec.ID
	parentNode, _ := s.doc.Node(parent)
	materialize := parentNode.IsGeneratedFrame()
	if materialize && (!s.canEdit(parent) || !s.canChangeStructure(parentNode)) {
		return Reply{}, errors.New("Render requires an editable FigJam host.")
	}
	var warnings []string
	newOwners := make(map[figcodec.ID][]nativeGeneratedChild)
	err = s.doc.EditWithConnectorRouting(s.ctx, s.canEdit, func(draft *figcodec.Document) error {
		if materialize {
			if err := s.materializeGeneratedOwner(draft, parentNode); err != nil {
				return err
			}
			if replace != nil {
				physical, found := draft.Node(replace.ID)
				if !found {
					return errors.New("The generated layer was not found in its host.")
				}
				replace = &physical
			} else if known := s.generatedOwners[parent]; input.Insert != nil && len(known) > 0 {
				// 公开槽按画布顺序编号，内部轮廓不占位置。
				host, _ := draft.Node(parent)
				index := len(host.Children)
				if *input.Insert < len(known) {
					index = slices.Index(host.Children, known[*input.Insert].id)
					if index < 0 {
						return errors.New("The generated layer was not found at the requested insertion index.")
					}
				}
				input.Insert = &index
			}
		}
		var err error
		roots, warnings, err = s.renderDesignLayers(draft, parent, replace, input, elements, newOwners)
		if err != nil {
			return err
		}
		n, _ := draft.Node(parent)
		// 模板本次仍使用原有的子层位置；转成普通框架后，后续结构编辑按常规布局重排。
		if !materialize && hasNativeStack(n) {
			if !s.canEdit(parent) {
				return errors.New("This change would reflow outside the selected layers. Select the layout container.")
			}
			if err := s.reflowLayout(draft, parent); err != nil {
				return err
			}
		}
		connectorWarnings, err := s.resolveAuthoredConnectors(draft, elements, roots)
		warnings = append(warnings, connectorWarnings...)
		return err
	})
	if err != nil {
		return Reply{}, err
	}
	s.rememberGeneratedChildren(newOwners)
	if replace != nil {
		for i, target := range s.selection {
			if target == replace.ID {
				s.selection[i] = roots[0]
				s.selection = append(s.selection, roots[1:]...)
			}
		}
	}
	s.revision++
	return s.renderDesignReply(roots, warnings, "")
}

func (input designRenderMutation) elements() ([]designElement, error) {
	root, err := parseDesignJSX(input.JSX)
	if err != nil {
		return nil, err
	}
	if root.tag != "" {
		return []designElement{root}, nil
	}
	if len(root.children) == 0 {
		return nil, errors.New("Design JSX must create at least one layer.")
	}
	return root.children, nil
}

func (s *nativeSession) renderDesignLayers(
	doc *figcodec.Document,
	parent figcodec.ID,
	replace *figcodec.Node,
	input designRenderMutation,
	elements []designElement,
	createdOwners map[figcodec.ID][]nativeGeneratedChild,
) ([]figcodec.ID, []string, error) {
	container, _ := doc.Node(parent)
	x, y := input.X, input.Y
	if replace != nil && (container.Stack.Direction != "GRID" || replace.LayoutAbsolute) {
		if x == nil {
			x = &replace.Transform[2]
		}
		if y == nil {
			y = &replace.Transform[5]
		}
	}
	clipNewRoots := replace == nil && container.Kind == "CANVAS"
	for _, element := range elements {
		if clipNewRoots && (element.tag == "Frame" || element.tag == "View") {
			if _, specified := element.props["overflow"]; !specified {
				element.props["overflow"] = "hidden"
			}
		}
		if x != nil {
			element.props["x"] = float64(*x)
		}
		if y != nil {
			element.props["y"] = float64(*y)
		}
	}
	author := *s
	author.designWarnings = nil
	author.generatedOwners = createdOwners
	author.designStyles = figcodec.NewStyleResolver(doc)
	roots, err := author.addDesignChildren(doc, parent, elements)
	if err != nil {
		return nil, nil, err
	}
	index := input.Insert
	if replace != nil {
		position := slices.Index(container.Children, replace.ID)
		if position < 0 {
			return nil, nil, errors.New("The replaced layer is missing from its original parent.")
		}
		index = &position
		if err := doc.Delete(s.ctx, replace.ID); err != nil {
			return nil, nil, err
		}
	}
	if index != nil {
		if err := doc.InsertLayersAt(s.ctx, parent, roots, *index); err != nil {
			return nil, nil, err
		}
	}
	return roots, author.designWarnings, nil
}

func (s *nativeSession) renderDesignReply(roots []figcodec.ID, warnings []string, prefix string) (Reply, error) {
	first, _ := s.doc.Node(roots[0])
	created := make([]string, 0, len(roots))
	for _, id := range roots {
		created = append(created, prefix+id.String())
	}
	children := make([]string, 0, len(first.Children))
	for _, id := range first.Children {
		children = append(children, prefix+id.String())
	}
	for _, child := range s.generatedOwners[first.ID] {
		children = append(children, prefix+child.id.String())
	}
	result := map[string]any{
		"ids": created, "id": created[0], "name": first.Name, "type": publicNodeKind(first), "children": children,
	}
	if len(warnings) > 0 {
		result["warnings"] = warnings
	}
	if len(roots) > 1 {
		siblings := make([]map[string]string, 0, len(roots)-1)
		for _, id := range roots[1:] {
			n, _ := s.doc.Node(id)
			siblings = append(siblings, map[string]string{"id": prefix + id.String(), "name": n.Name, "type": publicNodeKind(n)})
		}
		result["siblings"] = siblings
	}
	return marshalNativeReply(result)
}

func (s *nativeSession) registeredImage(hash string) ([]byte, error) {
	for _, asset := range s.assets {
		if asset.Info.ImageHash == hash {
			return asset.Bytes, nil
		}
	}
	if s.doc != nil {
		// get_jsx 返回归档中的图片身份。重用时从本文件读取同一原图。
		if data, err := s.doc.Image(s.ctx, hash); err == nil {
			return data, nil
		}
	}
	return nil, fmt.Errorf("The imageHash %q is not registered.", hash)
}
