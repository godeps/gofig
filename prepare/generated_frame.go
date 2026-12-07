package prepare

import (
	"context"
	"fmt"
	"math"
	"slices"

	figcodec "github.com/godeps/gofig/codec"
)

const (
	generatedStickyBackground uint32 = iota
	generatedStickyBody
	generatedStickyAuthor
)

const (
	generatedShapeBackground uint32 = iota
	generatedShapeLabel
)

const (
	generatedConnectorLine uint32 = iota
	generatedConnectorLabel
	generatedConnectorLabelBackground
)

var shapeWithTextTypes = []string{
	"SQUARE", "ELLIPSE", "DIAMOND", "TRIANGLE_UP", "TRIANGLE_DOWN", "ROUNDED_RECTANGLE",
	"PARALLELOGRAM_RIGHT", "PARALLELOGRAM_LEFT", "ENG_DATABASE", "ENG_QUEUE", "ENG_FILE", "ENG_FOLDER",
	"TRAPEZOID", "PREDEFINED_PROCESS", "SHIELD", "DOCUMENT_SINGLE", "DOCUMENT_MULTIPLE", "MANUAL_INPUT",
	"HEXAGON", "CHEVRON", "PENTAGON", "OCTAGON", "STAR", "PLUS", "ARROW_LEFT", "ARROW_RIGHT",
	"SUMMING_JUNCTION", "OR", "SPEECH_BUBBLE", "INTERNAL_STORAGE",
}

var connectorMagnets = []string{"NONE", "AUTO", "AUTO_HORIZONTAL", "TOP", "RIGHT", "BOTTOM", "LEFT", "CENTER", "EDGE", "ABSOLUTE"}
var connectorCaps = []string{"NONE", "ROUND", "SQUARE", "ARROW_LINES", "ARROW_EQUILATERAL", "TRIANGLE_FILLED", "DIAMOND_FILLED", "CIRCLE_FILLED"}
var connectorLineTypes = []string{"ELBOWED", "STRAIGHT", "CURVED"}

// projectGeneratedFrame 把 FigJam 生成框架的虚拟插槽展开成场景中的真实子层。
func (p *sceneProjection) projectGeneratedFrame(ctx context.Context, owner figcodec.Node, parent map[string]any) ([]figcodec.ID, error) {
	frame, err := p.document.GeneratedFrame(ctx, owner.ID)
	if err != nil || frame == nil {
		return nil, err
	}
	if !owner.HasSize {
		owner.Width, owner.Height = float32(layerNumber(parent, "width")), float32(layerNumber(parent, "height"))
	}
	if len(owner.Children) != 0 {
		return nil, fmt.Errorf("%w: FigJam 生成框架同时含普通子层", ErrUnsupported)
	}
	switch owner.Kind {
	case "STICKY":
		return p.projectSticky(ctx, owner, parent, frame)
	case "SHAPE_WITH_TEXT":
		return p.projectShapeWithText(ctx, owner, parent, frame)
	case "CONNECTOR":
		return p.projectConnector(ctx, owner, parent, frame)
	default:
		return nil, fmt.Errorf("%w: FigJam 生成框架类型 %s", ErrUnsupported, owner.Kind)
	}
}

func (p *sceneProjection) projectSticky(ctx context.Context, owner figcodec.Node, parent map[string]any, frame *figcodec.GeneratedFrame) ([]figcodec.ID, error) {
	if err := p.applyGeneratedAppearance(ctx, owner, parent, frame.Slots[generatedStickyBackground], false); err != nil {
		return nil, err
	}
	scale := 1.0
	if author, found := frame.Slots[generatedStickyAuthor]; found && author.Authored != nil {
		node, err := p.document.GeneratedNode(ctx, owner.ID, author, "TEXT")
		if err != nil {
			return nil, err
		}
		fontSize := float64(node.FontSize)
		if _, declared := author.Authored["fontSize"]; !declared {
			fontSize = 14
		}
		scale = fontSize / 12
	}
	padding := 20 * scale
	parent["layoutMode"], parent["primaryAxisAlign"], parent["counterAxisAlign"] = "VERTICAL", "SPACE_BETWEEN", "MIN"
	parent["primaryAxisSizing"], parent["counterAxisSizing"] = "HUG", "FIXED"
	parent["itemSpacing"] = 16 * scale
	parent["paddingTop"], parent["paddingRight"] = padding, padding
	parent["paddingBottom"], parent["paddingLeft"] = padding, padding
	parent["minHeight"], parent["cornerRadius"], parent["clipsContent"] = 240*scale, 0, false

	bodyID, body, err := p.projectGeneratedLayer(ctx, owner, frame.Slots[generatedStickyBody], "TEXT", "Text")
	if err != nil {
		return nil, err
	}
	authorID, author, err := p.projectGeneratedLayer(ctx, owner, frame.Slots[generatedStickyAuthor], "TEXT", "Author")
	if err != nil {
		return nil, err
	}
	for _, layer := range []map[string]any{body, author} {
		layer["textAutoResize"], layer["layoutAlignSelf"] = "HEIGHT", "STRETCH"
	}
	return p.installGeneratedChildren(parent, generatedChild{bodyID, body}, generatedChild{authorID, author}), nil
}

