package prepare

import (
	"context"
	"fmt"
	"maps"
	"reflect"
	"slices"

	figcodec "github.com/godeps/gofig/codec"
	"github.com/godeps/gofig/codec/kiwi"
)

// 保存的轮廓只适用于其来源排版。当前实例提供了新缓存时直接使用新缓存。
func (p *sceneProjection) invalidateInstanceTextShape(ctx context.Context, layer map[string]any, node figcodec.Node, override, derived figcodec.InstanceEdit) error {
	if (layer["type"] != "TEXT" && layer["type"] != "VECTOR") || override.TextMetrics != nil || derived.TextMetrics != nil {
		return nil
	}
	shaping := [...]string{"fontSize", "fontName", "fontVariations", "detachOpticalSizeFromFontSize", "letterSpacing", "lineHeight",
		"textCase", "textAlignHorizontal", "textAlignVertical", "textAutoResize", "styleIdForText"}
	var changed bool
	for _, key := range shaping {
		if _, present := override.Typography[key]; present {
			changed = true
			break
		}
	}
	if !changed {
		return nil
	}
	previous := make(map[string]any)
	if err := p.document.VisitFields(ctx, node.ID, func(field *kiwi.Field, raw []byte) error {
		if !slices.Contains(shaping[:], field.Name) {
			return nil
		}
		value, err := field.DecodeValue(ctx, raw, 65_536)
		previous[field.Name] = value
		return err
	}); err != nil {
		return err
	}
	next := maps.Clone(override.Typography)
	for _, fields := range []map[string]any{previous, next} {
		ref, _ := fields["styleIdForText"].(map[string]any)
		id, found, _, err := p.styleReference(ctx, ref)
		if err != nil {
			return err
		}
		if found {
			style, err := p.styles.Read(ctx, id)
			if err != nil {
				return err
			}
			if style.Kind == "TEXT" && style.Node.Kind == "TEXT" {
				applyTextStyle(&node, fields, style)
			}
		}
	}
	for _, key := range shaping {
		if value, claimed := next[key]; claimed && !reflect.DeepEqual(value, previous[key]) {
			clearPreparedTextMetrics(layer)
			break
		}
	}
	return nil
}

func (p *sceneProjection) projectInstanceTypography(ctx context.Context, layer map[string]any, node figcodec.Node, root figcodec.ID,
	edit figcodec.InstanceEdit, derived bool) ([]preparedEntry, error) {
	if len(edit.Typography) == 0 && edit.FontFeatures == nil && len(edit.FontFeatureTags) == 0 {
		return nil, nil
	}
	// Figma 的矢量图标会保留原图标字体的属性。派生记录也能带有不参与矢量绘制的排版缓存。
	textLayer := node.Kind == "TEXT" || node.Kind == "TEXT_PATH"
	if !textLayer && node.Kind != "VECTOR" && !derived {
		return nil, fmt.Errorf("%w: 实例文字样式覆盖用于非文字图层", ErrUnsupported)
	}
	if textLayer && p.nativeBlock == "" {
		if err := p.checkPlacedDrawing(ctx, root, "实例的文字样式覆盖"); err != nil {
			return nil, err
		}
	}
	fields := make(map[string]any, len(edit.Typography))
	maps.Copy(fields, edit.Typography)
	var claims []preparedEntry
	for _, key := range []string{"textAutoResize", "textAlignHorizontal", "textAlignVertical", "textTruncation"} {
		if value, found := fields[key]; found {
			if name, ok := value.(string); !ok || name == "" {
				return nil, fmt.Errorf("%w: 无效的实例文字属性 %q", ErrUnsupported, key)
			}
			if key == "textTruncation" && value != "ENDING" {
				value = "DISABLED"
			}
			layer[key] = value
			claims = append(claims, preparedEntry{key, value})
			delete(fields, key)
		}
	}
	if ref, declared := fields["styleIdForText"].(map[string]any); declared {
		fields["styleIdForText"] = maps.Clone(ref)
		archived := node.ID
		view, _ := layer["id"].(string)
		if id, err := figcodec.ParseID(view); err == nil {
			node.ID = id
		}
		ids, _, err := p.applyStyleReferences(ctx, &node, fields)
		if err != nil {
			return nil, err
		}
		var id any
		if source, found := ids["textStyleId"]; found {
			id = source.String()
		}
		layer["textStyleId"] = id
		claims = append(claims, preparedEntry{"textStyleId", id})
		delete(fields, "styleIdForText")
		if clearedInstanceStyle(ref) {
			restored, err := p.restoreClearedTextDeclarations(ctx, layer, fields, archived, edit.Presentation)
			if err != nil {
				return nil, err
			}
			claims = append(claims, restored...)
		}
	}
	// 这些字段保留在 FIG 源记录中。浏览器的字形参数来自当前字体、字距和字体特性。
	for _, field := range []string{"fontVersion", "textTracking", "textBidiVersion", "textUserLayoutVersion", "textExplicitLayoutVersion"} {
		delete(fields, field)
	}
	properties, err := p.textRunStyle(ctx, node.ID, fields, edit.TextMetrics)
	if err != nil {
		return nil, err
	}
	if edit.FontFeatures != nil || len(edit.FontFeatureTags) != 0 {
		prior, _ := layer["fontFeatures"].([]figcodec.FontFeature)
		properties["fontFeatures"] = edit.ApplyFontFeatures(prior)
	}
	if variations, declared := fields["fontVariations"]; declared {
		properties["fontVariations"] = textFontVariations(variations)
	}
	for _, key := range slices.Sorted(maps.Keys(properties)) {
		layer[key] = properties[key]
		claims = append(claims, preparedEntry{key, properties[key]})
	}
	if derived {
		return nil, nil
	}
	return claims, nil
}

