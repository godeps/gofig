package codec

import (
	"errors"
	"math"
	"slices"
)

// LayerVisual 保存新图层的原生外观属性。
type LayerVisual struct {
	Visible                   *bool
	Locked, FlipX, FlipY      bool
	Rotation, CornerSmoothing float32
	IndependentCorners        *[4]float32
	Mask, Blend               string
	HorizontalConstraint      string
	VerticalConstraint        string
	PointCount                *uint32
	StarInnerRadius           *float32
	Arc                       *EllipseArc
	Fills, Strokes            []LayerPaint
	Stroke                    *LayerStroke
	Effects                   []LayerEffect
}

// LayerPaint 是新图层的颜料及可选的嵌入式图片。
type LayerPaint struct {
	Paint
	ImageData []byte
}

// LayerStroke 保存 FIG 中同一图层共享的描边几何。
type LayerStroke struct {
	Weight           float32
	Align, Cap, Join string
	Dashes           []float32
	SideWeights      *[4]float32
}

// LayerLayout 描述新容器的自动布局和图层在父容器内的定位。
type LayerLayout struct {
	Stack    *StackLayout
	Grid     *GridLayout
	GridCell *GridCell
	Limits   SizeLimits
	Grow     float32
	Align    string
	Absolute bool
}

// LayerTypography 保存新文字图层的整层排版和间距。
type LayerTypography struct {
	Format                    TextFormat
	LineHeight, LetterSpacing TextLength
	ParagraphSpacing, Indent  *float32
	ListSpacing               *float32
	Features                  []FontFeature
	DetachedOpticalSize       bool
	HangingList               bool
	Variations                map[string]float32
	TextDecorationDetails
}

func createdTransform(spec LayerSpec) [6]float32 {
	x, y := float64(spec.Bounds.X), float64(spec.Bounds.Y)
	cx, cy := float64(spec.Bounds.Width)/2, float64(spec.Bounds.Height)/2
	fx, fy := 1.0, 1.0
	if spec.Visual.FlipX {
		fx = -1
	}
	if spec.Visual.FlipY {
		fy = -1
	}
	sin, cos := math.Sincos(float64(spec.Visual.Rotation) * math.Pi / 180)
	rx, ry := cx, cy
	if spec.Kind == "LINE" {
		rx, ry = 0, 0
	}
	return [6]float32{
		float32(fx * cos), float32(-fx * sin), float32(x + (1-fx)*cx + fx*(rx-cos*rx+sin*ry)),
		float32(fy * sin), float32(fy * cos), float32(y + (1-fy)*cy + fy*(ry-sin*rx-cos*ry)),
	}
}

func createdVisual(spec LayerSpec, fields map[string]any) error {
	visual := spec.Visual
	if !finite(visual.Rotation) || !unitInterval(visual.CornerSmoothing) {
		return errors.New("新图层的旋转或圆角平滑度无效")
	}
	if visual.Locked {
		fields["locked"] = true
	}
	if visual.Mask != "" {
		fields["mask"], fields["maskType"] = true, visual.Mask
	}
	for key, value := range map[string]string{
		"blendMode": visual.Blend, "horizontalConstraint": visual.HorizontalConstraint, "verticalConstraint": visual.VerticalConstraint,
	} {
		if value != "" {
			fields[key] = value
		}
	}
	if visual.CornerSmoothing != 0 {
		fields["cornerSmoothing"] = visual.CornerSmoothing
	}
	if visual.IndependentCorners != nil {
		if !(Node{Kind: spec.Kind}).SupportsRectCorners() {
			return errors.New("该图层类型不支持独立圆角")
		}
		fields["rectangleCornerRadiiIndependent"] = true
		for i, radius := range visual.IndependentCorners {
			if !strokeLength(radius) {
				return errors.New("新图层的独立圆角无效")
			}
			fields[cornerRadiusFields[i]] = radius
		}
	}
	if visual.PointCount != nil {
		if spec.Kind != "STAR" && spec.Kind != "REGULAR_POLYGON" || *visual.PointCount < 3 || *visual.PointCount > 60 {
			return errors.New("多边形点数须为 3 至 60 的整数")
		}
		fields["count"] = *visual.PointCount
	}
	if visual.StarInnerRadius != nil {
		if spec.Kind != "STAR" || !unitInterval(*visual.StarInnerRadius) {
			return errors.New("星形内半径须在 0 至 1 之间")
		}
		fields["starInnerScale"] = *visual.StarInnerRadius
	}
	if arc := visual.Arc; arc != nil {
		if spec.Kind != "ELLIPSE" || !finite(arc.Start) || !finite(arc.End) || !unitInterval(arc.Inner) {
			return errors.New("椭圆弧的角度或内半径无效")
		}
		fields["arcData"] = map[string]any{"startingAngle": arc.Start, "endingAngle": arc.End, "innerRadius": arc.Inner}
	}
	if err := createdEffects(visual.Effects, fields); err != nil {
		return err
	}
	return createdStroke(spec.Kind, visual.Stroke, fields)
}

