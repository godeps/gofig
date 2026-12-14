package preview

import (
	"context"
	"fmt"
	"maps"
	"math"
	"reflect"
	"slices"
	"strings"
	"unicode/utf8"

	figcodec "github.com/godeps/gofig/codec"
	"github.com/godeps/gofig/codec/kiwi"
	figrender "github.com/godeps/gofig/render"
)

func (b *frameBuilder) drawOccurrenceText(ctx context.Context, node figcodec.Node, transform [6]float32,
	source map[string]any, paints []figcodec.Paint, occurrence figcodec.InstanceOccurrence,
	scope *figcodec.VariableScope, textChanged bool) (bool, error) {
	var metrics map[string]any
	var font map[string]any
	var units float32
	var sharedStyle bool
	var styleDeclared bool
	var localFontBeforeShared figcodec.Node
	sharedFontIndex := -1
	propertyText := occurrence.PropertyTextData != nil
	var placedLiteralOverride, pairedLiteralMetrics bool
	changed := propertyText || node.DetachedOpticalSize && (textChanged || occurrence.TextChanged)
	unchangedStyle := !propertyText && !textChanged && !occurrence.TextChanged
	placedMaxLines := slices.ContainsFunc(occurrence.Edits, func(edit figcodec.InstanceEdit) bool {
		_, declared := edit.Presentation["maxLines"]
		return declared
	})
	var lineLimitChanged bool
	var formatChanged bool
	if placedMaxLines {
		base, _ := b.doc.Node(node.ID)
		node.TextFormat.MaxLines = base.TextFormat.MaxLines
	}
	node = scaleTextMetrics(node, occurrence.Scale)
	if propertyText {
		source = occurrence.PropertyTextData
	}
	for editIndex, edit := range occurrence.Edits {
		lines, declared, err := edit.OccurrenceMaxLines(node.Kind)
		if err != nil {
			return true, err
		}
		if !hasSavedTextEdit(edit) && !declared {
			continue
		}
		previousLimit := node.TextFormat.EffectiveLineLimit()
		changed = changed || hasSavedTextEdit(edit)
		if declared {
			node.TextFormat.MaxLines = lines
		}
		if edit.TextData != nil || edit.TextMetrics != nil || len(edit.FontFeatures) != 0 || len(edit.FontFeatureTags) != 0 {
			unchangedStyle = false
		} else if unchangedStyle {
			var err error
			unchangedStyle, err = matchesSourceTextVersions(ctx, b.doc, node.ID, edit.Typography)
			if err != nil {
				return true, err
			}
		}
		if edit.TextData != nil {
			literal, ok := edit.TextData["characters"].(string)
			if edit.IsDerivedRecord() || !ok || len(literal) > 1<<20 || !utf8.ValidString(literal) || strings.ContainsRune(literal, 0) {
				return true, fmt.Errorf("实例字段 textData.characters 无效")
			}
			paragraphs := figcodec.PlacedTextParagraphs(edit.TextData)
			if err := figcodec.CheckPlacedTextData(paragraphs); err != nil {
				return true, fmt.Errorf("实例字段 textData: %w", err)
			}
			node.Text, source, metrics = literal, paragraphs, nil
			placedLiteralOverride = true
		}
		if len(edit.FontFeatures) != 0 || len(edit.FontFeatureTags) != 0 {
			node.FontFeatures = edit.ApplyFontFeatures(node.FontFeatures)
			if !edit.IsDerivedRecord() {
				metrics = nil
			}
		}
		if len(edit.Typography) != 0 || edit.SetsTextDirection() {
			before := node.TextFormat
			var err error
			node, err = applyOccurrenceTypography(node, edit)
			if err != nil {
				return true, err
			}
			formatChanged = formatChanged || before != node.TextFormat
			unchangedStyle = unchangedStyle && before == node.TextFormat
			if !edit.IsDerivedRecord() {
				metrics = nil
			}
			if value, ok := edit.Typography["fontName"]; ok {
				font = value.(map[string]any)
			}
			if value, declared := edit.Typography["styleIdForText"]; declared {
				styleDeclared = true
				sharedFontIndex = -1
				ref, ok := value.(map[string]any)
				if !ok || len(ref) == 0 {
					return true, fmt.Errorf("实例排版字段 styleIdForText 无效")
				}
				style, err := b.styles.OccurrenceTextStyle(ctx, ref)
				if err != nil {
					return true, fmt.Errorf("实例排版字段 styleIdForText: %w", err)
				}
				if unchangedStyle {
					base, err := b.styles.TextStyle(ctx, node.ID)
					if err != nil {
						return true, err
					}
					// Detached library copies can give the same complete style record a new ID.
					// Both styles' active bindings are validated before the base glyphs are reused.
					unchangedStyle = style.Kind == "TEXT" && base.Kind == "TEXT" &&
						(base.Node.ID == style.Node.ID || reflect.DeepEqual(base.Fields, style.Fields))
				}
				if style.Kind != "" {
					sharedStyle = true
					units := edit.PlacementUnits()
					// FIG 的同一记录可同时带共享样式引用及旧字面值。导入器用样式声明
					// 覆盖其拥有的字段，下一层没有该引用的显式覆盖仍正常生效。
					explicit := maps.Clone(edit.Typography)
					for _, field := range [...]string{"fontName", "fontSize", "lineHeight", "letterSpacing", "textCase"} {
						if _, owned := style.Fields[field]; owned {
							delete(explicit, field)
						}
					}
					delete(explicit, "textDecoration")
					var placedStyleMetrics map[string]any
					if !textChanged && !occurrence.TextChanged && len(edit.Typography) == 1 {
						placedStyleMetrics = followingStyleMetrics(occurrence.Edits[editIndex+1:], units)
					}
					style, err = b.styles.PlacedTextStyle(ctx, scaleTextMetrics(node, 1/units), style, explicit, scope, source, placedStyleMetrics)
					if err != nil {
						return true, fmt.Errorf("实例排版字段 styleIdForText: %w", err)
					}
					if explicitFont, _ := edit.Typography["fontName"].(map[string]any); explicitFont != nil && style.Fields["fontName"] != nil {
						localFontBeforeShared = scaleTextMetrics(node, 1/units)
						sharedFontIndex = editIndex
					}
					node = style.ApplyText(node)
					if value, ok := style.Fields["fontName"]; ok {
						if _, _, err := figcodec.OccurrenceFontName(value); err != nil {
							return true, err
						}
						font = value.(map[string]any)
					} else if style.Node.HasPropertyVariables() && font == nil {
						font = map[string]any{"family": node.FontFamily, "style": node.FontStyle}
					}
					// ApplyText 只覆盖样式拥有的长度。
					if _, ok := style.Fields["fontSize"]; ok {
						node.FontSize *= units
					}
					if _, ok := style.Fields["lineHeight"]; ok && node.LineHeight.Unit == "PIXELS" {
						node.LineHeight.Value *= units
					}
					if _, ok := style.Fields["letterSpacing"]; ok && node.LetterSpacing.Unit == "PIXELS" {
						node.LetterSpacing.Value *= units
					}
				}
			}
		}
		if placedMaxLines && previousLimit != node.TextFormat.EffectiveLineLimit() {
			changed, lineLimitChanged, unchangedStyle, metrics = true, true, false, nil
		}
		if edit.TextMetrics != nil {
			metrics, units = edit.TextMetrics, edit.PlacementUnits()
			pairedLiteralMetrics = edit.HasPairedTextLiteral() && placedLiteralOverride && !propertyText
		}
	}
	resolved, bound, err := resolveOccurrenceTextBindings(node, occurrence, scope, sharedFontIndex, localFontBeforeShared)
	if err != nil {
		return true, err
	}
	if resolved.Text != node.Text || figcodec.TypographyChanged(node, resolved) {
		return true, b.drawResolvedText(ctx, resolved, transform, source, paints, occurrence, scope)
	}
	changed = changed || bound
	if !changed {
		// 插槽实例在交互导入时按当前字体排版普通文字。富文本、字体轴和描边保留源字形。
		if occurrence.SlotComponent && node.TextFormat.AutoResize == "WIDTH_AND_HEIGHT" && b.layout != nil && b.layout.renderer != nil &&
			!node.HasFontAxes && !node.DetachedOpticalSize && len(occurrence.StrokeOutline.Paths) == 0 &&
			b.layout.renderer.HasFontFamily(node.FontFamily) && figcodec.CheckComponentTextData(source) == nil {
			strokes, err := b.layerPaints(ctx, node.ID, &occurrence, true)
			if err != nil {
				return true, err
			}
			if !slices.ContainsFunc(strokes, visiblePaint) && !slices.ContainsFunc(paints, func(p figcodec.Paint) bool {
				return visiblePaint(p) && (p.Kind != "SOLID" || p.Bound)
			}) {
				return true, b.drawResolvedText(ctx, node, transform, source, paints, occurrence, scope)
			}
		}
		return false, nil
	}
	if metrics == nil && !formatChanged && !lineLimitChanged && !unchangedStyle && !propertyText && !textChanged && !occurrence.TextChanged {
		for _, edit := range occurrence.Edits {
			if !hasSavedTextEdit(edit) {
				continue
			}
			unchangedStyle, err = b.repeatsDetachedSourceTypography(ctx, node.ID, edit)
			if err != nil {
				return true, err
			}
			if !unchangedStyle {
				break
			}
		}
	}
	if metrics == nil && unchangedStyle {
		// 重复主图层的样式、版本、字符和排版边界时，使用该主图层的原始字形。
		base, ok := b.doc.Node(node.ID)
		if ok && node.Text == base.Text && node.Width == base.Width*occurrence.Scale && node.Height == base.Height*occurrence.Scale {
			style, err := b.styles.TextStyle(ctx, node.ID)
			if err != nil {
				return true, err
			}
			if style.Kind != "" {
				if err := b.styles.CheckPlacedTextStyle(ctx, base, style, nil, scope); err != nil {
					return true, fmt.Errorf("主图层的共享文字样式: %w", err)
				}
			}
			_, inherited, err := b.doc.TextData(ctx, node.ID)
			if err != nil {
				return true, err
			}
			metrics, units = inherited, occurrence.Scale
			if font == nil {
				font, _ = style.Fields["fontName"].(map[string]any)
				if font == nil {
					font = map[string]any{"family": node.FontFamily, "style": node.FontStyle}
				}
			}
		}
	}
	if metrics == nil && placedLiteralOverride && !propertyText && !textChanged && !occurrence.TextChanged {
		handled, err := b.drawLivePlainOccurrenceText(ctx, node, transform, source, paints, occurrence, scope)
		if handled || err != nil {
			return handled, err
		}
		handled, err = b.drawLiveOccurrenceInlineText(ctx, node, transform, source, paints, occurrence, scope)
		if handled || err != nil {
			return handled, err
		}
	}
	if lineLimitChanged {
		if err := checkPlacedLineLimit(node, metrics, units); err != nil {
			return true, err
		}
	}
	if metrics == nil && formatChanged {
		return true, b.drawResolvedText(ctx, node, transform, source, paints, occurrence, scope)
	}
	if textChanged || occurrence.TextChanged || metrics == nil {
		// A later placed face or size invalidates an earlier property cache even if the
		// assignment still supplies its original literal. Shape that literal at its final size.
		literal, hasLiteral := source["characters"].(string)
		placedLiteral := propertyText && metrics == nil && font != nil && hasLiteral && literal == node.Text
		if node.DetachedOpticalSize && !node.HasFontAxes && (textChanged || occurrence.TextChanged || placedLiteral) {
			return true, b.drawReboundNamedText(ctx, node, transform, source, paints, occurrence, scope, font)
		}
		return true, fmt.Errorf("实例字段 textData 需要重算匹配当前字符的 derivedTextData")
	}
	if occurrence.FillOutline.Paths != nil || occurrence.StrokeOutline.Paths != nil {
		return true, fmt.Errorf("实例字段 derivedTextData 与 fillGeometry/strokeGeometry 需要联合绘制")
	}
	source, metrics = figcodec.NativeTextIndexes(node.Text, source, metrics)
	if err := b.doc.CheckPlacedTextRuns(ctx, node, source, metrics, propertyText); err != nil {
		return true, fmt.Errorf("实例字段 derivedTextData: %w", err)
	}
	if node.Text == "" {
		return true, nil
	}
	if font != nil {
		if err := figcodec.CheckPlacedFontFace(font, metrics); err != nil && !b.layout.savedSubstituteFace(ctx, node, source, metrics, font, occurrence, scope, units) {
			return true, err
		}
	}
	glyphs, rects, err := b.doc.DecodePlacedStyledTextDrawing(ctx, node.Text, source, metrics)
	if err != nil {
		return true, fmt.Errorf("实例字段 derivedTextData.glyphs: %w", err)
	}
	if len(glyphs) == 0 {
		return true, fmt.Errorf("实例字段 derivedTextData.glyphs 缺少可绘制轮廓")
	}
	strokes, err := b.layerPaints(ctx, node.ID, &occurrence, true)
	if err != nil {
		return true, err
	}
	if err := b.resolvePaintVariables(ctx, node.ID, strokes, scope); err != nil {
		return true, err
	}
	paints = slices.Clone(paints)
	if err := b.resolvePaintVariables(ctx, node.ID, paints, scope); err != nil {
		return true, err
	}
	var familyAvailable func(string) bool
	if propertyText && b.layout != nil && b.layout.renderer != nil {
		familyAvailable = b.layout.renderer.HasFontFamily
	}
	ranges, styles, err := b.styles.NativeAssignedTextRuns(ctx, scaleTextMetrics(node, 1/units), source, metrics, scope, familyAvailable, &occurrence)
	if err != nil {
		return true, err
	}
	if propertyText || placedLiteralOverride {
		rects, err = figcodec.PlacedTextDecorationStyles(source, metrics, ranges, styles, rects)
		if err != nil {
			return true, fmt.Errorf("实例字段 derivedTextData.decorations: %w", err)
		}
	}
	if _, err := b.styles.TextRunPaints(ctx, node.ID, styles, paints, strokes, scope); err != nil {
		return true, err
	}
	var ids []uint32
	if len(rects) == 0 {
		ids, err = figcodec.SavedGlyphStyleIDs(ranges, styles, glyphs)
		if err == nil {
			rects, err = b.placedRunUnderlines(ctx, node.ID, occurrence, figcodec.TextStyleTable(source), styles, glyphs, ids)
		}
	} else {
		ids, err = figcodec.SavedGlyphStyles(ranges, styles, glyphs, rects)
	}
	if err != nil {
		return true, fmt.Errorf("实例字段 derivedTextData.glyphs: %w", err)
	}
	for _, style := range styles {
		bound = bound || style.BoundTypography
	}
	if bound {
		if !styleDeclared {
			style, err := b.styles.TextStyle(ctx, node.ID)
			if err != nil {
				return true, err
			}
			if style.Kind != "" {
				explicit := make(map[string]any)
				for _, edit := range occurrence.Edits {
					maps.Copy(explicit, edit.Typography)
				}
				if err := b.styles.CheckPlacedTextStyle(ctx, scaleTextMetrics(node, 1/occurrence.Scale), style, explicit, scope); err != nil {
					return true, fmt.Errorf("主图层的共享文字样式: %w", err)
				}
			}
		}
		if err := b.checkBoundOccurrenceGlyphs(ctx, node, source, metrics, units, styles, glyphs, ids, pairedLiteralMetrics); err != nil {
			return true, err
		}
	} else if sharedStyle {
		for i, glyph := range glyphs {
			if ids[i] == 0 && math.Abs(float64(glyph.FontSize*units-node.FontSize)) > 1e-4 {
				return true, fmt.Errorf("实例排版字段 styleIdForText 的字号与保存字形不匹配")
			}
		}
	}
	glyphTransform := multiply(transform, [6]float32{units, 0, 0, 0, units, 0})
	for _, paint := range paints {
		if !visiblePaint(paint) {
			continue
		}
		colors, err := b.styles.TextRunPaints(ctx, node.ID, styles, []figcodec.Paint{paint}, strokes, scope)
		if err != nil {
			return true, err
		}
		if err := b.drawStyledOutlines(ctx, node, glyphTransform, glyphs, rects, ids, paint, colors, styles, styles[0].Weight); err != nil {
			return true, err
		}
	}
	return true, b.drawStrokes(ctx, node, shapeDraw(node, transform, figrender.Text, nil), strokes, &occurrence)
}