func (p *sceneProjection) restoreClearedTextDeclarations(ctx context.Context, layer, fields map[string]any, source figcodec.ID,
	presentation map[string]any) ([]preparedEntry, error) {
	archived := map[string]any{
		"fontName": nil, "fontSize": nil, "letterSpacing": nil,
		"lineHeight": map[string]any{"units": "PERCENT", "value": float32(100)},
		"textCase":   "ORIGINAL", "textDecoration": "NONE", "paragraphSpacing": float32(0),
		"fontVariantCommonLigatures": nil, "fontVariantContextualLigatures": nil,
		"toggledOnOTFeatures": nil, "toggledOffOTFeatures": nil, "styleIdForText": nil,
	}
	if err := p.document.VisitFields(ctx, source, func(field *kiwi.Field, raw []byte) error {
		if _, governed := archived[field.Name]; !governed {
			return nil
		}
		value, err := field.DecodeValue(ctx, raw, 65_536)
		archived[field.Name] = value
		return err
	}); err != nil {
		return nil, err
	}
	ref, _ := archived["styleIdForText"].(map[string]any)
	id, found, _, err := p.styleReference(ctx, ref)
	if err != nil {
		return nil, err
	}
	if found {
		style, err := p.styles.Read(ctx, id)
		if err != nil {
			return nil, err
		}
		if style.Kind == "TEXT" && style.Node.Kind == "TEXT" {
			node, _ := p.document.Node(source)
			applyTextStyle(&node, archived, style)
		}
	}
	for key, value := range archived {
		if _, declared := fields[key]; !declared && value != nil && key != "styleIdForText" && key != "paragraphSpacing" {
			fields[key] = value
		}
	}
	if _, declared := presentation["paragraphSpacing"]; !declared {
		layer["paragraphSpacing"] = archived["paragraphSpacing"]
		return []preparedEntry{{"paragraphSpacing", layer["paragraphSpacing"]}}, nil
	}
	return nil, nil
}