func (p *sceneProjection) projectShapeWithText(ctx context.Context, owner figcodec.Node, parent map[string]any, frame *figcodec.GeneratedFrame) ([]figcodec.ID, error) {
	if err := p.applyGeneratedAppearance(ctx, owner, parent, frame.Slots[generatedShapeBackground], true); err != nil {
		return nil, err
	}
	kind, _ := frame.Fields["shapeWithTextType"].(string)
	if !slices.Contains(shapeWithTextTypes, kind) {
		kind = "SQUARE"
	}
	userHeight := finitePositive(frame.Fields["shapeUserHeight"])
	if userHeight <= 0 {
		userHeight = float64(owner.Height)
	}
	truncates, _ := frame.Fields["shapeTruncates"].(bool)
	parent["shapeWithTextType"], parent["shapeUserHeight"], parent["shapeTruncates"] = kind, userHeight, truncates

	box := shapeWithTextLabelBox(kind, float64(owner.Width), float64(owner.Height))
	parent["layoutMode"], parent["primaryAxisAlign"], parent["counterAxisAlign"] = "VERTICAL", "CENTER", "CENTER"
	parent["primaryAxisSizing"], parent["counterAxisSizing"], parent["itemSpacing"] = "FIXED", "FIXED", 0
	parent["paddingTop"], parent["paddingRight"] = box.y, max(0, float64(owner.Width)-box.x-box.width)
	parent["paddingBottom"], parent["paddingLeft"] = max(0, float64(owner.Height)-box.y-box.height), box.x
	parent["clipsContent"] = false
	if kind == "ROUNDED_RECTANGLE" {
		parent["cornerRadius"] = 0.4 * min(float64(owner.Width), float64(owner.Height))
	}

	labelSlot := frame.Slots[generatedShapeLabel]
	projectedSlot := labelSlot
	if labelSlot.Authored == nil {
		// Shape importer intentionally ignores a derived label without an authored entry.
		projectedSlot = figcodec.GeneratedSlot{}
	}
	labelID, label, err := p.projectGeneratedLayer(ctx, owner, projectedSlot, "TEXT", "Text")
	if err != nil {
		return nil, err
	}
	if labelSlot.Authored == nil {
		applyDefaultShapeLabel(label, box)
	}
	label["textAutoResize"], label["layoutAlignSelf"] = "HEIGHT", "STRETCH"
	return p.installGeneratedChildren(parent, generatedChild{labelID, label}), nil
}

