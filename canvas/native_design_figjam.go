package canvas

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	figcodec "github.com/godeps/gofig/codec"
)

func (s *nativeSession) addFigJamDesign(doc *figcodec.Document, parent figcodec.ID, node designElement) (figcodec.ID, error) {
	props, err := figJamDesignProps(node)
	if err != nil {
		return figcodec.ID{}, err
	}
	content, err := s.readInlineText(node)
	if err != nil {
		return figcodec.ID{}, err
	}
	name, named, err := optionalString(props, "name")
	if err != nil {
		return figcodec.ID{}, err
	}
	spec := figcodec.FigJamSpec{
		Layer: figcodec.LayerSpec{Parent: parent, Name: name}, AutoRename: !named && node.tag != "Connector",
		Text: figJamDesignText(content.text.String(), content.runs, content.paragraphs),
	}
	parentNode, _ := doc.Node(parent)
	if err := designLayout(&spec.Layer, parentNode, props); err != nil {
		return figcodec.ID{}, err
	}
	spec.Layer.Bounds.X, _, err = optionalNumber(props, "x")
	if err != nil {
		return figcodec.ID{}, err
	}
	spec.Layer.Bounds.Y, _, err = optionalNumber(props, "y")
	if err != nil {
		return figcodec.ID{}, err
	}
	if !named && node.tag != "Connector" {
		spec.Layer.Name = strings.TrimSpace(spec.Text.Layer.Text)
	}
	switch node.tag {
	case "Sticky":
		spec.Layer.Kind, spec.Layer.Name = "STICKY", cmp.Or(spec.Layer.Name, "Sticky")
		err = stickyDesign(&spec, props)
	case "Shape":
		spec.Layer.Kind, spec.Layer.Name = "SHAPE_WITH_TEXT", cmp.Or(spec.Layer.Name, "Shape with text")
		err = s.shapeDesign(&spec, props)
	case "Connector":
		spec.Layer.Kind, spec.Layer.Name = "CONNECTOR", cmp.Or(spec.Layer.Name, "Connector line")
		spec.Layer.Layout.Absolute = true
		err = s.connectorDesign(doc, &spec, props)
	}
	if err != nil {
		return figcodec.ID{}, fmt.Errorf("<%s>: %w", node.tag, err)
	}
	if err := designVisual(&spec.Layer, props); err != nil {
		return figcodec.ID{}, err
	}
	if spec.Layer.Kind == "STICKY" {
		// FigJam 的便签投影以页面像素为单位，不随便签 scale 改变。
		for _, shadow := range [...]struct{ y, radius, alpha float32 }{
			{2.5, 2, .02}, {3, 5, .04}, {8, 10, .08},
		} {
			spec.Layer.Visual.Effects = append(spec.Layer.Visual.Effects, figcodec.LayerEffect{
				Effect: figcodec.Effect{Kind: "DROP_SHADOW", Y: shadow.y, Radius: shadow.radius,
					Color: figcodec.Color{A: shadow.alpha}, ShowBehind: true},
				Visible: true, Blend: "NORMAL",
			})
		}
	}
	if spec.Layer.Kind == "SHAPE_WITH_TEXT" && props["rounded"] == nil {
		spec.Layer.Radius = 6
		if spec.ShapeKind == "ROUNDED_RECTANGLE" {
			spec.Layer.Radius = 0.4 * min(spec.Layer.Bounds.Width, spec.Layer.Bounds.Height)
		}
	}
	if spec.Connector != nil {
		spec.Layer.Radius = 24
	}
	id, err := doc.AddFigJamLayer(s.ctx, spec)
	if err != nil || s.generatedOwners == nil {
		return id, err
	}
	return id, s.reserveGeneratedChildren(doc, id, spec.Layer.Kind)
}

func figJamDesignProps(node designElement) (map[string]any, error) {
	common := []string{"key", "name", "visible", "locked", "opacity", "blendMode", "x", "y", "top", "left", "position"}
	var usual, special []string
	switch node.tag {
	case "Sticky":
		special = []string{"color", "author", "authorVisible", "wide", "scale", "textSize", "typeface"}
	case "Shape":
		usual = []string{"w", "h", "rotate", "rounded", "bg", "fills", "stroke", "strokes", "strokeWidth", "strokeAlign", "strokeCap", "strokeJoin", "strokeDash", "dashPattern"}
		special = []string{"kind", "truncate", "textSize", "typeface"}
	case "Connector":
		usual = []string{"stroke", "strokeWidth", "dashPattern"}
		special = []string{"from", "to", "fromSide", "toSide", "line", "startCap", "endCap"}
	}
	ordinary, extra := maps.Clone(node.props), make(map[string]any)
	for _, name := range special {
		if value := ordinary[name]; value != nil {
			extra[name] = value
		}
		delete(ordinary, name)
	}
	props, err := designProps(designElement{tag: node.tag, props: ordinary})
	if err != nil {
		return nil, err
	}
	for _, name := range slices.Sorted(maps.Keys(props)) {
		if !slices.Contains(common, name) && !slices.Contains(usual, name) && name != "style" {
			return nil, fmt.Errorf("unsupported Design JSX prop %q on <%s>", name, node.tag)
		}
	}
	maps.Copy(props, extra)
	return props, nil
}