func checkPlacedLineLimit(node figcodec.Node, metrics map[string]any, units float32) error {
	if metrics == nil || units <= 0 {
		return fmt.Errorf("实例字段 maxLines 缺少同一放置的 derivedTextData")
	}
	size, _ := metrics["layoutSize"].(map[string]any)
	width, xOK := size["x"].(float32)
	height, yOK := size["y"].(float32)
	lines, _ := metrics["baselines"].([]any)
	cut, cutOK := metrics["truncationStartIndex"].(int32)
	truncated, heightOK := metrics["truncatedHeight"].(float32)
	const tolerance = 0.0001
	matches := func(a, b float32) bool { return math.Abs(float64(a-b)) <= tolerance }
	invalid := fmt.Errorf("实例字段 maxLines 与保存的字形行数或排版尺寸不一致")
	if !xOK || !yOK || !cutOK || !heightOK || !matches(width*units, node.Width) || height <= 0 || len(lines) == 0 {
		return invalid
	}
	limit := int(node.TextFormat.EffectiveLineLimit())
	if cut == -1 && truncated == -1 {
		if (limit <= 0 || len(lines) <= limit) &&
			(node.TextFormat.AutoResize != "HEIGHT" || matches(height*units, node.Height)) {
			return nil
		}
		return invalid
	}
	glyphs, _ := metrics["glyphs"].([]any)
	if limit <= 0 || len(lines) <= limit || cut <= 0 || int(cut) >= len(glyphs) ||
		truncated <= 0 || truncated >= height || !matches(truncated*units, node.Height) {
		return invalid
	}
	lastLine, _ := lines[limit-1].(map[string]any)
	nextLine, _ := lines[limit].(map[string]any)
	nextTop, topOK := nextLine["lineY"].(float32)
	lastGlyph, _ := glyphs[cut-1].(map[string]any)
	glyphPos, _ := lastGlyph["position"].(map[string]any)
	baseline, _ := lastLine["position"].(map[string]any)
	glyphY, glyphOK := glyphPos["y"].(float32)
	baselineY, baselineOK := baseline["y"].(float32)
	if !topOK || !matches(nextTop, truncated) || !glyphOK || !baselineOK || !matches(glyphY, baselineY) {
		return invalid
	}
	return nil
}

