package prepare

import (
	"context"
	"encoding/json/jsontext"
	"fmt"
	"math"
	"strings"

	figcodec "github.com/godeps/gofig/codec"
)

func validateTextProjection(value any, allowStyles bool) error {
	data, _ := value.(map[string]any)
	for key, value := range data {
		switch key {
		case "characters", "lines":
		case "characterStyleIDs", "styleOverrideTable":
			if items, _ := value.([]any); len(items) != 0 && !allowStyles {
				return fmt.Errorf("%w: 文字样式范围 %q", ErrUnsupported, key)
			}
		default:
			return fmt.Errorf("%w: 文字字段 %q", ErrUnsupported, key)
		}
	}
	return nil
}

func (p *sceneProjection) projectTextMetadata(ctx context.Context, layer map[string]any, node figcodec.Node, fields map[string]any) error {
	// 转成矢量轮廓的文字仍保留原排版字段，画布只绘制保存的路径。
	drawsText := node.Kind == "TEXT" || node.Kind == "TEXT_PATH"
	if trim, ok := fields["leadingTrim"].(string); ok {
		layer["leadingTrim"] = trim
		if trim != "NONE" && drawsText && p.nativeBlock == "" {
			p.nativeBlock = "文字垂直留白裁剪"
		}
	}
	if fields["detachOpticalSizeFromFontSize"] == true {
		layer["opticalSizeFromFontSize"] = false
	}
	axes, _ := fields["fontVariations"].([]any)
	if len(axes) != 0 {
		layer["fontVariations"] = textFontVariations(axes)
	}
	if drawsText && node.Text != "" && p.nativeBlock == "" && (len(axes) != 0 || fields["detachOpticalSizeFromFontSize"] == true) {
		if len(axes) != 0 && !figcodec.KnownSavedFontAxes(axes) && (p.checkDrawing == nil || len(node.FontAxes) == 0) {
			p.nativeBlock = "文字的可变字体轴"
		} else if node.Kind == "TEXT" {
			// Curved text validates its rotated outlines and original path box in projectTextPath.
			outlines, err := p.document.SavedTextOutlines(ctx, node.ID)
			if err != nil {
				return err
			}
			if len(outlines) == 0 {
				if p.checkDrawing != nil && (len(node.FontAxes) > 0 || node.NamedOpticalFace() != "") {
					// The current family, named instance and every glyph must resolve in
					// the installed renderer. A font name alone cannot certify the layer.
					if err := p.checkDrawing(ctx, node.ID); err != nil {
						return fmt.Errorf("%w: 验证原始文字 %s 的具名字体: %w", ErrUnsupported, node.ID, err)
					}
				} else {
					p.nativeBlock = "独立光学字号或可变字体轴缺少可用于当前内容的原始字形"
				}
			}
		}
	}
	if len(node.FontFeatures) != 0 {
		layer["fontFeatures"] = node.FontFeatures
	}
	for _, key := range []string{"paragraphSpacing", "paragraphIndent", "listSpacing"} {
		if value, ok := fields[key].(float32); ok {
			layer[key] = value
		}
	}
	data, _ := fields["textData"].(map[string]any)
	unsupportedTruncate := node.TextFormat.Truncate && strings.Contains(node.Text, "\n") && !node.HasHangingList(data)
	if drawsText && p.nativeBlock == "" && (node.ParagraphIndent != 0 || node.ParagraphSpacing != 0) &&
		(node.ParagraphIndent < 0 || node.ParagraphSpacing < 0 || unsupportedTruncate) {
		p.nativeBlock = "文字段落中的负间距或多段截断"
	}
	if fields["hangingList"] == true {
		layer["hangingList"] = true
	}
	derived, _ := fields["derivedTextData"].(map[string]any)
	styleTable := textStyleTable(data)
	runs, err := p.projectTextRuns(ctx, node, fields, data, derived, styleTable)
	if err != nil {
		return err
	}
	if len(runs) != 0 {
		layer["styleRuns"] = runs
	}
	lines, _ := data["lines"].([]any)
	if styles := textParagraphs(lines, styleTable); len(styles) != 0 {
		layer["textParagraphs"] = styles
		if drawsText && p.nativeBlock == "" {
			var err error
			if figcodec.LiveList(data, derived) {
				_, err = figcodec.LiveParagraphs(node, data)
			} else {
				err = p.document.CheckArchivedListDrawing(ctx, node, data, derived)
			}
			if err != nil {
				p.nativeBlock = err.Error()
			}
		}
	}
	applySavedFirstLineHeight(layer, derived)
	if size, ok := derived["layoutSize"].(map[string]any); ok {
		layer["derivedLayout"] = map[string]any{"width": size["x"], "height": size["y"]}
	}
	if height, ok := savedTextHeight(derived); ok {
		layer["derivedTextHeight"] = height
	}
	if glyphs := p.savedTextGlyphs(node.Text, data, derived); len(glyphs) != 0 {
		layer["derivedTextGlyphs"] = glyphs
	}
	return nil
}