func (p *sceneProjection) projectInstanceText(ctx context.Context, layer map[string]any, node figcodec.Node,
	root figcodec.ID, override, derived figcodec.InstanceEdit) ([]preparedEntry, error) {
	if node.Kind != "TEXT" && node.Kind != "TEXT_PATH" || derived.TextData != nil {
		return nil, fmt.Errorf("%w: 实例文字覆盖的目标或派生参数", ErrUnsupported)
	}
	var claims []preparedEntry
	var declaresRuns, overridesText bool
	metrics := override.TextMetrics
	if derived.TextMetrics != nil {
		metrics = derived.TextMetrics
	}
	if override.TextData != nil {
		if err := validateTextProjection(override.TextData, true); err != nil {
			return nil, err
		}
		if literal, found := override.TextData["characters"].(string); found {
			overridesText = layer["text"] != literal
			node.Text = literal
			layer["text"] = literal
			claims = append(claims, preparedEntry{"text", literal})
		}
		if _, found := override.TextData["characters"]; found || override.TextData["characterStyleIDs"] != nil {
			table := textStyleTable(override.TextData)
			runs, err := p.projectTextRuns(ctx, node, nil, override.TextData, metrics, table)
			if err != nil {
				return nil, err
			}
			lines, _ := override.TextData["lines"].([]any)
			paragraphs := textParagraphs(lines, table)
			// 有些实例完整写回相同的空行或字符表。只有实际文字或有效样式变化
			// 才使原排版缓存失效，包括文字不变的 Markdown 编辑。
			overridesText = overridesText || !sameBoundTextRanges(layer["styleRuns"], runs) ||
				!sameBoundTextRanges(layer["textParagraphs"], paragraphs)
			layer["styleRuns"], layer["textParagraphs"] = append([]map[string]any{}, runs...), paragraphs
			claims = append(claims, preparedEntry{"textParagraphs", paragraphs})
			declaresRuns = true
		}
	}
	if override.Hyperlink != nil {
		if err := p.projectInstanceHyperlink(ctx, layer, node, override.Hyperlink); err != nil {
			return nil, err
		}
		declaresRuns = true
	}
	if declaresRuns {
		claims = append(claims, preparedEntry{"styleRuns", layer["styleRuns"]})
	}
	if metrics != nil || overridesText {
		clearPreparedTextMetrics(layer)
		if size, ok := metrics["layoutSize"].(map[string]any); ok {
			layer["derivedLayout"] = map[string]any{"width": size["x"], "height": size["y"]}
		}
		if height, ok := savedTextHeight(metrics); ok {
			layer["derivedTextHeight"] = height
		}
		if glyphs := p.savedTextGlyphs(node.Text, override.TextData, metrics); len(glyphs) != 0 {
			layer["derivedTextGlyphs"] = glyphs
		}
	}
	return claims, nil
}

func (p *sceneProjection) projectInstanceHyperlink(ctx context.Context, layer map[string]any, node figcodec.Node, raw map[string]any) error {
	var previous map[string]string
	if err := p.document.VisitFields(ctx, node.ID, func(field *kiwi.Field, payload []byte) error {
		if field.Name == "hyperlink" {
			value, err := field.DecodeValue(ctx, payload, 1024)
			previous = textHyperlink(value)
			return err
		}
		return nil
	}); err != nil {
		return err
	}
	link := textHyperlink(raw)
	runs, _ := layer["styleRuns"].([]map[string]any)
	text, _ := layer["text"].(string)
	textLength := figcodec.TextUTF16Length(text)
	result := make([]map[string]any, 0, len(runs)+1)
	appendRange := func(start, end int, style map[string]any) {
		if end > start && len(style) != 0 {
			result = append(result, map[string]any{"start": start, "length": end - start, "style": style})
		}
	}
	defaultStyle := make(map[string]any)
	if link != nil {
		defaultStyle["hyperlink"] = link
	}
	position := 0
	for _, run := range runs {
		start, _ := run["start"].(int)
		length, _ := run["length"].(int)
		end := min(start+length, textLength)
		start = max(start, position)
		if end <= start {
			continue
		}
		style, _ := run["style"].(map[string]any)
		appendRange(position, start, defaultStyle)
		current, _ := style["hyperlink"].(map[string]string)
		if current == nil || maps.Equal(current, previous) {
			updated := make(map[string]any, len(style)+1)
			maps.Copy(updated, style)
			delete(updated, "hyperlink")
			maps.Copy(updated, defaultStyle)
			style = updated
		}
		position = end
		appendRange(start, position, style)
	}
	appendRange(position, textLength, defaultStyle)
	layer["styleRuns"] = result
	return nil
}
