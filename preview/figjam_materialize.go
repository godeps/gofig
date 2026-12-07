package preview

import (
	"cmp"
	"context"
	"errors"
	"maps"

	"github.com/godeps/gofig/codec"
)

// MaterializeGeneratedFrame 从模板的保存字段和现有几何求值构建普通的可编辑框架。
func (v *LayoutView) MaterializeGeneratedFrame(ctx context.Context, owner codec.Node, slots map[uint32]codec.ID) error {
	edit, err := v.generatedFrameEdit(ctx, owner, slots)
	if err != nil {
		return err
	}
	return v.document.MaterializeGeneratedFrame(ctx, owner.ID, edit, slots)
}

// ProjectGeneratedLayers 为直接读取槽创建临时图层记录，保留宿主类型。
func (v *LayoutView) ProjectGeneratedLayers(ctx context.Context, owner codec.Node, slots map[uint32]codec.ID) (*codec.Document, error) {
	edit, err := v.generatedFrameEdit(ctx, owner, slots)
	if err != nil {
		return nil, err
	}
	return v.document.ProjectGeneratedLayers(ctx, owner.ID, edit.Layers, slots)
}

// ProjectGeneratedExportLayers 将连接线端帽和所选 Line 槽投影到同一个临时子树。
func (v *LayoutView) ProjectGeneratedExportLayers(
	ctx context.Context, owner codec.Node, slots map[uint32]codec.ID,
) (*codec.Document, error) {
	if owner.Kind != "CONNECTOR" || slots[0] == (codec.ID{}) {
		return v.ProjectGeneratedLayers(ctx, owner, slots)
	}
	edit, err := v.generatedFrameEdit(ctx, owner, slots)
	if err != nil {
		return nil, err
	}
	line := &edit.Layers[0]
	for _, cap := range edit.Layers[1:] {
		if cap.Slot != nil {
			continue
		}
		// 端帽沿用模板求出的几何和颜料，跟随线的变换、透明度和效果。
		cap.Transform = identityTransform
		cap.Fields = jamSurfaceFields(codec.GeneratedSlot{Authored: cap.Fields})
		if cap.Paths[0].WindingRule == "NONE" {
			delete(cap.Fields, "fillPaints")
			delete(cap.Fields, "styleIdForFill")
		}
		line.ExportCaps = append(line.ExportCaps, cap)
	}
	return v.document.ProjectGeneratedLayers(ctx, owner.ID, edit.Layers, slots)
}

func (v *LayoutView) generatedFrameEdit(ctx context.Context, owner codec.Node, slots map[uint32]codec.ID) (codec.GeneratedFrameEdit, error) {
	frame, err := v.document.GeneratedFrame(ctx, owner.ID)
	if err != nil {
		return codec.GeneratedFrameEdit{}, err
	}
	if frame == nil {
		return codec.GeneratedFrameEdit{}, errors.New("FIG 图层没有 FigJam 生成源数据")
	}
	for slot := range slots {
		if frame.Slots[slot].Authored == nil {
			return codec.GeneratedFrameEdit{}, errors.New("FIG 生成图层缺少对应的源槽")
		}
	}
	var edit codec.GeneratedFrameEdit
	switch owner.Kind {
	case "CONNECTOR":
		edit.Layers, err = v.materializeJamConnector(ctx, owner, frame)
	case "STICKY":
		edit, err = v.materializeJamSticky(ctx, owner, frame)
	case "SHAPE_WITH_TEXT":
		edit, err = v.materializeJamShape(ctx, owner, frame)
	}
	return edit, err
}

func jamSurfaceFields(slot codec.GeneratedSlot) map[string]any {
	fields := make(map[string]any)
	for _, key := range [...]string{
		"fillPaints", "strokePaints", "styleIdForFill", "styleIdForStrokeFill", "strokeWeight",
		"strokeAlign", "strokeCap", "strokeJoin", "dashPattern", "cornerRadius", "cornerSmoothing",
		"rectangleCornerRadiiIndependent", "rectangleTopLeftCornerRadius", "rectangleTopRightCornerRadius",
		"rectangleBottomLeftCornerRadius", "rectangleBottomRightCornerRadius",
	} {
		if value, ok := slot.Authored[key]; ok {
			fields[key] = value
		}
	}
	return fields
}