func textHyperlink(value any) map[string]string {
	link, _ := value.(map[string]any)
	if url, ok := link["url"].(string); ok && url != "" {
		return map[string]string{"type": "URL", "value": url}
	}
	if id, ok := componentGUID(link["guid"]); ok {
		return map[string]string{"type": "NODE", "value": id.String()}
	}
	return nil
}

func textFontVariations(value any) []map[string]any {
	variations, _ := value.([]any)
	result := make([]map[string]any, 0, len(variations))
	for _, item := range variations {
		entry, _ := item.(map[string]any)
		value, ok := entry["value"].(float32)
		if !ok {
			continue
		}
		axis, _ := entry["axisName"].(string)
		if tag, ok := entry["axisTag"].(uint32); ok {
			axis = string([]rune{rune(tag >> 24), rune(tag >> 16 & 255), rune(tag >> 8 & 255), rune(tag & 255)})
		}
		if axis != "" {
			result = append(result, map[string]any{"axis": axis, "value": value})
		}
	}
	return result
}

func textParagraphs(lines []any, overrides map[uint32]map[string]any) []map[string]any {
	styles := make([]map[string]any, 0, len(lines))
	lastStyled := 0
	for i, item := range lines {
		line, _ := item.(map[string]any)
		indentation, _ := line["indentationLevel"].(int32)
		kind := "NONE"
		switch line["lineType"] {
		case "ORDERED_LIST":
			kind = "ORDERED"
		case "UNORDERED_LIST":
			kind = "UNORDERED"
		}
		if kind != "NONE" {
			indentation = min(max(indentation, 1), 5)
		}
		style := map[string]any{"listType": kind, "indentation": indentation}
		if styleID, ok := line["styleId"].(int32); ok && styleID > 0 {
			for _, field := range []string{"paragraphSpacing", "paragraphIndent", "listSpacing"} {
				if value, found := overrides[uint32(styleID)][field]; found {
					style[field] = value
				}
			}
		}
		if kind != "NONE" || indentation != 0 || len(style) > 2 {
			lastStyled = i + 1
		}
		styles = append(styles, style)
	}
	return styles[:lastStyled]
}

// Figma keeps the declared line height and the first line it actually placed. A shorter
// first line gives the effective layer height unless an individual range sets that line.
// A nested placement can replace the cache, so retain the declaration in staged templates.
type savedLineHeight struct {
	Unit     string  `json:"unit"`
	Value    float64 `json:"value"`
	Declared float64 `json:"-"`
}

func clearPreparedTextMetrics(layer map[string]any) {
	if height, ok := layer["lineHeight"].(savedLineHeight); ok {
		layer["lineHeight"] = map[string]any{"unit": "PIXELS", "value": height.Declared}
	}
	layer["derivedLayout"], layer["derivedTextHeight"], layer["derivedTextGlyphs"] = nil, nil, []any{}
}