func (p *sceneProjection) projectConnector(ctx context.Context, owner figcodec.Node, parent map[string]any, frame *figcodec.GeneratedFrame) ([]figcodec.ID, error) {
	parent["fills"], parent["strokes"] = []map[string]any{}, []map[string]any{}
	lineType, _ := frame.Fields["connectorLineStyle"].(string)
	if !slices.Contains(connectorLineTypes, lineType) {
		lineType = "ELBOWED"
	}
	parent["connectorLineType"] = lineType
	parent["connectorStartCap"] = connectorCap(frame.Fields["connectorStartCap"], "ROUND")
	parent["connectorEndCap"] = connectorCap(frame.Fields["connectorEndCap"], "ARROW_LINES")
	x, _ := parent["x"].(float64)
	y, _ := parent["y"].(float64)
	parent["connectorControlPoints"] = connectorControlPoints(frame.Fields["connectorControlPoints"], x, y)
	parent["connectorCurveHandles"] = connectorCurveHandles(frame.Fields["connectorBezierControlPoints"], x, y)
	parent["connectorLabelPosition"] = connectorLabelPosition(frame.Fields["connectorTextMidpoint"])

	lineID, line, err := p.projectGeneratedLayer(ctx, owner, frame.Slots[generatedConnectorLine], "VECTOR", "Line")
	if err != nil {
		return nil, err
	}
	plateID, plate, err := p.projectGeneratedLayer(ctx, owner, frame.Slots[generatedConnectorLabelBackground], "RECTANGLE", "Label background")
	if err != nil {
		return nil, err
	}
	labelID, label, err := p.projectGeneratedLayer(ctx, owner, frame.Slots[generatedConnectorLabel], "TEXT", "Label")
	if err != nil {
		return nil, err
	}
	textNode, err := p.document.GeneratedNode(ctx, owner.ID, frame.Slots[generatedConnectorLabel], "TEXT")
	if err != nil {
		return nil, err
	}
	visible := textNode.Text != ""
	plate["visible"], label["visible"] = visible, visible
	label["x"] = layerNumber(label, "x") + layerNumber(plate, "x")
	label["y"] = layerNumber(label, "y") + layerNumber(plate, "y")

	parent["connectorStart"] = p.connectorEndpoint(frame.Fields["connectorStart"], x, y, line, true)
	parent["connectorEnd"] = p.connectorEndpoint(frame.Fields["connectorEnd"], x, y, line, false)
	return p.installGeneratedChildren(parent, generatedChild{lineID, line}, generatedChild{plateID, plate}, generatedChild{labelID, label}), nil
}

func (p *sceneProjection) projectGeneratedLayer(ctx context.Context, owner figcodec.Node, slot figcodec.GeneratedSlot, kind, name string) (figcodec.ID, map[string]any, error) {
	id := p.generatedIDs.mint()
	fields := slot.Record()
	node, err := p.document.GeneratedNode(ctx, owner.ID, slot, kind)
	if err != nil {
		return figcodec.ID{}, nil, err
	}
	styleIDs, sources, err := p.applyStyleReferences(ctx, &node, fields)
	if err != nil {
		return figcodec.ID{}, nil, err
	}
	if !node.HasSize {
		node.Width, node.Height = 100, 100
	}
	node.ID, node.Kind, node.Name = id, kind, name
	node.Parent, node.HasParent = owner.ID, true
	layer := make(map[string]any, 32)
	for key, styleID := range styleIDs {
		layer[key] = styleID.String()
	}
	layer["id"], layer["type"], layer["name"] = id.String(), kind, name
	layer["parentId"], layer["childIds"] = owner.ID.String(), []string{}
	layer["width"], layer["height"] = float64(node.Width), float64(node.Height)
	if err := projectPlacement(layer, node); err != nil {
		return figcodec.ID{}, nil, err
	}
	layer["visible"], layer["locked"], layer["opacity"] = node.Visible, node.Locked, float64(node.Opacity)
	layer["cornerRadius"], layer["clipsContent"] = float64(node.Radius), node.ClipsContent
	for i, corner := range sceneCorners {
		if node.CornerRadiiSet[i] {
			layer[corner] = float64(node.CornerRadii[i])
		} else if node.Radius != 0 {
			layer[corner] = float64(node.Radius)
		}
	}
	layer["componentId"], layer["derivedTextGlyphs"] = "", []any{}
	layer["source"] = sourceRecord{FIG: sourceFIG{Layout: defaultSourceLayout, RawNodeFields: emptySourceFields}}

	fillPaints, strokePaints, err := p.generatedPaints(ctx, owner.ID, fields, sources)
	if err != nil {
		return figcodec.ID{}, nil, err
	}
	if err := projectLayout(layer, node, fillPaints, strokePaints); err != nil {
		return figcodec.ID{}, nil, err
	}
	layer["fills"], err = p.projectPaints(fillPaints)
	if err != nil {
		return figcodec.ID{}, nil, err
	}
	projection := projectionFields{strokeCap: generatedString(fields, "strokeCap"), dashPattern: generatedSlice(fields, "dashPattern")}
	layer["strokes"], err = p.projectStrokes(strokePaints, node, float64(node.StrokeWeight), projection)
	if err != nil {
		return figcodec.ID{}, nil, err
	}
	layer["strokeAlign"], layer["strokeWeight"] = node.StrokeAlign, float64(node.StrokeWeight)
	layer["strokeJoin"] = node.StrokeJoin
	if layer["strokeJoin"] == "" {
		layer["strokeJoin"] = "MITER"
	}
	layer["strokeCap"] = projection.strokeCap
	if projection.strokeCap == "" {
		layer["strokeCap"] = "NONE"
	}
	layer["dashPattern"] = projection.dashPattern
	if projection.dashPattern == nil {
		layer["dashPattern"] = []any{}
	}
	layer["effects"] = projectedEffects(fields["effects"])

	// TS importer只采用派生记录中的放置、网络和文字缓存；派生轮廓不是子层来源。
	layer["fillGeometry"], layer["strokeGeometry"] = []map[string]any{}, []map[string]any{}
	if kind == "VECTOR" {
		network, err := p.document.GeneratedNetwork(ctx, slot, node.Width, node.Height)
		if err != nil {
			return figcodec.ID{}, nil, err
		}
		if network != nil {
			if err := p.projectVectorNetwork(ctx, owner.ID, layer, network); err != nil {
				return figcodec.ID{}, nil, err
			}
		} else {
			layer["vectorNetwork"] = map[string]any{"vertices": []any{}, "segments": []any{}, "regions": []any{}}
		}
	}
	if kind == "TEXT" {
		if err := p.projectGeneratedText(ctx, layer, node, fields); err != nil {
			return figcodec.ID{}, nil, err
		}
	}
	return id, layer, nil
}