func (v *LayoutView) materializeJamSticky(ctx context.Context, owner codec.Node, frame *codec.GeneratedFrame) (codec.GeneratedFrameEdit, error) {
	scale := float32(1)
	if size, ok := frame.Slots[2].Authored["fontSize"].(float32); ok && size > 0 {
		scale = size / 12
	}
	pad := 20 * scale
	edit := codec.GeneratedFrameEdit{
		Surface: jamSurfaceFields(frame.Slots[0]),
		Layout: codec.LayerLayout{
			Stack: &codec.StackLayout{
				Direction: "VERTICAL", PrimarySize: "RESIZE_TO_FIT_WITH_IMPLICIT_SIZE", CounterSize: "FIXED",
				Justify: "SPACE_BETWEEN", Align: "MIN", Gap: 16 * scale, Padding: [4]float32{pad, pad, pad, pad},
			},
			Limits: codec.SizeLimits{MinHeight: new(240 * scale)},
		},
	}
	for i, name := range [...]string{"Text", "Author"} {
		slot := frame.Slots[uint32(i+1)]
		layer, err := v.materializeJamText(ctx, owner, slot, name, codec.Bounds{X: pad, Y: pad, Width: max(0, owner.Width-2*pad)})
		if err != nil {
			return edit, err
		}
		if i == 1 {
			if _, saved := slot.Record()["transform"]; !saved {
				layer.Transform[5] = max(pad, owner.Height-pad-layer.Bounds.Height)
			}
			if slot.Authored == nil || frame.Fields["hideAuthor"] == true {
				layer.Fields["visible"] = false
			}
		}
		layer.Slot = new(uint32(i + 1))
		edit.Layers = append(edit.Layers, layer)
	}
	return edit, nil
}

func (v *LayoutView) materializeJamShape(ctx context.Context, owner codec.Node, frame *codec.GeneratedFrame) (codec.GeneratedFrameEdit, error) {
	kind, _ := frame.Fields["shapeWithTextType"].(string)
	box := jamLabelBox(kind, owner.Width, owner.Height)
	surface := frame.Slots[0]
	edit := codec.GeneratedFrameEdit{
		Surface: jamSurfaceFields(surface),
		Layout: codec.LayerLayout{Stack: &codec.StackLayout{
			Direction: "VERTICAL", PrimarySize: "FIXED", CounterSize: "FIXED", Justify: "CENTER", Align: "CENTER",
			Padding: [4]float32{box.Y, max(0, owner.Width-box.X-box.Width), max(0, owner.Height-box.Y-box.Height), box.X},
		}},
	}
	if effects, ok := surface.Authored["effects"].([]any); ok && len(effects) > 0 {
		edit.Surface["effects"] = effects
	}
	labelSlot := frame.Slots[1]
	label, err := v.materializeJamText(ctx, owner, labelSlot, "Text", box)
	if err != nil {
		return edit, err
	}
	if _, saved := labelSlot.Record()["transform"]; !saved {
		label.Transform[5] += (box.Height - label.Bounds.Height) / 2
	}
	label.Slot = new(uint32(1))
	edit.Layers = append(edit.Layers, label)
	if kind == "ROUNDED_RECTANGLE" {
		edit.Surface["cornerRadius"] = .4 * min(owner.Width, owner.Height)
	}
	if kind == "" || kind == "SQUARE" || kind == "ROUNDED_RECTANGLE" {
		return edit, nil
	}

	// 非矩形模板的轮廓无法由 FRAME 的背景绘制。使用同尺寸的绝对定位矢量保留形状。
	radius, _ := edit.Surface["cornerRadius"].(float32)
	outline, details, err := jamShape(kind, owner.Width, owner.Height, radius)
	if err != nil {
		return edit, err
	}
	background := jamGeneratedLayer(owner, edit.Surface, "VECTOR", "Shape background")
	background.Transform = [6]float32{1, 0, 0, 0, 1, 0}
	background.Fields["stackPositioning"] = "ABSOLUTE"
	delete(background.Fields, "cornerRadius") // 半径已经写入曲线路径。
	background.Paths = []codec.GeometryPath{{Commands: outline, WindingRule: "NONZERO"}}
	if size, _ := surface.Derived["size"].(map[string]any); size["x"] == owner.Width && size["y"] == owner.Height {
		saved, err := v.document.GeneratedGeometry(ctx, surface, false)
		if err != nil {
			return edit, err
		}
		if len(saved) == 1 && saved[0].Style == 0 {
			background.Paths = saved
		}
		stroke, err := v.document.GeneratedGeometry(ctx, surface, true)
		if err != nil {
			return edit, err
		}
		if len(stroke) != 0 {
			background.StrokeOutlines = surface.Derived["strokeGeometry"]
			details = nil
		}
	}
	edit.Surface = nil
	edit.Layers = []codec.GeneratedLayer{background}
	strokeWeight, _ := background.Fields["strokeWeight"].(float32)
	strokePaints, _ := background.Fields["strokePaints"].([]any)
	if len(details) > 0 && strokeWeight > 0 && (len(strokePaints) > 0 || background.Fields["styleIdForStrokeFill"] != nil) {
		detail := background
		detail.Name, detail.Fields = "Shape details", maps.Clone(background.Fields)
		for _, key := range [...]string{"fillPaints", "styleIdForFill", "effects"} {
			delete(detail.Fields, key)
		}
		detail.Fields["strokeAlign"] = "CENTER"
		detail.Paths = []codec.GeometryPath{{Commands: details, WindingRule: "NONE"}}
		edit.Layers = append(edit.Layers, detail)
	}
	edit.Layers = append(edit.Layers, label)
	return edit, nil
}