func applySavedFirstLineHeight(layer, metrics map[string]any) {
	baselines, _ := metrics["baselines"].([]any)
	if len(baselines) == 0 {
		return
	}
	line, _ := baselines[0].(map[string]any)
	measured, ok := line["lineHeight"].(float32)
	if !ok || math.IsNaN(float64(measured)) || math.IsInf(float64(measured), 0) {
		return
	}
	var declared float64
	switch length := layer["lineHeight"].(type) {
	case savedLineHeight:
		declared = length.Declared
		layer["lineHeight"] = map[string]any{"unit": "PIXELS", "value": declared}
	case figcodec.TextLength:
		if length.Unit != "PIXELS" {
			return
		}
		declared = float64(length.Value)
	case map[string]any:
		if length["unit"] != "PIXELS" {
			return
		}
		switch v := length["value"].(type) {
		case float32:
			declared = float64(v)
		case float64:
			declared = v
		default:
			return
		}
	default:
		return
	}
	if float64(measured) >= declared {
		return
	}
	first, _ := line["firstCharacter"].(uint32)
	end, hasEnd := line["endCharacter"].(uint32)
	runs, _ := layer["styleRuns"].([]map[string]any)
	for _, run := range runs {
		start, _ := run["start"].(int)
		length, _ := run["length"].(int)
		style, _ := run["style"].(map[string]any)
		if _, explicit := style["lineHeight"]; explicit && start+length > int(first) && (!hasEnd || start < int(end)) {
			return
		}
	}
	layer["lineHeight"] = savedLineHeight{Unit: "PIXELS", Value: float64(measured), Declared: declared}
}

// Figma scales each saved baseline field before measuring its bottom. Keep the
// source terms separate in templates so successive placements preserve that order.
type savedBaselineExtent struct{ Y, Ascent, Height float64 }
type savedBaselineExtents []savedBaselineExtent

func (lines savedBaselineExtents) bottom() float64 {
	bottom := lines[0].Y - lines[0].Ascent + lines[0].Height
	for _, line := range lines[1:] {
		bottom = max(bottom, line.Y-line.Ascent+line.Height)
	}
	return bottom
}

func (lines savedBaselineExtents) MarshalJSONTo(enc *jsontext.Encoder) error {
	return enc.WriteToken(jsontext.Float(lines.bottom()))
}

func (lines savedBaselineExtents) scaled(factor float64) savedBaselineExtents {
	scaled := make(savedBaselineExtents, len(lines))
	for i, l := range lines {
		scaled[i] = savedBaselineExtent{Y: l.Y * factor, Ascent: l.Ascent * factor, Height: l.Height * factor}
	}
	return scaled
}

func savedTextHeight(derived map[string]any) (any, bool) {
	rows, _ := derived["baselines"].([]any)
	if len(rows) == 0 {
		return nil, false
	}
	extent := func(item any) savedBaselineExtent {
		line, _ := item.(map[string]any)
		y, hasY := line["lineY"].(float32)
		var ascent float32
		if !hasY {
			pos, _ := line["position"].(map[string]any)
			y, _ = pos["y"].(float32)
			ascent, _ = line["lineAscent"].(float32)
		}
		h, _ := line["lineHeight"].(float32)
		return savedBaselineExtent{float64(y), float64(ascent), float64(h)}
	}
	// A single line at the origin only needs its height throughout staging.
	if len(rows) == 1 {
		l := extent(rows[0])
		if l.Y == l.Ascent {
			return l.Height, true
		}
		return savedBaselineExtents{l}, true
	}
	lines := make(savedBaselineExtents, len(rows))
	for i, row := range rows {
		lines[i] = extent(row)
	}
	return lines, true
}