func hasSavedTextEdit(edit figcodec.InstanceEdit) bool {
	return edit.TextData != nil || edit.TextMetrics != nil || len(edit.Typography) != 0 ||
		len(edit.FontFeatures) != 0 || len(edit.FontFeatureTags) != 0 || edit.SetsTextDirection()
}

// 分离共享样式可逐项重复物理文字层原有的字面排版。只在声明和源字段一致时继承字形。
func (b *frameBuilder) repeatsDetachedSourceTypography(ctx context.Context, id figcodec.ID, edit figcodec.InstanceEdit) (bool, error) {
	ref, _ := edit.Typography["styleIdForText"].(map[string]any)
	guid, _ := ref["guid"].(map[string]any)
	if len(ref) != 1 || guid["sessionID"] != uint32(math.MaxUint32) || guid["localID"] != uint32(math.MaxUint32) ||
		edit.TextData != nil || edit.TextMetrics != nil || edit.PlacementUnits() != 1 {
		return false, nil
	}
	base, exists := b.doc.Node(id)
	if !exists {
		return false, nil
	}
	sourceFeatures := make(map[string]bool, len(base.FontFeatures))
	for _, feat := range base.FontFeatures {
		sourceFeatures[feat.Tag] = feat.Enabled
	}
	for _, feat := range edit.ApplyFontFeatures(base.FontFeatures) {
		on, declared := sourceFeatures[feat.Tag]
		if !declared {
			// OpenType 的这些选择默认关闭，显式关闭等价于没有选择。
			if feat.Enabled || !slices.Contains([]string{"DLIG", "HLIG", "ORDN", "ZERO"}, feat.Tag) {
				return false, nil
			}
		} else if on != feat.Enabled {
			return false, nil
		}
		delete(sourceFeatures, feat.Tag)
	}
	if len(sourceFeatures) != 0 {
		return false, nil
	}
	want := maps.Clone(edit.Typography)
	delete(want, "styleIdForText")
	for _, field := range []string{"fontName", "fontSize", "lineHeight", "letterSpacing"} {
		if _, ok := want[field]; !ok {
			return false, nil
		}
	}
	err := b.doc.VisitFields(ctx, id, func(field *kiwi.Field, raw []byte) error {
		expected, declared := want[field.Name]
		if !declared {
			return nil
		}
		value, err := field.DecodeValue(ctx, raw, 256)
		if err == nil && reflect.DeepEqual(value, expected) {
			delete(want, field.Name)
		}
		return err
	})
	return len(want) == 0, err
}