func (p *sceneProjection) projectGeneratedText(ctx context.Context, layer map[string]any, node figcodec.Node, fields map[string]any) error {
	fontSize := float64(node.FontSize)
	if _, declared := fields["fontSize"]; !declared {
		fontSize = 14
	}
	layer["text"], layer["fontSize"] = node.Text, fontSize
	if node.FontFamily != "" {
		layer["fontFamily"] = node.FontFamily
	}
	derived, _ := fields["derivedTextData"].(map[string]any)
	layer["fontWeight"], layer["italic"] = recordedFontFace(node.FontFamily, node.FontStyle, derived)
	if node.FontStyle != "" {
		layer["fontStyle"] = node.FontStyle
	}
	if node.LineHeight.Unit != "" {
		layer["lineHeight"] = node.LineHeight
		raw, _ := fields["lineHeight"].(map[string]any)
		if ratio, ok := raw["value"].(float32); ok && raw["units"] == "RAW" {
			layer["lineHeight"] = rawLineHeight(ratio)
		}
	}
	if node.LetterSpacing.Unit != "" {
		layer["letterSpacing"] = node.LetterSpacing
	}
	format := node.TextFormat
	layer["textAlignHorizontal"], layer["textAlignVertical"] = format.Horizontal, format.Vertical
	layer["textAutoResize"], layer["textDirection"], layer["textDecoration"] = format.AutoResize, format.Direction, format.Decoration
	if format.Case != "" {
		layer["textCase"] = format.Case
	}
	if format.Truncate {
		layer["textTruncation"] = "ENDING"
	}
	if format.MaxLines != 0 {
		layer["maxLines"] = format.MaxLines
	}
	return p.projectTextMetadata(ctx, layer, node, fields)
}

func (p *sceneProjection) generatedPaints(ctx context.Context, owner figcodec.ID, fields map[string]any, sources stylePaintSources) ([]figcodec.Paint, []figcodec.Paint, error) {
	read := func(name string, source figcodec.ID) ([]figcodec.Paint, error) {
		if source != owner {
			return p.document.Fills(ctx, source)
		}
		payload, _ := fields[name].([]any)
		return p.document.DecodePaintPayload(ctx, payload)
	}
	fills, err := read("fillPaints", sources.fill)
	if err != nil {
		return nil, nil, err
	}
	strokes, err := read("strokePaints", sources.stroke)
	return fills, strokes, err
}