func (v *LayoutView) materializeJamText(ctx context.Context, owner codec.Node, slot codec.GeneratedSlot, name string, box codec.Bounds) (codec.GeneratedLayer, error) {
	node, err := v.document.GeneratedNode(ctx, owner.ID, slot, "TEXT")
	if err != nil {
		return codec.GeneratedLayer{}, err
	}
	fields := slot.Record()
	if slot.Authored == nil {
		defaults := defaultJamTextFields(name, owner.Kind)
		maps.Copy(defaults, fields)
		fields = defaults
	}
	if fields["stackChildAlignSelf"] == nil {
		fields["stackChildAlignSelf"] = "STRETCH"
	}
	if fields["textAutoResize"] == nil {
		fields["textAutoResize"] = "HEIGHT"
	}
	if !node.HasSize {
		node.Width, node.Height = box.Width, 24
		if node.Text != "" {
			node.TextFormat.AutoResize = fields["textAutoResize"].(string)
			node, err = v.measureJamLabel(ctx, node, slot)
			if err != nil {
				return codec.GeneratedLayer{}, err
			}
		} else if name == "Author" {
			node.Height = cmp.Or(node.LineHeight.Pixels(node.FontSize), 16)
		}
	}
	if _, saved := fields["transform"]; !saved {
		node.Transform[2], node.Transform[5] = box.X, box.Y
	}
	return jamGeneratedLayer(node, fields, "TEXT", name), nil
}

func defaultJamTextFields(name, ownerKind string) map[string]any {
	alignment := "LEFT"
	tracking, opacity, size := float32(-1.1), float32(.8), float32(16)
	lineHeight := map[string]any{"units": "RAW", "value": float32(1.5)}
	switch {
	case ownerKind == "CONNECTOR":
		alignment, tracking, opacity = "CENTER", 0, 1
		lineHeight = map[string]any{"units": "PIXELS", "value": float32(24)}
	case ownerKind == "SHAPE_WITH_TEXT":
		alignment = "CENTER"
	case name == "Author":
		opacity, size = 128.0/255, 12
		lineHeight = map[string]any{"units": "PIXELS", "value": float32(16)}
	}
	return map[string]any{
		"textData": map[string]any{"characters": ""},
		"fontName": map[string]any{"family": "Inter", "style": "Medium", "postscript": "Inter-Medium"},
		"fontSize": size, "lineHeight": lineHeight, "letterSpacing": map[string]any{"units": "PERCENT", "value": tracking},
		"textAlignHorizontal": alignment, "textAlignVertical": "TOP", "fontVariantCommonLigatures": true, "fontVariantContextualLigatures": true,
		"fillPaints": []any{map[string]any{"type": "SOLID", "color": map[string]any{
			"r": float32(0), "g": float32(0), "b": float32(0), "a": float32(1),
		}, "opacity": opacity, "visible": true, "blendMode": "NORMAL"}},
	}
}

func (v *LayoutView) measureJamLabel(ctx context.Context, node codec.Node, slot codec.GeneratedSlot) (codec.Node, error) {
	styleRef, _ := slot.Authored["styleIdForText"].(map[string]any)
	if styleRef != nil {
		style, err := v.styles.OccurrenceTextStyle(ctx, styleRef)
		if err != nil {
			return node, err
		}
		node = style.ApplyText(node)
	}
	source, _ := slot.Authored["textData"].(map[string]any)
	derived, _ := slot.Derived["derivedTextData"].(map[string]any)
	if codec.LiveList(source, derived) {
		return v.MeasureOccurrenceInlineText(ctx, node, source)
	}
	if !codec.HasTextRuns(source) {
		return MeasureTextSize(ctx, v.renderer, node)
	}
	ranges, styles, err := v.styles.NativeTextRuns(ctx, node, source, derived, nil)
	if err != nil {
		return node, err
	}
	if err := validateLiveTextRuns(node.ID, ranges, styles); err != nil {
		return node, err
	}
	return measureTextDraw(ctx, v.renderer, node, styledTextDraw(node, ranges, styles, nil, 1))
}