func figJamDesignText(text string, runs []figcodec.InlineTextRun, paragraphs []figcodec.InlineTextParagraph) figcodec.FigJamText {
	return figcodec.FigJamText{
		Layer: figcodec.LayerSpec{
			Text: text, FontFamily: "Inter", FontStyle: "Medium", FontSize: 16, TextAutoResize: "HEIGHT",
			Visual: figcodec.LayerVisual{Fills: []figcodec.LayerPaint{solidDesignPaint(figcodec.Color{A: .8})}},
			Typography: figcodec.LayerTypography{
				Format:        figcodec.TextFormat{Horizontal: "LEFT", Vertical: "TOP"},
				LineHeight:    figcodec.TextLength{Value: 150, Unit: "PERCENT"},
				LetterSpacing: figcodec.TextLength{Value: -1.1, Unit: "PERCENT"},
			},
		},
		Runs: runs, Paragraphs: paragraphs,
	}
}

func figJamDesignTypeface(text *figcodec.LayerSpec, props map[string]any, scale float32) error {
	size, err := designEnum(props, "textSize", "SMALL", "MEDIUM", "LARGE", "EXTRALARGE", "HUGE")
	if err != nil {
		return err
	}
	face, err := designEnum(props, "typeface", "SIMPLE", "BOOKISH", "TECHNICAL", "SCRIBBLED")
	if err != nil {
		return err
	}
	text.FontSize *= scale
	spacing := &text.Typography.LetterSpacing.Value
	switch size {
	case "SMALL":
		text.FontSize, *spacing = 16, -1.1
	case "MEDIUM":
		text.FontSize, *spacing = 24, -1.9
	case "LARGE":
		text.FontSize, *spacing = 40, -2.2
	case "EXTRALARGE":
		text.FontSize, *spacing = 64, -2.2
	case "HUGE":
		text.FontSize, *spacing = 96, -2.3
	}
	switch face {
	case "BOOKISH":
		text.FontFamily, text.FontStyle = "Merriweather", "Regular"
	case "TECHNICAL":
		text.FontFamily, text.FontStyle = "Roboto Mono", "Medium"
	case "SCRIBBLED":
		text.FontFamily, text.FontStyle, *spacing = "Figma Hand", "Regular", 0
	}
	return nil
}

var stickyDesignColors = map[string]string{
	"white": "#FFFFFF", "gray": "#E6E6E6", "red": "#FFAFA3", "orange": "#FFD3A8", "yellow": "#FFE299",
	"green": "#B3EFBD", "teal": "#B3F4EF", "blue": "#A8DAFF", "violet": "#D3BDFF", "pink": "#FFA8DB",
}

func stickyDesign(spec *figcodec.FigJamSpec, props map[string]any) error {
	color, _, err := optionalString(props, "color")
	if err != nil {
		return err
	}
	color = cmp.Or(color, "blue")
	fill, err := designColor(cmp.Or(stickyDesignColors[color], color))
	if err != nil {
		return err
	}
	spec.Layer.Visual.Fills = []figcodec.LayerPaint{solidDesignPaint(fill)}
	scale, scaled, err := optionalNumber(props, "scale")
	if err != nil || scaled && scale <= 0 {
		return errors.New("sticky scale requires a positive number")
	}
	if !scaled {
		scale = 1
	}
	wide, err := designBool(props, "wide")
	if err != nil {
		return err
	}
	spec.Layer.Bounds.Width, spec.Layer.Bounds.Height = 240*scale, 240*scale
	if wide != nil && *wide {
		spec.Layer.Bounds.Width = 416 * scale
	}
	author, _, err := optionalString(props, "author")
	if err != nil {
		return err
	}
	visible, err := designBool(props, "authorVisible")
	if err != nil {
		return err
	}
	spec.Author = figJamDesignText(author, nil, nil)
	spec.Author.Layer.FontSize = 12 * scale
	spec.Author.Layer.Visual.Visible = new(author != "" && (visible == nil || *visible))
	spec.Author.Layer.Visual.Fills = []figcodec.LayerPaint{solidDesignPaint(figcodec.Color{A: 128.0 / 255})}
	spec.Author.Layer.Typography.LineHeight = figcodec.TextLength{Value: 16 * scale, Unit: "PIXELS"}
	return figJamDesignTypeface(&spec.Text.Layer, props, scale)
}