func matchesSourceTextVersions(ctx context.Context, doc *figcodec.Document, id figcodec.ID, typography map[string]any) (bool, error) {
	versions := 0
	for field := range typography {
		switch field {
		case "styleIdForText":
		case "textUserLayoutVersion", "textExplicitLayoutVersion", "textBidiVersion":
			versions++
		default:
			return false, nil
		}
	}
	if versions == 0 {
		return true, nil
	}
	// The FIG serializer writes explicit-layout version 1 for legacy text that omits it.
	// An actual stored version, including zero, must still match the occurrence.
	missingExplicitDefault := typography["textExplicitLayoutVersion"] == uint32(1)
	err := doc.VisitFields(ctx, id, func(field *kiwi.Field, raw []byte) error {
		if field.Name != "textUserLayoutVersion" && field.Name != "textExplicitLayoutVersion" && field.Name != "textBidiVersion" {
			return nil
		}
		if field.Name == "textExplicitLayoutVersion" {
			missingExplicitDefault = false
		}
		want, found := typography[field.Name]
		if !found {
			return nil
		}
		value, err := field.DecodeValue(ctx, raw, 1)
		if err == nil && value == want {
			versions--
		}
		return err
	})
	if missingExplicitDefault {
		versions--
	}
	return versions == 0, err
}

