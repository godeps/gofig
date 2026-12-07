package canvas

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"

	figcodec "github.com/godeps/gofig/codec"
)

// 属性使用本仓 design/packages/design-jsx/src/export 的约定。
// OpenPencil 上游 05bd7c6b0329ffaca387240ba9a82dbdc26bdf0a，MIT 见 design/LICENSE。

func (e *nativeJSXExport) layout(node, parent figcodec.Node) error {
	out := &e.out
	position, degrees, flip := nativeJSXPlacement(node)
	parentFlex := nativeJSXFlex(parent.Stack.Direction) != ""
	parentGrid := parent.Stack.Direction == "GRID"
	if !parentFlex && !parentGrid || node.LayoutAbsolute {
		if node.LayoutAbsolute {
			out.attr("position", "absolute")
		}
		if position[0] != 0 {
			out.numAttr("x", position[0])
		}
		if position[1] != 0 {
			out.numAttr("y", position[1])
		}
	}
	if degrees != 0 {
		out.write(" rotate={")
		out.number(degrees, 64)
		out.write("}")
	}
	if flip {
		out.boolAttr("flipX", true)
	}

	if err := node.SizingError(); err != nil {
		return err
	}
	// JSX 的固定尺寸已经包含归档宽高比与此图层的最终布局。

	var gridFill [2]bool
	var err error
	if parentGrid {
		gridFill, err = e.gridChildProps(parent.ID, node)
		if err != nil {
			return err
		}
	}
	if node.Stack.Direction == "GRID" {
		if err := e.gridProps(node); err != nil {
			return err
		}
	}

	flex := nativeJSXFlex(node.Stack.Direction)
	var hug [2]bool
	if flex != "" {
		if !nativeJSXFrameLike(node) {
			return errors.New("JSX export cannot represent auto-layout on this layer type.")
		}
		out.attr("flex", flex)
		hug[0], hug[1] = node.Stack.HugAxes()
		if flex == "col" {
			hug[0], hug[1] = hug[1], hug[0]
		}
	} else if node.Stack.Direction == "GRID" {
		_, hug[1] = node.Stack.HugAxes()
	} else if node.Kind == "TEXT" {
		switch node.TextFormat.AutoResize {
		case "WIDTH_AND_HEIGHT":
			hug = [2]bool{true, true}
		case "HEIGHT":
			hug[1] = true
		}
	}

	crossAxis := 1
	if parent.Stack.Direction == "VERTICAL" {
		crossAxis = 0
	}
	for i, field := range [...]string{"w", "h"} {
		switch {
		case gridFill[i]:
			out.attr(field, "fill")
		case parentFlex && !node.LayoutAbsolute && node.LayoutAlign == "STRETCH" && i == crossAxis:
			out.attr(field, "fill")
		case parentFlex && !node.LayoutAbsolute && node.LayoutGrow > 0 && i != crossAxis:
			// 由 grow 保留主轴的占比，尺寸由父容器求出。
		case node.Stack.Direction == "GRID" && i == 1 && hug[1]:
			out.attr(field, "hug")
		case !hug[i]:
			size := [2]float32{node.Width, node.Height}
			out.numAttr(field, size[i])
		}
	}
	if parentFlex && !node.LayoutAbsolute {
		if node.LayoutGrow > 0 {
			out.numAttr("grow", node.LayoutGrow)
		}
		switch node.LayoutAlign {
		case "", "AUTO", "INHERIT", "STRETCH":
		default:
			return errors.New("JSX export cannot represent this child's self-alignment.")
		}
	}
	if flex != "" {
		nativeJSXFlexProps(out, node.Stack)
	}
	if !parentFlex || node.LayoutAbsolute {
		constraints := map[string]string{}
		if value := node.HorizontalConstraint; value != "" && value != "MIN" {
			constraints["horizontal"] = strings.ToLower(value)
		}
		if value := node.VerticalConstraint; value != "" && value != "MIN" {
			constraints["vertical"] = strings.ToLower(value)
		}
		if len(constraints) != 0 {
			out.literalAttr("constraints", constraints)
		}
	}
	for _, limit := range [...]struct {
		name  string
		value *float32
	}{
		{"minW", node.SizeLimits.MinWidth}, {"maxW", node.SizeLimits.MaxWidth},
		{"minH", node.SizeLimits.MinHeight}, {"maxH", node.SizeLimits.MaxHeight},
	} {
		if limit.value != nil {
			out.numAttr(limit.name, *limit.value)
		}
	}
	return out.err
}

func nativeJSXFlex(direction string) string {
	switch direction {
	case "HORIZONTAL":
		return "row"
	case "VERTICAL":
		return "col"
	default:
		return ""
	}
}