func (p *sceneProjection) applyGeneratedAppearance(ctx context.Context, owner figcodec.Node, layer map[string]any, slot figcodec.GeneratedSlot, includeStroke bool) error {
	fields := slot.Authored
	if fields == nil {
		if includeStroke {
			return nil
		}
		fields = map[string]any{}
	}
	node, err := p.document.GeneratedNode(ctx, owner.ID, slot, "RECTANGLE")
	if err != nil {
		return err
	}
	styleIDs, sources, err := p.applyStyleReferences(ctx, &node, fields)
	if err != nil {
		return err
	}
	for key, id := range styleIDs {
		layer[key] = id.String()
	}
	fills, strokes, err := p.generatedPaints(ctx, owner.ID, fields, sources)
	if err != nil {
		return err
	}
	layer["fills"], err = p.projectPaints(fills)
	if err != nil {
		return err
	}
	if includeStroke {
		layer["fillStyleId"], layer["strokeStyleId"], layer["effectStyleId"] = nil, nil, nil
		projection := projectionFields{strokeCap: generatedString(fields, "strokeCap"), dashPattern: generatedSlice(fields, "dashPattern")}
		layer["strokes"], err = p.projectStrokes(strokes, node, float64(node.StrokeWeight), projection)
		if err != nil {
			return err
		}
		layer["strokeWeight"], layer["strokeAlign"] = float64(node.StrokeWeight), node.StrokeAlign
		if node.StrokeJoin != "" {
			layer["strokeJoin"] = node.StrokeJoin
		}
		if projection.strokeCap != "" {
			layer["strokeCap"] = projection.strokeCap
		}
		if projection.dashPattern != nil {
			layer["dashPattern"] = projection.dashPattern
		}
		layer["cornerRadius"] = float64(node.Radius)
		for i, corner := range sceneCorners {
			if node.CornerRadiiSet[i] {
				layer[corner] = float64(node.CornerRadii[i])
			} else if node.Radius != 0 {
				layer[corner] = float64(node.Radius)
			}
		}
		layer["effects"] = projectedEffects(fields["effects"])
	}
	return nil
}

type generatedChild struct {
	id    figcodec.ID
	layer map[string]any
}

func (p *sceneProjection) installGeneratedChildren(parent map[string]any, generated ...generatedChild) []figcodec.ID {
	ids := make([]figcodec.ID, 0, len(generated))
	children := make([]string, 0, len(generated))
	for _, child := range generated {
		p.nodes[child.id] = child.layer
		ids, children = append(ids, child.id), append(children, child.id.String())
	}
	parent["childIds"] = children
	return ids
}

// 每次加载的页与依赖共用公开 ID 序列；重复加载宿主页时不再生成同一组子层。
func (p *importedPageExpansion) populateGenerated(id figcodec.ID, scope map[figcodec.ID]bool) error {
	if err := p.ctx.Err(); err != nil {
		return err
	}
	scene := p.expansion.scene
	node, ok := scene.document.Node(id)
	if !ok || node.Kind == "INSTANCE" {
		return nil
	}
	if scene.pendingGenerated[id] {
		children, err := scene.projectGeneratedFrame(p.ctx, node, scene.nodes[id])
		if err != nil {
			return fmt.Errorf("图层 %s: %w", id, err)
		}
		if len(scene.nodes)+len(scene.staged) > int(scene.nodeBudget()) {
			return scene.nodeLimitError()
		}
		if scene.stage != nil {
			for _, placed := range append(children, id) {
				if err := scene.stageLayer(placed); err != nil {
					return fmt.Errorf("暂存 FigJam 图层 %s: %w", placed, err)
				}
			}
		}
		delete(scene.pendingGenerated, id)
	}
	for _, child := range node.Children {
		if _, relevant := scope[child]; relevant {
			if err := p.populateGenerated(child, scope); err != nil {
				return err
			}
		}
	}
	return nil
}

type generatedLabelBox struct{ x, y, width, height float64 }