func occurrenceTextField(field string) bool {
	switch field {
	case "TEXT_DATA", "FONT_FAMILY", "FONT_STYLE", "FONT_SIZE", "LINE_HEIGHT", "LETTER_SPACING":
		return true
	default:
		return false
	}
}

func resolveOccurrenceTextBindings(node figcodec.Node, occurrence figcodec.InstanceOccurrence, scope *figcodec.VariableScope, sharedFontIndex int, localFontBeforeShared figcodec.Node) (figcodec.Node, bool, error) {
	bindings, err := occurrenceBindings(occurrence.Edits)
	if err != nil {
		return node, false, err
	}
	bound := false
	for _, field := range slices.Sorted(maps.Keys(bindings)) {
		if !occurrenceTextField(field) || occurrence.OverridesProperty(field) {
			continue
		}
		binding := bindings[field]
		// 字号、字距和行高变量用声明位置的原单位。用于比较的文字已在放置坐标中。
		saved := scaleTextMetrics(node, 1/binding.scale)
		resolved, active, err := scope.ResolveTextVariable(saved, field, binding.data)
		// A same-record binding can instead describe the explicitly saved local
		// face. The selected shared style supersedes that local face, and its
		// final font must still match this exact placement's archived glyphs.
		if field == "FONT_STYLE" && binding.editIndex == sharedFontIndex &&
			(err != nil || figcodec.TypographyChanged(saved, resolved)) {
			if localActive, localErr := scope.CheckSavedTextVariable(localFontBeforeShared, field, binding.data); localActive && localErr == nil {
				bound = true
				continue
			}
		}
		if err != nil {
			return node, false, err
		}
		if active {
			// Only the bound field is in the declaration's coordinate system.
			// Leave the other placement metrics, including archived fractional pens, intact.
			switch field {
			case "TEXT_DATA":
				node.Text = resolved.Text
			case "FONT_FAMILY", "FONT_STYLE":
				node.FontFamily, node.FontStyle, node.FontPostScript = resolved.FontFamily, resolved.FontStyle, resolved.FontPostScript
			case "FONT_SIZE":
				if resolved.FontSize != saved.FontSize {
					node.FontSize = resolved.FontSize * binding.scale
				}
			case "LINE_HEIGHT", "LETTER_SPACING":
				scaled := scaleTextMetrics(resolved, binding.scale)
				if resolved.LineHeight != saved.LineHeight {
					node.LineHeight = scaled.LineHeight
				}
				if resolved.LetterSpacing != saved.LetterSpacing {
					node.LetterSpacing = scaled.LetterSpacing
				}
			}
			bound = true
		}
	}
	return node, bound, nil
}

