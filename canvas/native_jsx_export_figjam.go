package canvas

import (
	"cmp"
	"fmt"
	"math"
	"strings"

	figcodec "github.com/godeps/gofig/codec"
)

// 生成图层的 JSX 属性遵循 design/packages/design-jsx/src/figjam。
// OpenPencil 上游 05bd7c6b0329ffaca387240ba9a82dbdc26bdf0a，MIT 见 design/LICENSE。
func (e *nativeJSXExport) figJamElement(tag string, node, parent figcodec.Node) error {
	doc, ctx := e.session.doc, e.session.ctx
	frame, err := doc.GeneratedFrame(ctx, node.ID)
	if err != nil {
		return err
	}
	background, label := frame.Slots[0], frame.Slots[1]
	text, err := e.figJamText(node.ID, label)
	if err != nil {
		return err
	}

	out := &e.out
	out.write("<" + tag)
	if tag == "Connector" {
		if node.Name != "Connector line" {
			out.attr("name", node.Name)
		}
	} else {
		defaultName := "Sticky"
		if tag == "Shape" {
			defaultName = "Shape with text"
		}
		if frame.Fields["autoRename"] != true || node.Name != cmp.Or(strings.TrimSpace(text.node.Text), defaultName) {
			out.attr("name", node.Name)
		}
		if err := e.figJamPosition(node, parent); err != nil {
			return err
		}
	}
	if err := e.nodeFields(node, false); err != nil {
		return err
	}
	switch tag {
	case "Sticky":
		err = e.stickyProps(node, frame, text.node, background)
	case "Shape":
		err = e.shapeProps(node, frame, text.node, background)
	case "Connector":
		err = e.connectorProps(node.ID, frame, background)
	}
	if err != nil {
		return err
	}
	if node.Opacity != 1 {
		out.numAttr("opacity", node.Opacity)
	}
	if !node.Visible {
		out.boolAttr("visible", false)
	}
	if node.Locked {
		out.boolAttr("locked", true)
	}
	if text.node.Text == "" {
		out.write(" />")
		return out.err
	}
	return e.textChildren(tag, text, nil)
}

func (e *nativeJSXExport) figJamPosition(node, parent figcodec.Node) error {
	position, degrees, flip := nativeJSXPlacement(node)
	if flip || node.Kind == "STICKY" && degrees != 0 {
		return fmt.Errorf("JSX export cannot represent the transform of %s %q.", node.Kind, node.Name)
	}
	out := &e.out
	if node.LayoutAbsolute {
		out.attr("position", "absolute")
	}
	if node.LayoutAbsolute || parent.Stack.Direction == "" || parent.Stack.Direction == "NONE" {
		if position[0] != 0 {
			out.numAttr("x", position[0])
		}
		if position[1] != 0 {
			out.numAttr("y", position[1])
		}
	}
	if degrees != 0 {
		out.literalAttr("rotate", degrees)
	}
	return out.err
}

func (e *nativeJSXExport) figJamText(owner figcodec.ID, slot figcodec.GeneratedSlot) (nativeJSXText, error) {
	ctx := e.session.ctx
	node, err := e.session.doc.GeneratedNode(ctx, owner, slot, "TEXT")
	if err != nil {
		return nativeJSXText{}, err
	}
	if ref, ok := slot.Authored["styleIdForText"].(map[string]any); ok {
		style, err := e.styles.OccurrenceTextStyle(ctx, ref)
		if err != nil {
			return nativeJSXText{}, err
		}
		node = style.ApplyText(node)
	}
	source, _ := slot.Authored["textData"].(map[string]any)
	derived, _ := slot.Record()["derivedTextData"].(map[string]any)
	return nativeJSXText{node: node, source: source, derived: derived, scale: 1}, nil
}

func (e *nativeJSXExport) figJamTextPresets(text figcodec.Node) {
	out := &e.out
	switch size := text.FontSize; {
	case size > 80:
		out.attr("textSize", "huge")
	case size > 52:
		out.attr("textSize", "extraLarge")
	case size > 32:
		out.attr("textSize", "large")
	case size > 20:
		out.attr("textSize", "medium")
	}
	switch text.FontFamily {
	case "Merriweather":
		out.attr("typeface", "bookish")
	case "Roboto Mono":
		out.attr("typeface", "technical")
	case "Figma Hand":
		out.attr("typeface", "scribbled")
	}
}