func nativeJSXFlexProps(out *nativeJSXWriter, stack figcodec.StackLayout) {
	if stack.Flow == "RTL" || stack.Flow == "LTR" {
		out.attr("dir", strings.ToLower(stack.Flow))
	}
	if stack.Gap != 0 {
		out.numAttr("gap", stack.Gap)
	}
	if stack.Wrap {
		out.boolAttr("wrap", true)
		if stack.CrossGap != 0 && !math.IsNaN(float64(stack.CrossGap)) {
			name := "rowGap"
			if stack.Direction == "VERTICAL" {
				name = "columnGap"
			}
			out.numAttr(name, stack.CrossGap)
		}
	}
	if value := nativeJSXAlignment(stack.Justify); value != "" {
		out.attr("justify", value)
	}
	if value := nativeJSXAlignment(stack.Align); value != "" {
		out.attr("items", value)
	}
	nativeJSXPaddingProps(out, stack.Padding)
}

func nativeJSXPaddingProps(out *nativeJSXWriter, padding [4]float32) {
	top, right, bottom, left := padding[0], padding[1], padding[2], padding[3]
	switch {
	case padding == [4]float32{}:
	case top == right && top == bottom && top == left:
		out.numAttr("p", top)
	case top == bottom && right == left:
		out.numAttr("py", top)
		out.numAttr("px", right)
	default:
		for i, field := range [...]string{"pt", "pr", "pb", "pl"} {
			if padding[i] != 0 {
				out.numAttr(field, padding[i])
			}
		}
	}
}

func nativeJSXAlignment(value string) string {
	switch value {
	case "MAX":
		return "end"
	case "SPACE_BETWEEN", "SPACE_EVENLY":
		return "between"
	case "CENTER", "BASELINE", "STRETCH":
		return strings.ToLower(value)
	default:
		return ""
	}
}

func nativeJSXPlacement(node figcodec.Node) (position [2]float32, degrees float64, flip bool) {
	x, y, degrees, flip := figcodec.ScenePlacement(node.Kind, node.Transform,
		[2]float64{float64(node.Transform[2]), float64(node.Transform[5])},
		[2]float64{float64(node.Width), float64(node.Height)})
	return [2]float32{float32(x), float32(y)}, degrees, flip
}