func (p *sceneProjection) savedTextGlyphs(text string, source, derived map[string]any) []map[string]any {
	saved := figcodec.SavedTextOutlineRecords(text, source, derived)
	result := make([]map[string]any, 0, len(saved))
	for _, item := range saved {
		glyph, _ := item.(map[string]any)
		index, ok := glyph["commandsBlob"].(uint32)
		if !ok {
			return nil
		}
		blob, found := p.document.Blob(index)
		if !found {
			return nil
		}
		position, _ := glyph["position"].(map[string]any)
		data := map[string]any{"commandsBlob": storedBytes(blob), "x": position["x"], "y": position["y"]}
		for _, key := range []string{"fontSize", "firstCharacter", "rotation"} {
			if value, found := glyph[key]; found {
				data[key] = value
			}
		}
		if advance, ok := glyph["advance"].(float32); ok {
			fontSize, _ := glyph["fontSize"].(float32)
			value := float64(advance) * float64(fontSize)
			if !math.IsInf(value, 0) && !math.IsNaN(value) {
				data["advance"] = value
			}
		}
		if points, _ := glyph["emojiCodePoints"].([]any); len(points) != 0 {
			data["emojiCodePoints"] = points
			if glyph["emojiImageSet"] == "NOTO" {
				data["emojiImageSet"] = "NOTO"
			}
		}
		result = append(result, data)
	}
	return result
}

func (p *sceneProjection) checkNativeTextDrawing(ctx context.Context, node figcodec.Node, fields map[string]any,
	fills, strokes []figcodec.Paint) error {
	source, _ := fields["textData"].(map[string]any)
	derived, _ := fields["derivedTextData"].(map[string]any)
	if derived == nil {
		derived = source
	}
	source, derived = figcodec.NativeTextIndexes(node.Text, source, derived)
	if figcodec.HasTextRuns(source) || figcodec.LiveList(source, derived) {
		if err := p.document.CheckNativeTextRuns(ctx, node, source, derived); err != nil {
			return err
		}
		ranges, styles, err := p.styles.NativeTextRuns(ctx, node, source, derived, nil)
		if err != nil {
			return err
		}
		if _, err := p.styles.TextRunPaints(ctx, node.ID, styles, fills, strokes, nil); err != nil {
			return err
		}
		if figcodec.LiveList(source, derived) {
			return nil
		}
		outlines, rects, err := p.document.DecodeSourceTextDrawing(ctx, node, source, derived)
		if err != nil {
			return err
		}
		if len(outlines) != 0 {
			_, err = figcodec.SavedGlyphStyles(ranges, styles, outlines, rects)
			return err
		}
		if glyphs, _ := derived["glyphs"].([]any); len(glyphs) != 0 {
			return fmt.Errorf("分段文字的源字形缺少可绘制的轮廓")
		}
		return nil
	}
	saved := figcodec.SavedTextOutlineRecords(node.Text, source, derived)
	if len(saved) == 0 {
		return nil
	}
	outlines, rects, err := p.document.DecodeSourceTextDrawing(ctx, node, source, derived)
	if err != nil {
		return err
	}
	// 旧稿可只带位置缓存；与原生预览一样交给现有单样式段落。
	if len(outlines) == 0 {
		return nil
	}
	bounds := make([]figcodec.Bounds, 0, len(rects))
	for _, rect := range rects {
		if rect.StyleID != 0 {
			return fmt.Errorf("保存的文字装饰找不到字符样式 %d", rect.StyleID)
		}
		bounds = append(bounds, rect.Bounds)
	}
	if node.HasStrokeWidth() && len(strokes) != 0 {
		_, err := p.document.StrokeShape(ctx, node)
		if err != nil {
			return err
		}
		// 文字框描边由绘制器在填充之后单独合成。
		strokes = nil
	}
	if !figcodec.CanPaintSavedGlyphDrawing(node, fills, strokes, bounds) {
		return fmt.Errorf("FIG 中保存的字形轮廓需要额外绘制能力")
	}
	return nil
}