func applyDefaultShapeLabel(layer map[string]any, box generatedLabelBox) {
	layer["x"], layer["y"], layer["width"], layer["height"] = box.x, box.y, box.width, 24
	layer["text"], layer["fontFamily"], layer["fontWeight"], layer["fontSize"] = "", "Inter", 500, 16
	layer["lineHeight"] = figcodec.TextLength{Value: 150, Unit: "PERCENT"}
	layer["letterSpacing"] = figcodec.TextLength{Value: -1.1, Unit: "PERCENT"}
	layer["textAlignHorizontal"], layer["textAlignVertical"] = "CENTER", "TOP"
	layer["strokeAlign"] = "OUTSIDE"
	layer["fills"] = []map[string]any{{
		"type": "SOLID", "color": map[string]float64{"r": 0, "g": 0, "b": 0, "a": 1},
		"opacity": .8, "visible": true, "blendMode": "NORMAL",
	}}
}

func shapeWithTextLabelBox(kind string, width, height float64) generatedLabelBox {
	padding := 16.0
	if min(width, height) < 100 {
		padding = 8
	}
	left, top, right, bottom := shapeWithTextInsets(kind, width, height, padding)
	x, y := generatedInsetWithin(left, right, width), generatedInsetWithin(top, bottom, height)
	return generatedLabelBox{x: x, y: y, width: max(0, width-x-right), height: max(0, height-y-bottom)}
}

func shapeWithTextInsets(kind string, width, height, padding float64) (float64, float64, float64, float64) {
	wide := width >= 300
	switch kind {
	case "ROUNDED_RECTANGLE":
		if wide {
			padding *= 2
		}
		return padding, padding, padding, padding
	case "ELLIPSE", "SUMMING_JUNCTION", "OR":
		label := math.Round(width / math.Sqrt2)
		x := (width - label) / 2
		y := (height - height*math.Sqrt(1-math.Pow(label/width, 2))) / 2
		return x, y, x, y
	case "DIAMOND":
		return width/4 + 4, height/4 + 4, width/4 + 4, height/4 + 4
	case "TRIANGLE_UP", "TRIANGLE_DOWN":
		lean := 4 * height / width
		apex, base := height/2+lean, 8+lean
		if kind == "TRIANGLE_DOWN" {
			apex, base = base, apex
		}
		return width / 4, apex, width / 4, base
	case "PARALLELOGRAM_RIGHT", "PARALLELOGRAM_LEFT":
		inset := 13*width/62 + 6
		return inset, padding, inset, padding
	case "ENG_DATABASE":
		cap := min(24, height*0.25, width*0.25)
		return padding, cap*2 + padding, padding, cap
	case "ENG_QUEUE":
		return 24, padding, 64, padding
	case "ENG_FILE":
		return padding, 64, padding, 64
	case "ENG_FOLDER":
		return padding, 60, padding, padding
	case "TRAPEZOID":
		inset := 16 * width / 121
		return inset, padding, inset, padding
	case "HEXAGON":
		inset := 8 * width / 121
		return inset, padding, inset, padding
	case "PREDEFINED_PROCESS":
		if wide {
			return 48, 24, 48, 24
		}
		return 32, 16, 32, 16
	case "INTERNAL_STORAGE":
		if wide {
			return 40, 40, 24, 24
		}
		return 24, 24, 16, 16
	case "SHIELD":
		return padding, height * 0.075, padding, height * 0.1977
	case "DOCUMENT_SINGLE":
		return padding, padding, padding, 28
	case "DOCUMENT_MULTIPLE":
		return 32, padding, padding, 28
	case "MANUAL_INPUT":
		return padding, 24, padding, padding
	case "CHEVRON":
		return 43, padding, 43, padding
	case "PENTAGON":
		return width * 0.115, height * 0.27403, width * 0.115, height * 0.08454
	case "OCTAGON":
		return width * 0.11466, height * 0.1193, width * 0.11466, height * 0.1193
	case "STAR":
		return width * 0.19531, height * 0.3028, width * 0.19531, height * 0.109
	case "PLUS":
		return padding, height * 5 / 18, padding, height * 5 / 18
	case "ARROW_LEFT":
		return 54, height * 0.25465, padding, height * 0.25465
	case "ARROW_RIGHT":
		return padding, height * 0.25465, 54, height * 0.25465
	case "SPEECH_BUBBLE":
		return padding, padding, padding, padding + min(32, min(width, height)/8)
	default:
		return padding, padding, padding, padding
	}
}

func generatedInsetWithin(before, after, size float64) float64 {
	if before+after <= size {
		return before
	}
	return size * before / (before + after)
}