func (e *nativeJSXExport) appearance(node figcodec.Node, placed *nativeJSXOccurrence) error {
	out := &e.out
	if node.IndependentCorners {
		radii := node.ResolvedCornerRadii()
		for i, name := range [...]string{"roundedTL", "roundedTR", "roundedBR", "roundedBL"} {
			out.numAttr(name, radii[i])
		}
	} else if node.Radius != 0 {
		out.numAttr("rounded", node.Radius)
	}
	if node.CornerSmoothing != 0 {
		out.numAttr("cornerSmoothing", node.CornerSmoothing)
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
	if nativeJSXFrameLike(node) {
		overflow := "visible"
		if node.ClipsContent {
			overflow = "hidden"
		}
		out.attr("overflow", overflow)
	}
	if node.IsMask {
		kind := strings.ToLower(node.MaskType)
		switch kind {
		case "outline":
			kind = "vector"
		case "":
			kind = "alpha"
		}
		out.attr("mask", kind)
	}
	if err := e.paints(node, placed); err != nil {
		return err
	}
	return e.effectProps(node.ID, placed)
}

func (e *nativeJSXExport) textProps(node figcodec.Node, derived map[string]any) error {
	if node.HasFontAxes && len(node.FontAxes) == 0 {
		return errors.New("JSX export found invalid variable font coordinates.")
	}
	out := &e.out
	out.attr("font", node.FontFamily)
	out.numAttr("size", node.FontSize)
	weight, italic := figcodec.RecordedFontFace(node.FontFamily, node.FontStyle, derived)
	if weight == 500 {
		out.attr("weight", "medium")
	} else if weight == 700 {
		out.attr("weight", "bold")
	} else if weight != 400 {
		out.numAttr("weight", float32(weight))
	}
	if italic {
		out.boolAttr("italic", true)
	}
	format := node.TextFormat
	for _, entry := range [...]struct{ name, value, unset string }{
		{"textAlign", format.Horizontal, "LEFT"},
		{"textAlignVertical", format.Vertical, "TOP"},
		{"textCase", format.Case, "ORIGINAL"},
		{"textDecoration", format.Decoration, "NONE"},
		{"dir", format.Direction, "AUTO"},
	} {
		if entry.value != "" && entry.value != entry.unset {
			out.attr(entry.name, strings.ToLower(entry.value))
		}
	}
	for _, entry := range [...]struct {
		name   string
		length figcodec.TextLength
	}{{"lineHeight", node.LineHeight}, {"letterSpacing", node.LetterSpacing}} {
		switch entry.length.Unit {
		case "PIXELS":
			out.numAttr(entry.name, entry.length.Value)
		case "PERCENT":
			out.attr(entry.name, strconv.FormatFloat(float64(entry.length.Value), 'g', -1, 32)+"%")
		}
	}
	switch format.AutoResize {
	case "", "NONE":
		out.attr("textAutoResize", "none")
	case "HEIGHT":
		out.attr("textAutoResize", "height")
	case "WIDTH_AND_HEIGHT":
		out.attr("textAutoResize", "width")
	case "TRUNCATE":
		out.attr("textAutoResize", "truncate")
	default:
		return errors.New("JSX export cannot represent this text sizing mode.")
	}
	if format.MaxLines > 0 && format.Truncate {
		out.numAttr("maxLines", float32(format.MaxLines))
	} else if format.Truncate {
		out.boolAttr("truncate", true)
	}
	if node.ParagraphSpacing != 0 {
		out.numAttr("paragraphSpacing", node.ParagraphSpacing)
	}
	if node.ParagraphIndent != 0 {
		out.numAttr("paragraphIndent", node.ParagraphIndent)
	}
	if node.ListSpacing != 0 {
		out.numAttr("listSpacing", node.ListSpacing)
	}
	if node.HangingList {
		out.boolAttr("hangingList", true)
	}
	if len(node.FontAxes) != 0 {
		out.literalAttr("fontVariations", jsxFontAxes(node.FontAxes))
	}
	appearance := node.TextFormat.Appearance
	if appearance.Style != "" && appearance.Style != "SOLID" {
		out.attr("textDecorationStyle", strings.ToLower(appearance.Style))
	}
	if appearance.Continuous {
		out.boolAttr("textDecorationSkipInk", false)
	}
	if appearance.Thickness.Unit == "PIXELS" {
		out.numAttr("textDecorationThickness", appearance.Thickness.Value)
	}
	if appearance.Offset.Unit == "PIXELS" {
		out.numAttr("textUnderlineOffset", appearance.Offset.Value)
	}
	if appearance.HasColor {
		if c, ok := nativeJSXOpaqueColor(figcodec.Paint{Kind: "SOLID", Visible: true, Opacity: 1, Color: appearance.Color}); ok {
			out.attr("textDecorationColor", c)
		} else {
			out.literalAttr("textDecorationColor", nativeJSXColorValue(appearance.Color))
		}
	}
	if node.DetachedOpticalSize {
		out.attr("fontOpticalSizing", "none")
	}
	if len(node.FontFeatures) > 0 {
		features := make(map[string]bool, len(node.FontFeatures))
		for _, feature := range node.FontFeatures {
			features[strings.ToLower(feature.Tag)] = feature.Enabled
		}
		out.literalAttr("fontFeatures", features)
	}
	return out.err
}

func (e *nativeJSXExport) effectProps(id figcodec.ID, placed *nativeJSXOccurrence) error {
	out := &e.out
	effects, err := e.layerEffects(id, placed)
	if err != nil {
		return err
	}
	if len(effects) == 0 {
		return nil
	}
	out.write(" effects={[")
	for i, effect := range effects {
		switch effect.Kind {
		case "NOISE", "REPEAT", "SYMMETRY", "GRAIN", "GLASS", "CUSTOM":
			// Static JSX has no helper or authoring representation for these
			// archived effects. The source FIG remains available for a faithful copy.
			return fmt.Errorf("JSX cannot recreate the archived %s effect.", effect.Kind)
		}
		if i > 0 {
			out.write(",")
		}
		value := map[string]any{
			"type": effect.Kind, "color": nativeJSXColorValue(effect.Color),
			"offset": map[string]float32{"x": effect.X, "y": effect.Y},
			"radius": effect.Radius, "spread": effect.Spread, "visible": true,
			"showShadowBehindNode": effect.ShowBehind,
		}
		if !nativeJSXNormalBlend(effect.BlendMode) {
			value["blendMode"] = effect.BlendMode
		}
		out.literal(value)
	}
	out.write("]}")
	return out.err
}

// JSX 使用四字节 OpenType 标签；字体文件的显示名称可随语言变化。
func jsxFontAxes(axes []figcodec.FontAxis) map[string]float32 {
	result := make(map[string]float32, len(axes))
	var bytes [4]byte
	for _, axis := range axes {
		binary.BigEndian.PutUint32(bytes[:], axis.Tag)
		result[string(bytes[:])] = axis.Value
	}
	return result
}