func (b *frameBuilder) checkBoundOccurrenceGlyphs(ctx context.Context, node figcodec.Node, source, metrics map[string]any, units float32,
	styles map[uint32]figcodec.TextRunStyle, glyphs []figcodec.TextOutline, ids []uint32, pairedLiteral bool) error {
	if source["characters"] != node.Text || metrics["characters"] != nil && metrics["characters"] != node.Text {
		return fmt.Errorf("实例排版变量的保存字形与当前字符不匹配")
	}
	size, _ := metrics["layoutSize"].(map[string]any)
	width, widthOK := size["x"].(float32)
	height, heightOK := size["y"].(float32)
	if !widthOK || !heightOK || width*units != node.Width || height*units != node.Height {
		return fmt.Errorf("实例排版变量与保存字形的 layoutSize 不匹配")
	}
	metadata, _ := metrics["fontMetaData"].([]any)
	if len(metadata) != 1 && !(pairedLiteral && placedLiteralRunFaces(node.Text, source, metrics, styles, glyphs, ids)) {
		physical, saved, err := b.doc.TextData(ctx, node.ID)
		if err != nil {
			return err
		}
		if !samePhysicalRunOutlines(node.Text, physical, saved, source, metrics, ids) {
			return fmt.Errorf("实例排版变量需要唯一可验证的保存字体 fontMetaData")
		}
	}
	// Each effective run must still match a face from this same placement.
	table := figcodec.TextStyleTable(source)
	for _, id := range slices.Sorted(maps.Keys(styles)) {
		if id == 0 && !slices.Contains(ids, id) {
			continue
		}
		style := styles[id]
		font := map[string]any{"family": style.Node.FontFamily, "style": style.Node.FontStyle}
		if fields, _ := table[id]["fontName"].(map[string]any); fields != nil {
			font["postscript"] = fields["postscript"]
		}
		if err := figcodec.CheckPlacedFontFace(font, metrics); err != nil {
			return err
		}
		weight, italic := figcodec.RecordedFontFace(style.Node.FontFamily, style.Node.FontStyle, metrics)
		if style.Weight != weight || style.Italic != italic {
			return fmt.Errorf("实例排版变量的字重或斜体与保存字形不匹配")
		}
	}
	for i, glyph := range glyphs {
		if math.Abs(float64(glyph.FontSize-styles[ids[i]].Node.FontSize)) > 1e-4 {
			return fmt.Errorf("实例排版变量的字号与保存字形不匹配")
		}
	}
	return nil
}