func unitInterval(value float32) bool { return finite(value) && value >= 0 && value <= 1 }

func createdStroke(kind string, stroke *LayerStroke, fields map[string]any) error {
	if stroke == nil {
		return nil
	}
	if !strokeLength(stroke.Weight) {
		return errors.New("新图层描边宽度无效")
	}
	fields["strokeWeight"] = stroke.Weight
	for key, value := range map[string]string{"strokeAlign": stroke.Align, "strokeCap": stroke.Cap, "strokeJoin": stroke.Join} {
		if value != "" {
			fields[key] = value
		}
	}
	if len(stroke.Dashes) != 0 {
		if _, err := normalizeDashPattern(stroke.Dashes); err != nil {
			return err
		}
		values := make([]any, len(stroke.Dashes))
		for i, interval := range stroke.Dashes {
			values[i] = interval
		}
		fields["dashPattern"] = values
	}
	if stroke.SideWeights != nil {
		if !(Node{Kind: kind}).SupportsRectCorners() {
			return errors.New("该图层类型不支持独立边框宽度")
		}
		fields["borderStrokeWeightsIndependent"] = true
		for i, weight := range stroke.SideWeights {
			if !strokeLength(weight) {
				return errors.New("新图层的独立边框宽度无效")
			}
			fields[strokeSideFields[i]] = weight
		}
	}
	return nil
}

func createdLayout(layout LayerLayout, fields map[string]any) error {
	if stack := layout.Stack; stack != nil {
		encoded := *stack
		// FIG 用子项的 stackChildAlignSelf 保存继承的 stretch。
		if encoded.Align == "STRETCH" {
			encoded.Align = "MIN"
		}
		values, err := stackLayoutValues(encoded)
		if err != nil {
			return err
		}
		for name, value := range values {
			fields[name] = value
		}
		if stack.AlignContent == "SPACE_BETWEEN" {
			fields["stackCounterAlignContent"] = stack.AlignContent
		}
		if stack.Wrap {
			if !strokeLength(stack.CrossGap) {
				return errors.New("新图层换行间距无效")
			}
			fields["stackWrap"], fields["stackCounterSpacing"] = "WRAP", stack.CrossGap
		}
		if err := createdDirection(fields, "layoutDirection", stack.Flow); err != nil {
			return err
		}
	}
	if !strokeLength(layout.Grow) {
		return errors.New("新图层布局增长系数无效")
	}
	if layout.Grow != 0 {
		fields["stackChildPrimaryGrow"] = layout.Grow
	}
	if layout.Align != "" {
		fields["stackChildAlignSelf"] = layout.Align
	}
	if layout.Absolute {
		fields["stackPositioning"] = "ABSOLUTE"
	}
	limits := layout.Limits
	if err := patchSizeLimit(fields, "minSize", &limits.MinWidth, &limits.MinHeight, nil, nil, 0); err != nil {
		return err
	}
	return patchSizeLimit(fields, "maxSize", &limits.MaxWidth, &limits.MaxHeight, nil, nil, float32(math.Inf(1)))
}