func connectorControlPoints(value any, originX, originY float64) []map[string]any {
	rows, _ := value.([]any)
	points := make([]map[string]any, 0, len(rows))
	for _, item := range rows {
		row, _ := item.(map[string]any)
		position, _ := row["position"].(map[string]any)
		axis, _ := row["axis"].(map[string]any)
		axisX := finiteNumber(axis["x"])
		direction := "VERTICAL"
		if axisX != 0 {
			direction = "HORIZONTAL"
		}
		points = append(points, map[string]any{
			"position":  map[string]any{"x": finiteNumber(position["x"]) - originX, "y": finiteNumber(position["y"]) - originY},
			"direction": direction,
		})
	}
	return points
}

func connectorCurveHandles(value any, originX, originY float64) any {
	points := connectorControlPoints(value, originX, originY)
	if len(points) < 2 {
		return nil
	}
	return []any{points[0]["position"], points[1]["position"]}
}

func connectorLabelPosition(value any) any {
	record, _ := value.(map[string]any)
	section, _ := record["section"].(string)
	if section != "MIDDLE_TO_START" && section != "MIDDLE_TO_END" {
		return nil
	}
	offset, ok := finiteNumberOK(record["offset"])
	if !ok {
		return nil
	}
	offAxis, _ := record["offAxisOffset"].(string)
	if offAxis != "ABOVE" && offAxis != "BELOW" && offAxis != "NONE" {
		offAxis = "NONE"
	}
	return map[string]any{"section": section, "offset": offset, "offAxis": offAxis}
}

func (p *sceneProjection) connectorEndpoint(value any, originX, originY float64, line map[string]any, start bool) map[string]any {
	record, _ := value.(map[string]any)
	position, _ := record["position"].(map[string]any)
	point := map[string]any{"x": finiteNumber(position["x"]), "y": finiteNumber(position["y"])}
	magnet, _ := record["magnet"].(string)
	if !slices.Contains(connectorMagnets, magnet) {
		magnet = "NONE"
	}
	source, hasSource := componentGUID(record["endpointNodeID"])
	if !hasSource {
		return map[string]any{"nodeId": nil, "magnet": magnet, "position": point}
	}
	if _, found := p.document.Node(source); found {
		return map[string]any{"nodeId": p.projectedID(source), "magnet": magnet, "position": point}
	}
	if drawn, ok := generatedConnectorRouteEnd(originX, originY, line, start); ok {
		point = drawn
	}
	return map[string]any{"nodeId": nil, "magnet": "NONE", "position": point}
}

func generatedConnectorRouteEnd(originX, originY float64, line map[string]any, start bool) (map[string]any, bool) {
	network, _ := line["vectorNetwork"].(map[string]any)
	vertices, _ := network["vertices"].([]figcodec.VectorVertex)
	if len(vertices) == 0 {
		return nil, false
	}
	vertex := vertices[0]
	if !start {
		vertex = vertices[len(vertices)-1]
	}
	return map[string]any{
		"x": originX + layerNumber(line, "x") + vertex.X,
		"y": originY + layerNumber(line, "y") + vertex.Y,
	}, true
}

func connectorCap(value any, fallback string) string {
	cap, _ := value.(string)
	if slices.Contains(connectorCaps, cap) {
		return cap
	}
	return fallback
}

func generatedString(fields map[string]any, key string) string {
	value, _ := fields[key].(string)
	return value
}

func generatedSlice(fields map[string]any, key string) []any {
	value, _ := fields[key].([]any)
	return value
}

func finitePositive(value any) float64 {
	number, ok := finiteNumberOK(value)
	if !ok || number <= 0 {
		return 0
	}
	return number
}

func finiteNumber(value any) float64 {
	number, _ := finiteNumberOK(value)
	return number
}

func finiteNumberOK(value any) (float64, bool) {
	var number float64
	switch value := value.(type) {
	case float32:
		number = float64(value)
	case float64:
		number = value
	case int32:
		number = float64(value)
	case uint32:
		number = float64(value)
	default:
		return 0, false
	}
	return number, !math.IsNaN(number) && !math.IsInf(number, 0)
}

func layerNumber(layer map[string]any, key string) float64 {
	return finiteNumber(layer[key])
}