func (s *nativeSession) shapeDesign(spec *figcodec.FigJamSpec, props map[string]any) error {
	var err error
	spec.ShapeKind, _, err = optionalString(props, "kind")
	if err != nil {
		return err
	}
	spec.ShapeKind = strings.ToUpper(spec.ShapeKind)
	truncate, err := designBool(props, "truncate")
	if err != nil {
		return err
	}
	spec.Truncate = truncate != nil && *truncate
	for _, dimension := range [...]struct {
		key  string
		axis *float32
	}{{"w", &spec.Layer.Bounds.Width}, {"h", &spec.Layer.Bounds.Height}} {
		value, supplied, err := optionalNumber(props, dimension.key)
		if err != nil || supplied && value <= 0 {
			return fmt.Errorf("shape %s requires a positive number", dimension.key)
		}
		*dimension.axis = cmp.Or(value, 176)
	}
	spec.Text.Layer.Typography.Format.Horizontal = "CENTER"
	if err := figJamDesignTypeface(&spec.Text.Layer, props, 1); err != nil {
		return err
	}
	return s.layerPaints(&spec.Layer, props)
}

func (s *nativeSession) connectorDesign(doc *figcodec.Document, spec *figcodec.FigJamSpec, props map[string]any) error {
	connector := new(figcodec.FigJamConnector)
	var err error
	connector.Line, err = designEnum(props, "line", "ELBOWED", "STRAIGHT", "CURVED")
	if err != nil {
		return err
	}
	caps := []string{"NONE", "ROUND", "SQUARE", "ARROW_LINES", "ARROW_EQUILATERAL", "TRIANGLE_FILLED", "DIAMOND_FILLED", "CIRCLE_FILLED"}
	connector.StartCap, err = designEnum(props, "startCap", caps...)
	if err != nil {
		return err
	}
	connector.EndCap, err = designEnum(props, "endCap", caps...)
	if err != nil {
		return err
	}
	connector.Start, err = s.connectorDesignEndpoint(doc, spec.Layer, props, "from")
	if err != nil {
		return fmt.Errorf("connector from: %w", err)
	}
	connector.End, err = s.connectorDesignEndpoint(doc, spec.Layer, props, "to")
	if err != nil {
		return fmt.Errorf("connector to: %w", err)
	}
	spec.Connector = connector
	spec.Text.Layer.TextAutoResize = "WIDTH_AND_HEIGHT"
	spec.Text.Layer.Visual.Fills = []figcodec.LayerPaint{solidDesignPaint(figcodec.Color{A: 1})}
	spec.Text.Layer.Typography.Format.Horizontal = "CENTER"
	spec.Text.Layer.Typography.LineHeight = figcodec.TextLength{Value: 24, Unit: "PIXELS"}
	spec.Text.Layer.Typography.LetterSpacing = figcodec.TextLength{}
	if props["stroke"] == nil {
		props["stroke"] = "#757575"
	}
	if props["strokeWidth"] == nil {
		props["strokeWidth"] = float64(4)
	}
	width, _, err := optionalNumber(props, "strokeWidth")
	if err != nil || width <= 0 {
		return errors.New("connector strokeWidth requires a positive number")
	}
	props["strokeAlign"], props["strokeJoin"] = "CENTER", "ROUND"
	return designStrokes(&spec.Layer, props)
}

func (s *nativeSession) connectorDesignEndpoint(doc *figcodec.Document, layer figcodec.LayerSpec, props map[string]any, key string) (figcodec.FigJamEndpoint, error) {
	var end figcodec.FigJamEndpoint
	magnet, err := designEnum(props, key+"Side", "AUTO", "TOP", "RIGHT", "BOTTOM", "LEFT", "CENTER")
	if err != nil {
		return end, err
	}
	switch value := props[key].(type) {
	case nil:
		end.Position = figcodec.VectorPoint{X: float64(layer.Bounds.X), Y: float64(layer.Bounds.Y)}
	case map[string]any:
		x, hasX, errX := optionalNumber(value, "x")
		y, hasY, errY := optionalNumber(value, "y")
		if errX != nil || errY != nil || !hasX || !hasY || len(value) != 2 {
			return end, errors.New("a free endpoint requires {x, y} coordinates")
		}
		end.Position = figcodec.VectorPoint{X: float64(x), Y: float64(y)}
	case string:
		// 名称只可绑定到本次 JSX 创建的图层。它们在根和容器都排版后统一解析。
		end.Magnet = magnet
	default:
		return end, errors.New("an endpoint requires a layer name, ID, or {x, y}")
	}
	return end, nil
}