func applyOccurrenceTypography(node figcodec.Node, edit figcodec.InstanceEdit) (figcodec.Node, error) {
	format, err := edit.ApplyTextFormat(node.TextFormat)
	if err != nil {
		return node, err
	}
	node.TextFormat = format
	for _, field := range slices.Sorted(maps.Keys(edit.Typography)) {
		value := edit.Typography[field]
		switch field {
		case "styleIdForText", "textAlignHorizontal", "textAlignVertical", "textAutoResize",
			"textCase", "textTruncation", "textDecoration":
			continue
		case "fontName":
			family, style, err := figcodec.OccurrenceFontName(value)
			if err != nil {
				return node, err
			}
			node.FontFamily, node.FontStyle = family, style
			font, _ := value.(map[string]any)
			node.FontPostScript, _ = font["postscript"].(string)
			continue
		case "textDecorationSkipInk":
			// Saved decoration rectangles already encode intersections. When absent,
			// regenerate the default solid underline from these placed glyphs below.
			if _, ok := value.(bool); ok {
				continue
			}
		case "textTracking":
			// 芯片说明同时保存旧 tracking 及有效的零字距，不额外改变归档字形。
			space, _ := edit.Typography["letterSpacing"].(map[string]any)
			if tracking, ok := value.(float32); ok && tracking == 0 && space["value"] == float32(0) {
				continue
			}
		case "fontVariations":
			if axes, ok := value.([]any); ok && (len(axes) == 0 || len(figcodec.ReadFontAxes(axes)) != 0) {
				node.HasFontAxes, node.FontAxes = len(axes) != 0, figcodec.ReadFontAxes(axes)
				continue
			}
		case "detachOpticalSizeFromFontSize":
			if detach, ok := value.(bool); ok {
				node.DetachedOpticalSize = detach
				continue
			}
		case "fontVersion":
			if _, ok := value.(string); ok {
				continue // 原始字体版本随 FIG 记录保存。
			}
		case "textBidiVersion":
			// v1 的视觉顺序已写入放置字形。缺少放置缓存时只可继承相同版本的主层。
			if value == uint32(1) {
				continue
			}
		case "textUserLayoutVersion", "textExplicitLayoutVersion":
			// 此路径只使用已保存的排版；不会把版本号传入当前排版器。
			switch value.(type) {
			case int32, uint32:
				continue
			}
		case "fontSize":
			size, ok := value.(float32)
			placed := size * edit.PlacementUnits()
			if ok && placed > 0 && !math.IsInf(float64(placed), 0) {
				node.FontSize = placed
				continue
			}
		case "lineHeight", "letterSpacing":
			row, _ := value.(map[string]any)
			number, ok := row["value"].(float32)
			unit, _ := row["units"].(string)
			if !ok || math.IsInf(float64(number), 0) || math.IsNaN(float64(number)) ||
				!slices.Contains([]string{"PIXELS", "PERCENT", "RAW"}, unit) {
				break
			}
			if unit == "PIXELS" {
				number *= edit.PlacementUnits()
			}
			length := figcodec.TextLength{Value: number, Unit: unit}
			if field == "lineHeight" {
				switch {
				case unit == "PERCENT" && number == 100:
					length = figcodec.TextLength{}
				case unit == "RAW":
					length = figcodec.TextLength{Value: number * 100, Unit: "PERCENT"}
				}
				node.LineHeight = length
			} else {
				if unit == "RAW" {
					length.Unit = "PERCENT"
				}
				node.LetterSpacing = length
			}
			continue
		}
		return node, fmt.Errorf("实例排版字段 %q 尚未支持", field)
	}
	return node, nil
}