func createdDirection(fields map[string]any, key, direction string) error {
	switch direction {
	case "", "AUTO":
		return nil
	case "LTR", "RTL":
		entries, _ := fields["pluginData"].([]any)
		fields["pluginData"] = append(entries, map[string]any{"pluginID": "open-pencil", "key": key, "value": direction})
		return nil
	default:
		return errors.New("新图层的流向无效")
	}
}

func createdText(spec LayerSpec, fields map[string]any) error {
	typography := spec.Typography
	format := typography.Format
	fields["textData"] = map[string]any{"characters": spec.Text}
	fields["fontSize"] = spec.FontSize
	fields["fontName"] = map[string]any{"family": spec.FontFamily, "style": spec.FontStyle, "postscript": ""}
	if format.AutoResize == "" {
		format.AutoResize = spec.TextAutoResize
	}
	for key, value := range map[string]string{
		"textAutoResize": format.AutoResize, "textAlignHorizontal": format.Horizontal, "textAlignVertical": format.Vertical,
		"textDecoration": format.Decoration, "textCase": format.Case,
	} {
		if value != "" {
			fields[key] = value
		}
	}
	if format.MaxLines < 0 {
		return errors.New("新文字图层的行数上限无效")
	}
	if format.MaxLines != 0 {
		fields["maxLines"] = format.MaxLines
	}
	if format.Truncate {
		fields["textTruncation"] = "ENDING"
	}
	for key, length := range map[string]TextLength{"lineHeight": typography.LineHeight, "letterSpacing": typography.LetterSpacing} {
		if length.Unit == "" {
			continue
		}
		if !finite(length.Value) || key == "lineHeight" && length.Value <= 0 ||
			!slices.Contains([]string{"PIXELS", "PERCENT"}, length.Unit) {
			return errors.New("新文字图层的行高或字距无效")
		}
		// FIG 的 100% 行高代表自动。RAW 系数保留明确的 100%。
		if key == "lineHeight" && length.Unit == "PERCENT" && length.Value == 100 {
			length = TextLength{Value: 1, Unit: "RAW"}
		}
		fields[key] = map[string]any{"value": length.Value, "units": length.Unit}
	}
	for key, value := range map[string]*float32{
		"paragraphSpacing": typography.ParagraphSpacing, "paragraphIndent": typography.Indent, "listSpacing": typography.ListSpacing,
	} {
		if value != nil {
			if !finite(*value) {
				return errors.New("新文字图层的段落间距无效")
			}
			fields[key] = *value
		}
	}
	if typography.DetachedOpticalSize {
		fields["detachOpticalSizeFromFontSize"] = true
	}
	if typography.HangingList {
		fields["hangingList"] = true
	}
	if err := createdFontVariations(typography.Variations, fields); err != nil {
		return err
	}
	if err := createdFontFeatures(typography.Features, fields); err != nil {
		return err
	}
	return createdDirection(fields, "textDirection", format.Direction)
}

func createdFontFeatures(features []FontFeature, fields map[string]any) error {
	remaining := make(map[string]bool, len(features))
	for _, feature := range features {
		if _, exists := remaining[feature.Tag]; exists {
			return errors.New("新文字图层含有重复的 OpenType 特性")
		}
		remaining[feature.Tag] = feature.Enabled
	}
	for _, option := range fontBooleans {
		if enabled, exists := remaining[option.tag]; exists {
			fields[option.field] = enabled
			delete(remaining, option.tag)
		}
	}
	for _, option := range fontChoices {
		var selected []string
		for _, tag := range fontFeatureTags(option.field) {
			enabled, exists := remaining[tag]
			if exists && enabled && !slices.Contains(selected, tag) {
				selected = append(selected, tag)
			}
			delete(remaining, tag)
		}
		if len(selected) == 0 {
			continue
		}
		matched := false
		for value, tags := range option.tags {
			if len(tags) == len(selected) && !slices.ContainsFunc(tags, func(tag string) bool { return !slices.Contains(selected, tag) }) {
				fields[option.field], matched = value, true
				break
			}
		}
		if !matched {
			return errors.New("新文字图层的 OpenType 选项不能同时启用")
		}
	}
	if len(remaining) != 0 {
		return errors.New("新文字图层包含当前 FIG 不能保存的 OpenType 特性")
	}
	return nil
}
