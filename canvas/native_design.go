package canvas

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"

	figcodec "github.com/godeps/gofig/codec"
)

func (s *nativeSession) addDesign(doc *figcodec.Document, parent figcodec.ID, node designElement) (figcodec.ID, error) {
	switch node.tag {
	case "Sticky", "Shape", "Connector":
		return s.addFigJamDesign(doc, parent, node)
	}
	if node.tag == "Text" && len(node.children) != 0 {
		if node.props["markdown"] == true {
			return figcodec.ID{}, errors.New("<Text markdown> holds only Markdown text, without child elements.")
		}
		return s.createInlineText(doc, parent, node)
	}
	switch node.tag {
	case "View":
		node.tag = "Frame"
	case "Rect":
		node.tag = "Rectangle"
	case "Section", "Component", "ComponentSet", "Instance":
		if node.props["grid"] == true && (node.tag == "Section" || node.tag == "Instance") {
			return figcodec.ID{}, fmt.Errorf("Design JSX grid is unsupported on <%s>.", node.tag)
		}
		return s.addDefinition(doc, parent, node)
	}
	spec, err := s.designLayer(doc, parent, node)
	if err != nil {
		return figcodec.ID{}, err
	}
	if spec.Kind == "TEXT" && node.props["markdown"] == true {
		return s.addMarkdownDesignText(doc, spec)
	}
	if grid := spec.Layout.Grid; grid != nil {
		node.children, err = materializeDesignGrid(s.ctx, grid, node.children)
		if err != nil {
			return figcodec.ID{}, err
		}
	}
	id, err := doc.AddLayer(s.ctx, spec)
	if err != nil {
		return figcodec.ID{}, err
	}
	if spec.Kind == "TEXT" {
		return id, s.measureDesignText(doc, id)
	}
	if _, err := s.addDesignChildren(doc, id, node.children); err != nil {
		return figcodec.ID{}, err
	}
	if spec.Layout.Grid != nil {
		return id, doc.ReflowInEdit(s.ctx, id, nil)
	}
	if spec.Layout.Stack != nil {
		if err := s.finishDesignStack(doc, id, spec.Layout.Stack.Align == "STRETCH"); err != nil {
			return figcodec.ID{}, err
		}
	}
	return id, nil
}

func (s *nativeSession) designLayer(doc *figcodec.Document, parent figcodec.ID, node designElement) (figcodec.LayerSpec, error) {
	spec := figcodec.LayerSpec{Parent: parent, Kind: strings.ToUpper(node.tag), Name: node.tag}
	switch node.tag {
	case "Frame", "Group", "Rectangle", "Ellipse", "Text", "Line", "Star", "Vector":
	case "Polygon":
		spec.Kind = "REGULAR_POLYGON"
	default:
		return spec, fmt.Errorf("Unsupported Design JSX element <%s>.", node.tag)
	}
	props, err := designProps(node)
	if err != nil {
		return spec, err
	}
	if name, supplied, err := optionalString(props, "name"); err != nil {
		return spec, err
	} else if supplied {
		spec.Name = name
	}
	parentNode, _ := doc.Node(parent)
	if err := layerBounds(&spec, parentNode, props); err != nil {
		return spec, err
	}
	if err := designLayout(&spec, parentNode, props); err != nil {
		return spec, err
	}
	if err := designVisual(&spec, props); err != nil {
		return spec, err
	}
	if err := s.layerPaints(&spec, props); err != nil {
		return spec, err
	}
	switch spec.Kind {
	case "TEXT":
		autoParent := parentNode.Stack.Direction != "" && parentNode.Stack.Direction != "NONE"
		err = s.textLayer(&spec, props, node.text, node.static, autoParent)
	case "VECTOR":
		err = vectorLayer(&spec, props)
	}
	if err != nil {
		return spec, err
	}
	err = s.designLayerBindings(doc, &spec, props)
	return spec, err
}

func layerBounds(spec *figcodec.LayerSpec, parent figcodec.Node, props map[string]any) error {
	width, height := float32(100), float32(100)
	if spec.Kind == "TEXT" {
		width, height = max(100, parent.Width), 0
	}
	var err error
	spec.Bounds.Width, err = designDimension(props, "w", width, parent.Width)
	if err != nil {
		return err
	}
	spec.Bounds.Height, err = designDimension(props, "h", height, parent.Height)
	if err != nil {
		return err
	}
	spec.Bounds.X, _, err = optionalNumber(props, "x")
	if err != nil {
		return err
	}
	spec.Bounds.Y, _, err = optionalNumber(props, "y")
	return err
}

func designDimension(props map[string]any, name string, initial, parentSize float32) (float32, error) {
	switch props[name] {
	case "fill":
		if parentSize > 0 {
			return parentSize, nil
		}
		return initial, nil
	case "hug":
		return initial, nil
	}
	if value, supplied, err := optionalNumber(props, name); supplied || err != nil {
		return value, err
	}
	return initial, nil
}

func optionalString(props map[string]any, name string) (string, bool, error) {
	raw, supplied := props[name]
	if !supplied {
		return "", false, nil
	}
	value, valid := raw.(string)
	if !valid {
		return "", true, fmt.Errorf("Design JSX prop %q requires a string.", name)
	}
	return value, true, nil
}

func optionalNumber(props map[string]any, name string) (float32, bool, error) {
	raw, supplied := props[name]
	if !supplied {
		return 0, false, nil
	}
	value, valid := raw.(float64)
	if !valid || math.IsNaN(value) || value < -10_000_000 || value > 10_000_000 {
		return 0, true, fmt.Errorf("Design JSX prop %q requires a finite number in range.", name)
	}
	return float32(value), true, nil
}

func designNumberPointer(props map[string]any, name string) (*float32, error) {
	value, supplied, err := optionalNumber(props, name)
	if err != nil || !supplied {
		return nil, err
	}
	return &value, nil
}

func designBool(props map[string]any, name string) (*bool, error) {
	raw, exists := props[name]
	if !exists {
		return nil, nil
	}
	value, ok := raw.(bool)
	if !ok {
		return nil, fmt.Errorf("Design JSX prop %q requires a boolean.", name)
	}
	return &value, nil
}

func designEnum(props map[string]any, name string, values ...string) (string, error) {
	value, present, err := optionalString(props, name)
	if err != nil || !present {
		return "", err
	}
	value = strings.ToUpper(value)
	if !slices.Contains(values, value) {
		return "", fmt.Errorf("Invalid Design JSX %s value %q.", name, value)
	}
	return value, nil
}