func (e *nativeJSXExport) stickyProps(
	node figcodec.Node, frame *figcodec.GeneratedFrame, text figcodec.Node, background figcodec.GeneratedSlot,
) error {
	fills, err := e.figJamPaints(node.ID, background, "fillPaints", "styleIdForFill")
	if err != nil {
		return err
	}
	out := &e.out
	switch {
	case len(fills) == 0:
		out.attr("color", "transparent")
	case len(fills) == 1 && fills[0].Kind == "SOLID" && nativeJSXNormalBlend(fills[0].BlendMode):
		color := nativeJSXFigJamHex(fills[0])
		for name, hex := range stickyDesignColors {
			if color == hex {
				color = name
				break
			}
		}
		out.attr("color", color)
	default:
		return fmt.Errorf("JSX export cannot represent this sticky fill.")
	}

	scale := float32(1)
	author := frame.Slots[2]
	if author.Authored != nil {
		authorNode, err := e.session.doc.GeneratedNode(e.session.ctx, node.ID, author, "TEXT")
		if err != nil {
			return err
		}
		scale = cmp.Or(authorNode.FontSize, 14) / 12
		if authorNode.Text != "" {
			out.attr("author", authorNode.Text)
			if !authorNode.Visible || frame.Fields["hideAuthor"] == true {
				out.boolAttr("authorVisible", false)
			}
		}
	}
	if node.Width > 328*scale {
		out.boolAttr("wide", true)
	}
	// 缩放后的默认字号随比例变化，显式 FigJam 字号预设独立于比例。
	tracking := float32(-1.1)
	if text.FontFamily == "Figma Hand" {
		tracking = 0
	}
	if text.FontSize == 16*scale && text.LetterSpacing.Value == tracking {
		text.FontSize = 16
	}
	e.figJamTextPresets(text)
	if scale != 1 {
		out.numAttr("scale", scale)
	}
	return out.err
}

func (e *nativeJSXExport) shapeProps(
	node figcodec.Node, frame *figcodec.GeneratedFrame, text figcodec.Node, background figcodec.GeneratedSlot,
) error {
	out := &e.out
	kind, _ := frame.Fields["shapeWithTextType"].(string)
	if kind != "" && kind != "SQUARE" {
		out.attr("kind", strings.ToLower(kind))
	}
	e.figJamTextPresets(text)
	truncates := frame.Fields["shapeTruncates"] == true
	height := node.Height
	if userHeight, _ := frame.Fields["shapeUserHeight"].(float32); !truncates && userHeight > 0 {
		height = userHeight
	}
	if node.Width != 176 {
		out.numAttr("w", node.Width)
	}
	if height != 176 {
		out.numAttr("h", height)
	}
	if truncates {
		out.boolAttr("truncate", true)
	}
	fills, err := e.figJamPaints(node.ID, background, "fillPaints", "styleIdForFill")
	if err != nil {
		return err
	}
	if err := e.fillProps(node.Kind, fills); err != nil {
		return err
	}
	strokes, err := e.figJamPaints(node.ID, background, "strokePaints", "styleIdForStrokeFill")
	if err != nil {
		return err
	}
	paintNode, err := e.session.doc.GeneratedNode(e.session.ctx, node.ID, background, "RECTANGLE")
	if err != nil {
		return err
	}
	if _, hasStroke := background.Authored["strokeWeight"]; hasStroke || len(strokes) != 0 {
		cap, _ := background.Authored["strokeCap"].(string)
		style := nativeJSXStrokeStyle{cap: strings.ToLower(cap), dash: nativeJSXFigJamDash(background)}
		if err := e.writeStrokeProps(paintNode, strokes, style); err != nil {
			return err
		}
	}
	radius := float32(6)
	if kind == "ROUNDED_RECTANGLE" {
		radius = 0.4 * min(node.Width, node.Height)
	}
	if paintNode.HasRadius && paintNode.Radius != radius {
		out.numAttr("rounded", paintNode.Radius)
	}
	return out.err
}

func (e *nativeJSXExport) figJamPaints(
	owner figcodec.ID, slot figcodec.GeneratedSlot, field, reference string,
) ([]figcodec.Paint, error) {
	ctx, doc := e.session.ctx, e.session.doc
	ref, _ := slot.Authored[reference].(map[string]any)
	style, found, _, err := e.styles.Reference(ctx, ref)
	if err != nil {
		return nil, err
	}
	var paints []figcodec.Paint
	if found {
		paints, err = doc.Fills(ctx, style)
	} else {
		payload, _ := slot.Authored[field].([]any)
		paints, err = doc.DecodePaintPayload(ctx, payload)
	}
	if err != nil {
		return nil, err
	}
	return e.resolvePaintValues(owner, paints, nil)
}

func nativeJSXFigJamDash(slot figcodec.GeneratedSlot) []float32 {
	items, _ := slot.Authored["dashPattern"].([]any)
	dash := make([]float32, len(items))
	for i, value := range items {
		dash[i], _ = value.(float32)
	}
	return dash
}

func nativeJSXFigJamHex(paint figcodec.Paint) string {
	r, g, b := paint.Color.R, paint.Color.G, paint.Color.B
	a := paint.Color.A * paint.Opacity
	if !paint.Visible {
		a = 0
	}
	rgb := figcodec.RGBKey(figcodec.Color{R: r, G: g, B: b})
	if a == 1 {
		return fmt.Sprintf("#%02X%02X%02X", rgb[0], rgb[1], rgb[2])
	}
	return fmt.Sprintf("#%02X%02X%02X%02X", rgb[0], rgb[1], rgb[2], uint8(math.Round(float64(a)*255)))
}