// The file can explicitly request an unavailable face and archive another face's
// outlines for this assigned literal. As in the offline scene renderer, those
// exact outlines remain drawable. A changed literal, size, weight or available
// requested face requires a new layout, and never enters this branch.
func (v *LayoutView) savedSubstituteFace(ctx context.Context, node figcodec.Node, source, metrics, font map[string]any, occ figcodec.InstanceOccurrence, scope *figcodec.VariableScope, units float32) bool {
	requested, _ := font["family"].(string)
	if v == nil || v.renderer == nil || requested == "" || v.renderer.HasFontFamily(requested) || occ.TextChanged || occ.PropertyTextData == nil || source["characters"] != node.Text {
		return false
	}
	if saved, ok := metrics["characters"]; ok && saved != node.Text {
		return false
	}
	layout, _ := metrics["layoutSize"].(map[string]any)
	x, xok := layout["x"].(float32)
	y, yok := layout["y"].(float32)
	if !xok || !yok || x*units != node.Width || y*units != node.Height {
		return false
	}
	faces, _ := metrics["fontMetaData"].([]any)
	if len(faces) != 1 {
		return false
	}
	face, _ := faces[0].(map[string]any)
	key, _ := face["key"].(map[string]any)
	recorded, _ := key["family"].(string)
	if recorded == "" || requested == recorded || figcodec.CheckPlacedFontFace(key, metrics) != nil {
		return false
	}
	weight, italic := figcodec.RecordedFontFace(requested, node.FontStyle, nil)
	if raw, ok := face["fontWeight"].(int32); !ok || int(raw) != weight || italic != (face["fontStyle"] != "NORMAL") {
		return false
	}
	if !figcodec.SavedGlyphsCoverLiteral(node.Text, metrics) {
		return false
	}
	ranges, styles, err := v.styles.NativePlacedTextRuns(ctx, scaleTextMetrics(node, 1/units), source, metrics, scope)
	if err != nil || len(ranges) == 0 {
		return false
	}
	glyphs, _ := metrics["glyphs"].([]any)
	run := 0
	table := figcodec.TextStyleTable(source)
	for _, item := range glyphs {
		glyph, _ := item.(map[string]any)
		first, ok := glyph["firstCharacter"].(uint32)
		if !ok {
			return false
		}
		for run < len(ranges) && first >= uint32(ranges[run].End) {
			run++
		}
		if run == len(ranges) {
			return false
		}
		style := styles[ranges[run].StyleID]
		sz, ok := glyph["fontSize"].(float32)
		if !ok || sz != style.Node.FontSize || style.Weight != weight || style.Italic != italic {
			return false
		}
		if style.Node.FontFamily == requested && style.Node.FontStyle == node.FontStyle {
			continue
		}
		rowFont := map[string]any{"family": style.Node.FontFamily, "style": style.Node.FontStyle}
		if f, _ := table[ranges[run].StyleID]["fontName"].(map[string]any); f != nil {
			rowFont["postscript"] = f["postscript"]
		}
		if figcodec.CheckPlacedFontFace(rowFont, metrics) != nil {
			return false
		}
	}
	return true
}

// An authored style can be followed by its own derived text layout. A later
// assignment, style or font change invalidates its claim on those outlines.
func followingStyleMetrics(edits []figcodec.InstanceEdit, units float32) map[string]any {
	var metrics map[string]any
	for _, e := range edits {
		if e.TextData != nil || len(e.Typography) != 0 || len(e.FontFeatures) != 0 || len(e.FontFeatureTags) != 0 {
			return nil
		}
		if e.TextMetrics != nil {
			if metrics != nil || !e.IsDerivedRecord() || e.PlacementUnits() != units {
				return nil
			}
			metrics = e.TextMetrics
		}
	}
	return metrics
}