func jamGeneratedLayer(node codec.Node, fields map[string]any, kind, name string) codec.GeneratedLayer {
	return codec.GeneratedLayer{
		Kind: kind, Name: name, Fields: fields,
		Bounds: codec.Bounds{Width: node.Width, Height: node.Height}, Transform: node.Transform,
	}
}

func (v *LayoutView) materializeJamConnector(ctx context.Context, owner codec.Node, frame *codec.GeneratedFrame) ([]codec.GeneratedLayer, error) {
	p, err := v.jamConnectorParts(ctx, owner, frame, true)
	if err != nil {
		return nil, err
	}
	start, end := jamConnectorCaps(frame)
	// 实线的圆端点已由同一个描边绘制，无须再创建一个相同颜色的圆。
	if p.stroke.Cap == "ROUND" && len(p.stroke.Dashes) == 0 {
		if start == "ROUND" {
			start = "NONE"
		}
		if end == "ROUND" {
			end = "NONE"
		}
	}
	linePath, heads := jamNetworkPaths(p.line, p.segments, start, end)
	line := jamGeneratedLayer(p.line, frame.Slots[0].Record(), "VECTOR", "Line")
	line.Slot = new(uint32(0))
	if line.Fields["strokeAlign"] == nil {
		line.Fields["strokeAlign"] = "CENTER"
	}
	delete(line.Fields, "cornerRadius") // 圆角已编码在中心线中。
	line.Paths = []codec.GeometryPath{{Commands: linePath, WindingRule: "NONE"}}
	if !p.useNetwork {
		line.StrokeOutlines = frame.Slots[0].Derived["strokeGeometry"]
	}
	var caps []codec.GeneratedLayer
	for _, head := range heads {
		switch {
		case head.stroke && len(p.stroke.Dashes) == 0:
			line.Paths = append(line.Paths, codec.GeometryPath{Commands: head.path, WindingRule: "NONE"})
		default:
			fields := maps.Clone(line.Fields)
			delete(fields, "dashPattern")
			delete(fields, "vectorData")
			rule := "NONE"
			if head.stroke {
				fields["strokeCap"] = "ROUND"
			} else {
				rule = "NONZERO"
				if paints, found := fields["strokePaints"]; found {
					fields["fillPaints"] = paints
				}
				if style, found := fields["styleIdForStrokeFill"]; found {
					fields["styleIdForFill"] = style
				}
				delete(fields, "strokePaints")
				delete(fields, "styleIdForStrokeFill")
			}
			if p.useNetwork {
				cap := jamGeneratedLayer(p.line, fields, "VECTOR", "Arrowhead")
				cap.Paths = []codec.GeometryPath{{Commands: head.path, WindingRule: rule}}
				caps = append(caps, cap)
			}
		}
	}
	plate := jamGeneratedLayer(p.plate, frame.Slots[2].Record(), "RECTANGLE", "Label background")
	plate.Slot = new(uint32(2))
	plate.Transform = p.plateTransform
	plate.Fields["visible"] = p.plate.Visible && p.label.Text != ""
	if frame.Slots[2].Authored == nil {
		plate.Fields["cornerRadius"] = float32(3)
	}
	labelFields := frame.Slots[1].Record()
	if frame.Slots[1].Authored == nil {
		defaults := defaultJamTextFields("Label", owner.Kind)
		maps.Copy(defaults, labelFields)
		labelFields = defaults
	}
	if labelFields["textAutoResize"] == nil {
		labelFields["textAutoResize"] = "WIDTH_AND_HEIGHT"
	}
	label := jamGeneratedLayer(p.label, labelFields, "TEXT", "Label")
	label.Slot = new(uint32(1))
	label.Transform = multiply(plate.Transform, p.label.Transform)
	// 退化的连接线也有位置；保留一条零长线段供普通矢量编辑。
	if len(linePath) == 0 {
		var point jamPath
		point.move(0, 0)
		point.line(0, 0)
		line.Paths[0].Commands = point
	}
	return append(append([]codec.GeneratedLayer{line}, caps...), plate, label), nil
}
