package codec

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"

	"github.com/godeps/gofig/codec/kiwi"
)

// TextStyleRange 是源文中采用同一字符样式的 UTF-16 区间。
type TextStyleRange struct {
	Start, End int
	StyleID    uint32
}

// TextStyleTable 按源样式编号索引覆盖记录。编号零继承图层样式。
func TextStyleTable(data map[string]any) map[uint32]map[string]any {
	rows, _ := data["styleOverrideTable"].([]any)
	table := make(map[uint32]map[string]any, len(rows))
	for _, value := range rows {
		row, _ := value.(map[string]any)
		if id, ok := row["styleID"].(uint32); ok && id != 0 {
			table[id] = row
		}
	}
	return table
}

// TextStyleRanges 从 FIG 码元编号数组还原连续区间，省略的尾部使用基础样式。
func TextStyleRanges(text string, data map[string]any) []TextStyleRange {
	ids, _ := data["characterStyleIDs"].([]any)
	length := TextUTF16Length(text)
	if length == 0 {
		return nil
	}
	var ranges []TextStyleRange
	for index, raw := range ids[:min(length, len(ids))] {
		id, _ := raw.(uint32)
		if len(ranges) == 0 || ranges[len(ranges)-1].StyleID != id {
			ranges = append(ranges, TextStyleRange{Start: index, StyleID: id})
		}
		ranges[len(ranges)-1].End = index + 1
	}
	end := min(length, len(ids))
	if end < length {
		if len(ranges) != 0 && ranges[len(ranges)-1].StyleID == 0 {
			ranges[len(ranges)-1].End = length
		} else {
			ranges = append(ranges, TextStyleRange{Start: end, End: length})
		}
	}
	return ranges
}

func validateTextStyleIDs(text string, data map[string]any, table map[uint32]map[string]any) error {
	ids, _ := data["characterStyleIDs"].([]any)
	rows, _ := data["styleOverrideTable"].([]any)
	if len(rows) != len(table) {
		return errors.New("FIG 字符样式编号缺失或重复")
	}
	if len(ids) > TextUTF16Length(text) {
		return errors.New("FIG 字符样式超出 UTF-16 原文范围")
	}
	at := func(i int) any {
		if i >= len(ids) {
			return uint32(0)
		}
		return ids[i]
	}
	pos := 0
	for _, r := range text {
		id, ok := at(pos).(uint32)
		if !ok || id != 0 && table[id] == nil {
			return errors.New("FIG 文字引用不存在的字符样式")
		}
		width := utf16.RuneLen(r)
		if width == 2 && at(pos+1) != id {
			return errors.New("FIG 字符样式切分了 Unicode 代理对")
		}
		pos += width
	}
	return nil
}

// TextData 读取原文、样式表和用于绘制的源排版数据。
func (d *Document) TextData(ctx context.Context, id ID) (source, derived map[string]any, err error) {
	err = d.VisitFields(ctx, id, func(field *kiwi.Field, raw []byte) error {
		var target *map[string]any
		switch field.Name {
		case "textData":
			target = &source
		case "derivedTextData":
			target = &derived
		default:
			return nil
		}
		value, err := field.DecodeValue(ctx, raw, 1<<20)
		if err != nil {
			return err
		}
		*target, _ = value.(map[string]any)
		return nil
	})
	if derived == nil {
		derived = source // 旧 schema 把布局缓存和原文放在同一条记录内。
	}
	return source, derived, err
}

// TextRunStyle 是用于原生排版及绘制的有效字符外观。空画笔继承图层填充。
type TextRunStyle struct {
	Node            Node
	Weight          int
	Italic          bool
	Fills           []Paint
	BoundTypography bool
}

// NativeTextRuns 解析用到的共享样式和字符外观，保留源区间与样式编号。
func (r *StyleResolver) NativeTextRuns(ctx context.Context, node Node, data, derived map[string]any, scope *VariableScope) ([]TextStyleRange, map[uint32]TextRunStyle, error) {
	return r.nativeTextRuns(ctx, node, data, derived, scope, false, nil, nil)
}

// NativePlacedTextRuns 核对放置缓存的字符样式及其在当前作用域中的变量。
func (r *StyleResolver) NativePlacedTextRuns(ctx context.Context, node Node, data, derived map[string]any, scope *VariableScope) ([]TextStyleRange, map[uint32]TextRunStyle, error) {
	return r.nativeTextRuns(ctx, node, data, derived, scope, true, nil, nil)
}

// NativeAssignedTextRuns resolves the character ranges of an authored instance
// assignment whose text geometry the occurrence walker associated with that value.
func (r *StyleResolver) NativeAssignedTextRuns(ctx context.Context, node Node, data, derived map[string]any,
	scope *VariableScope, familyAvailable func(string) bool, owner *InstanceOccurrence) ([]TextStyleRange, map[uint32]TextRunStyle, error) {
	return r.nativeTextRuns(ctx, node, data, derived, scope, true, familyAvailable, owner)
}

func (r *StyleResolver) nativeTextRuns(ctx context.Context, node Node, data, derived map[string]any,
	scope *VariableScope, placed bool, familyAvailable func(string) bool, owner *InstanceOccurrence) ([]TextStyleRange, map[uint32]TextRunStyle, error) {
	table := TextStyleTable(data)
	if err := validateTextStyleIDs(node.Text, data, table); err != nil {
		return nil, nil, err
	}
	ranges := TextStyleRanges(node.Text, data)
	base, err := r.nativeTextRunStyle(ctx, node, nil, derived, scope, placed, nil)
	if err != nil {
		return nil, nil, err
	}
	// Figma 可把整个下划线保存为样式 0，即使其中的链接另有样式编号。
	styles := map[uint32]TextRunStyle{0: base}
	var archivedFamily func(Node, Node) (Node, bool)
	usedSourceFace := false
	if familyAvailable != nil && len(ranges) > 0 && data["characters"] == node.Text &&
		(derived["characters"] == nil || derived["characters"] == node.Text) {
		archivedFamily = func(before, after Node) (Node, bool) {
			// A placement can carry the selected mode's actual face even when the font
			// loader cannot open its token. The occurrence must own these outlines.
			if before.FontFamily != after.FontFamily && !familyAvailable(after.FontFamily) &&
				owner.ownsAssignedTextCache(node.Text, data, derived) {
				faces, _ := derived["fontMetaData"].([]any)
				if face, ok := sourceRunFace(before, after, derived); len(faces) == 1 && ok &&
					r.document.sourceRunGeometry(before, data, derived) {
					return face, true
				}
			}
			if len(ranges) != 1 || ranges[0].StyleID == 0 || !matchesAssignedRunFamily(before, after, derived, familyAvailable) {
				return Node{}, false
			}
			after.FontFamily = before.FontFamily
			return after, true
		}
	} else if !placed {
		archivedFamily = func(before, after Node) (Node, bool) {
			face, ok := sourceRunFace(before, after, derived)
			if !ok || before.FontFamily == after.FontFamily || !usedSourceFace && !r.document.sourceRunGeometry(before, data, derived) {
				return Node{}, false
			}
			usedSourceFace = true
			return face, true
		}
	}
	for _, span := range ranges {
		if _, found := styles[span.StyleID]; found {
			continue
		}
		style, err := r.nativeTextRunStyle(ctx, node, table[span.StyleID], derived, scope, placed, archivedFamily)
		if err != nil {
			return nil, nil, fmt.Errorf("字符样式 %d: %w", span.StyleID, err)
		}
		styles[span.StyleID] = style
	}
	if usedSourceFace {
		// All ranges share this geometry. Check the inherited base too, even
		// when only the bold ranges explicitly reference their shared style.
		shared, err := r.TextStyle(ctx, node.ID)
		if err != nil {
			return nil, nil, err
		}
		before := styles[0].Node
		resolved := before
		if shared.Node.HasPropertyVariables() {
			resolved, err = r.textStyleVariables(ctx, before, shared.Node, nil, scope)
			if err != nil {
				return nil, nil, err
			}
		}
		base, ok := sourceRunFace(before, resolved, derived)
		if !ok {
			return nil, nil, errors.New("基础文字样式与当前模式的归档字体不符")
		}
		for id, style := range styles {
			if id == 0 {
				style.Node = base
			}
			face, ok := sourceRunFace(style.Node, style.Node, derived)
			if !ok || face.FontFamily != base.FontFamily || face.FontSize != base.FontSize || face.LineHeight.Pixels(face.FontSize) != base.LineHeight.Pixels(base.FontSize) {
				return nil, nil, fmt.Errorf("字符样式 %d 与原稿的字体或字号不匹配", id)
			}
			style.Node = face
			style.Weight, style.Italic = RecordedFontFace(face.FontFamily, face.FontStyle, derived)
			styles[id] = style
		}
	}
	return ranges, styles, nil
}

func (r *StyleResolver) nativeTextRunStyle(ctx context.Context, node Node, row, derived map[string]any,
	scope *VariableScope, placed bool, archivedFamily func(Node, Node) (Node, bool)) (TextRunStyle, error) {
	style := TextRunStyle{Node: node}
	archived := len(textOutlineRecords(node.Text, derived, true)) != 0
	if err := checkTextRunFields(row, placed, archived); err != nil {
		return style, err
	}
	fields := maps.Clone(row)
	var sharedText SharedStyle
	if ref, _ := row["styleIdForText"].(map[string]any); ref != nil {
		shared, err := r.runSharedStyle(ctx, ref, "TEXT")
		if err != nil {
			return style, err
		}
		if shared.Kind != "" {
			sharedText = shared
			style.Node = shared.ApplyText(node)
			fields = maps.Clone(shared.Fields)
			delete(fields, "styleType")
			maps.Copy(fields, row)
			if err := checkTextRunFields(fields, placed, archived); err != nil {
				return style, err
			}
		}
	}
	if value, ok := fields["detachOpticalSizeFromFontSize"].(bool); ok {
		style.Node.DetachedOpticalSize = value
	}
	if axes, ok := fields["fontVariations"].([]any); ok {
		style.Node.HasFontAxes, style.Node.FontAxes = len(axes) != 0, ReadFontAxes(axes)
	}
	if font, ok := fields["fontName"].(map[string]any); ok {
		style.Node.FontFamily, _ = font["family"].(string)
		style.Node.FontStyle, _ = font["style"].(string)
		style.Node.FontPostScript, _ = font["postscript"].(string)
	}
	if size, ok := fields["fontSize"].(float32); ok {
		style.Node.FontSize = size
	}
	if value, ok := fields["textCase"].(string); ok {
		style.Node.TextFormat.Case = value
	}
	style.Node.TextFormat.Appearance.applyFields(fields)
	if value, ok := fields["textDecoration"].(string); ok {
		style.Node.TextFormat.Decoration = value
	}
	if spacing, ok := fields["letterSpacing"].(map[string]any); ok {
		style.Node.LetterSpacing = nativeRunLength(spacing, false)
	}
	if height, ok := fields["lineHeight"].(map[string]any); ok {
		style.Node.LineHeight = nativeRunLength(height, true)
	}
	if features := FontFeaturesFromFields(fields); len(features) != 0 {
		style.Node.FontFeatures = slices.Clone(style.Node.FontFeatures)
		for _, feature := range features {
			index := slices.IndexFunc(style.Node.FontFeatures, func(old FontFeature) bool { return old.Tag == feature.Tag })
			if index < 0 {
				style.Node.FontFeatures = append(style.Node.FontFeatures, feature)
			} else {
				style.Node.FontFeatures[index] = feature
			}
		}
	}
	if sharedText.Node.HasPropertyVariables() {
		resolved, err := r.textStyleVariables(ctx, style.Node, sharedText.Node, row, scope)
		if err != nil {
			return style, err
		}
		if glyphs, _ := derived["glyphs"].([]any); len(glyphs) != 0 && TypographyChanged(style.Node, resolved) {
			var ok bool
			if archivedFamily != nil {
				resolved, ok = archivedFamily(style.Node, resolved)
			}
			if !ok {
				return style, errors.New("共享文字样式变量更改了已保存字形的排版")
			}
		}
		style.Node = resolved
	}
	var entries map[string]map[string]any
	if placed || archived {
		entries = PropertyVariableEntries(row)
	}
	if len(entries) != 0 {
		if scope == nil {
			resolver, err := r.Variables(ctx, nil)
			if err != nil {
				return style, err
			}
			scope, err = resolver.Scope(ctx, node.ID)
			if err != nil {
				return style, err
			}
		}
		for _, field := range slices.Sorted(maps.Keys(entries)) {
			bound, err := scope.CheckSavedTextVariable(style.Node, field, entries[field])
			if err != nil && !placed && archived && field == "FONT_STYLE" {
				explicitFont, _ := row["fontName"].(map[string]any)
				if scope.keepsArchivedRunStyle(explicitFont, derived, entries[field]) {
					continue
				}
			}
			if err != nil {
				return style, err
			}
			style.BoundTypography = style.BoundTypography || bound
		}
	}
	style.Weight, style.Italic = RecordedFontFace(style.Node.FontFamily, style.Node.FontStyle, derived)
	if fields["fontName"] == nil {
		if fields["semanticWeight"] == "BOLD" {
			style.Weight = 700
		} else if fields["semanticWeight"] == "NORMAL" {
			style.Weight = 400
		}
		if value, ok := fields["semanticItalic"].(string); ok {
			style.Italic = value == "ITALIC"
		}
	}
	paints, _ := row["fillPaints"].([]any)
	if ref, _ := row["styleIdForFill"].(map[string]any); ref != nil {
		shared, err := r.runSharedStyle(ctx, ref, "FILL")
		if err != nil {
			return style, err
		}
		if saved, ok := shared.Fields["fillPaints"].([]any); ok {
			paints = saved
		}
	}
	if len(paints) != 0 {
		var err error
		style.Fills, err = r.document.DecodePaintPayload(ctx, paints)
		if err != nil {
			return style, err
		}
	}
	if !SupportsTextCase(style.Node.TextFormat.Case) || !nativeDecoration(style.Node.TextFormat.Decoration) {
		return style, errors.New("该字符样式的大小写或装饰需要额外排版能力")
	}
	return style, nil
}

func (r *StyleResolver) textStyleVariables(ctx context.Context, node, definition Node,
	row map[string]any, scope *VariableScope) (Node, error) {
	resolver, err := r.Variables(ctx, nil)
	if err != nil {
		return node, err
	}
	entries, err := resolver.Entries(ctx, definition)
	if err != nil || len(entries) == 0 {
		return node, err
	}
	for _, key := range slices.Sorted(maps.Keys(entries)) {
		switch entries[key]["dataType"] {
		case nil, "BOOLEAN", "FLOAT", "STRING", "TEXT_DATA", "COLOR", "INVALID":
			continue // 消费表也保存字面量和清除原绑定的条目。
		}
		if entries[key]["dataType"] != "PROP_REF" {
			switch key {
			case "FONT_FAMILY", "FONT_STYLE", "FONT_SIZE", "LINE_HEIGHT", "LETTER_SPACING":
				continue
			}
		}
		return node, fmt.Errorf("共享文字样式变量 %q 需要额外排版能力", key)
	}
	if scope == nil {
		scope, err = resolver.Scope(ctx, node.ID)
		if err != nil {
			return node, err
		}
	}
	return scope.ApplyPropertyVariables(node, entries, func(field string) bool {
		switch field {
		case "FONT_FAMILY", "FONT_STYLE":
			return row["fontName"] != nil
		case "FONT_SIZE":
			return row["fontSize"] != nil
		case "LINE_HEIGHT":
			return row["lineHeight"] != nil
		default:
			return row["letterSpacing"] != nil
		}
	})
}

// CheckPlacedTextStyle 检查放置的共享文字样式在当前变量模式下能否沿用保存的字形。
// node 的长度使用样式定义的单位，explicit 保存同一放置声明的显式字体字段。
func (r *StyleResolver) CheckPlacedTextStyle(ctx context.Context, node Node, style SharedStyle,
	explicit map[string]any, scope *VariableScope) error {
	_, err := r.PlacedTextStyle(ctx, node, style, explicit, scope, nil, nil)
	return err
}

// PlacedTextStyle resolves the face a placed style used when its own glyphs
// prove the active mode. The stored shared style remains unchanged.
func (r *StyleResolver) PlacedTextStyle(ctx context.Context, node Node, style SharedStyle, explicit map[string]any,
	scope *VariableScope, data, metrics map[string]any) (SharedStyle, error) {
	fields := maps.Clone(style.Fields)
	delete(fields, "styleType")
	if err := checkTextRunFields(fields, false, true); err != nil {
		return style, err
	}
	if !style.Node.HasPropertyVariables() {
		return style, nil
	}
	saved := style.ApplyText(node)
	if size, ok := explicit["fontSize"].(float32); ok {
		// 百分比行高和字距以显式字号为基准。
		saved.FontSize = size
	}
	effective, err := r.textStyleVariables(ctx, saved, style.Node, explicit, scope)
	if err != nil {
		return style, err
	}
	if TypographyChanged(saved, effective) {
		faces, _ := metrics["fontMetaData"].([]any)
		face, ok := sourceRunFace(saved, effective, metrics)
		if !ok || len(faces) != 1 || len(TextStyleTable(data)) != 0 || !r.document.sourceRunGeometry(saved, data, metrics) {
			return style, errors.New("共享文字样式变量更改了已保存字形的排版")
		}
		style.Fields = maps.Clone(style.Fields)
		style.Fields["fontName"] = map[string]any{"family": face.FontFamily, "style": face.FontStyle, "postscript": face.FontPostScript}
		style.Node.FontFamily, style.Node.FontStyle, style.Node.FontPostScript = face.FontFamily, face.FontStyle, face.FontPostScript
	}
	return style, nil
}

// TypographyChanged compares the effective font and lengths in their rendered units.
func TypographyChanged(before, after Node) bool {
	return before.FontFamily != after.FontFamily || before.FontStyle != after.FontStyle || before.FontSize != after.FontSize ||
		before.LineHeight.Pixels(before.FontSize) != after.LineHeight.Pixels(after.FontSize) ||
		before.LetterSpacing.Pixels(before.FontSize) != after.LetterSpacing.Pixels(after.FontSize)
}

// CheckSavedTextVariable 核对当前模式中的文字值是否与保存的样式及字符一致。
// node 使用变量声明位置的排版单位。
func (scope *VariableScope) CheckSavedTextVariable(node Node, field string, data map[string]any) (bool, error) {
	resolved, active, err := scope.ResolveTextVariable(node, field, data)
	if err != nil || !active {
		return false, err
	}
	if resolved.Text != node.Text || TypographyChanged(node, resolved) {
		return false, fmt.Errorf("实例排版变量 %q 在当前模式下需要重算字形和布局", field)
	}
	return true, nil
}

// ResolveTextVariable resolves a placed binding in its declaration units. Callers
// that reuse archived glyphs must also check the effective characters and typography.
func (scope *VariableScope) ResolveTextVariable(node Node, field string, data map[string]any) (Node, bool, error) {
	switch data["dataType"] {
	case nil, "BOOLEAN", "FLOAT", "STRING", "TEXT_DATA", "COLOR", "INVALID":
		return node, false, nil
	}
	switch field {
	case "TEXT_DATA", "FONT_FAMILY", "FONT_STYLE", "FONT_SIZE", "LINE_HEIGHT", "LETTER_SPACING":
	default:
		return node, false, fmt.Errorf("实例排版变量 %q 需要额外排版能力", field)
	}
	if data["dataType"] == "PROP_REF" || scope == nil {
		return node, false, fmt.Errorf("实例排版变量 %q 缺少有效的变量作用域或绑定", field)
	}
	resolved, err := scope.ApplyPropertyVariables(node, map[string]map[string]any{field: data}, nil)
	if err != nil {
		return node, false, fmt.Errorf("实例排版变量 %q: %w", field, err)
	}
	return resolved, true, nil
}

func (r *StyleResolver) runSharedStyle(ctx context.Context, ref map[string]any, kind string) (SharedStyle, error) {
	_, hasID := styleGUID(ref["guid"])
	if !hasID && ref["assetRef"] == nil {
		return SharedStyle{}, nil
	}
	style, err := r.resolveStyle(ctx, ref, kind)
	if err == nil && style.Kind == "" {
		err = fmt.Errorf("字符区间缺少共享 %s 样式", kind)
	}
	return style, err
}

func nativeRunLength(fields map[string]any, lineHeight bool) TextLength {
	value, _ := fields["value"].(float32)
	unit, _ := fields["units"].(string)
	if unit == "PIXELS" {
		return TextLength{Value: value, Unit: unit}
	}
	if !lineHeight || unit == "PERCENT" && value != 100 {
		return TextLength{Value: value, Unit: "PERCENT"}
	}
	if unit == "RAW" {
		return TextLength{Value: value * 100, Unit: "PERCENT"}
	}
	return TextLength{}
}

func nativeDecoration(value string) bool {
	return value == "" || value == "NONE" || value == "UNDERLINE" || value == "STRIKETHROUGH"
}

func checkNativeTextRun(row map[string]any) error {
	return checkTextRunFields(row, false, false)
}

func checkTextRunFields(row map[string]any, placed, archived bool) error {
	for _, field := range slices.Sorted(maps.Keys(row)) {
		value := row[field]
		switch field {
		case "styleID", "fontName", "fontSize", "fontVersion", "textCase", "textDecoration",
			"styleIdForText", "styleIdForFill", "fillPaints", "hyperlink", "letterSpacing", "lineHeight",
			"isOverrideOverTextStyle", "semanticWeight", "semanticItalic":
			continue
		case "fontVariations":
			if axes, ok := value.([]any); ok && (len(axes) == 0 || len(ReadFontAxes(axes)) != 0) {
				continue
			}
		case "detachOpticalSizeFromFontSize":
			if _, valid := value.(bool); valid {
				continue
			}
		case "textDecorationFillPaints", "textDecorationSkipInk", "textDecorationStyle", "textUnderlineOffset", "textDecorationThickness":
			var appearance DecorationAppearance
			if appearance.apply(field, value) {
				continue
			}
		case "paragraphSpacing", "paragraphIndent", "listSpacing", "textTracking":
			if value == float32(0) {
				continue
			}
		case "parameterConsumptionMap", "variableConsumptionMap":
			fields, _ := value.(map[string]any)
			if placed || archived {
				if fields != nil && len(fields) == 0 {
					continue
				}
				if fields != nil {
					if _, err := (InstanceEdit{Parameters: fields}).PropertyVariableEntries(); err == nil {
						continue
					}
				}
				break
			}
			entries, _ := fields["entries"].([]any)
			if !slices.ContainsFunc(entries, func(item any) bool {
				entry, _ := item.(map[string]any)
				// 显式字体可以同时清除原有字体样式绑定。
				return row["fontName"] == nil || entry["variableField"] != "FONT_STYLE" || len(entry) != 1
			}) {
				continue
			}
		default:
			if IsFontFeatureField(field) {
				continue
			}
		}
		return fmt.Errorf("字符样式的 %q 需要额外排版能力", field)
	}
	return nil
}

// OccurrenceFontName 读取放置覆盖中完整的字体族与字体样式名称。
func OccurrenceFontName(value any) (family, style string, err error) {
	font, _ := value.(map[string]any)
	family, familyOK := font["family"].(string)
	style, styleOK := font["style"].(string)
	_, postscriptOK := font["postscript"].(string)
	if !familyOK || strings.TrimSpace(family) == "" || !styleOK || font["postscript"] != nil && !postscriptOK {
		return "", "", errors.New("实例排版字段 fontName 无效")
	}
	return family, style, nil
}

// CheckPlacedFontFace 保证放置字形记录包含显式字体覆盖所需的源字重与斜体信息。
func CheckPlacedFontFace(font, derived map[string]any) error {
	metadata, _ := derived["fontMetaData"].([]any)
	for _, item := range metadata {
		face, _ := item.(map[string]any)
		key, _ := face["key"].(map[string]any)
		if key["family"] != font["family"] || key["style"] != font["style"] {
			continue
		}
		if postscript, _ := key["postscript"].(string); postscript != "" && font["postscript"] != nil &&
			font["postscript"] != "" && font["postscript"] != postscript {
			continue
		}
		weight, _ := face["fontWeight"].(int32)
		switch face["fontStyle"] {
		case "NORMAL", "ITALIC", "OBLIQUE":
			if weight > 0 && weight <= 1000 {
				return nil
			}
		}
	}
	return fmt.Errorf("实例排版字段 fontName (%q %q) 与保存字形的 fontMetaData 不匹配", font["family"], font["style"])
}

// CheckOccurrenceHyperlink 检查文字链接覆盖。空记录清除链接，链接目标本身不改变字形或画笔。
func CheckOccurrenceHyperlink(link map[string]any) error {
	for field, value := range link {
		switch field {
		case "url":
			if _, ok := value.(string); ok {
				continue
			}
		case "guid":
			guid, _ := value.(map[string]any)
			_, session := guid["sessionID"].(uint32)
			_, local := guid["localID"].(uint32)
			if session && local {
				continue
			}
		case "openInNewTab":
			if _, ok := value.(bool); ok {
				continue
			}
		}
		return fmt.Errorf("实例文字的 hyperlink.%s 无效", field)
	}
	return nil
}

// RecordedFontFace 使用源字体元数据，缺失时从字体样式名解析字重和斜体。
func RecordedFontFace(family, name string, derived map[string]any) (int, bool) {
	metadata, _ := derived["fontMetaData"].([]any)
	for _, item := range metadata {
		face, _ := item.(map[string]any)
		key, _ := face["key"].(map[string]any)
		if key["family"] == family && key["style"] == name {
			if value, ok := face["fontWeight"].(int32); ok && value > 0 && value <= 1000 {
				return int(value), face["fontStyle"] == "ITALIC" || face["fontStyle"] == "OBLIQUE"
			}
		}
	}
	_, weight, italic := namedFontWeight(name)
	if weight == 0 {
		weight = 400
	}
	return weight, italic
}

// An optical-size prefix is part of the chosen face in source names such as
// "9pt Regular". It survives numeric weight changes independently of slant.
func namedFontWeight(name string) (prefix string, weight int, italic bool) {
	if first, rest, found := strings.Cut(name, " "); found && strings.HasSuffix(first, "pt") {
		if optical, err := strconv.ParseFloat(strings.TrimSuffix(first, "pt"), 32); err == nil && optical > 0 {
			prefix, name = first+" ", rest
		}
	}
	name = strings.ToLower(name)
	italic = strings.Contains(name, "italic") || strings.Contains(name, "oblique")
	switch strings.NewReplacer("italic", "", "oblique", "", " ", "", "-", "").Replace(name) {
	case "thin":
		weight = 100
	case "extralight", "ultralight":
		weight = 200
	case "light":
		weight = 300
	case "regular", "normal":
		weight = 400
	case "":
		if italic {
			weight = 400
		}
	case "medium":
		weight = 500
	case "semibold", "demibold":
		weight = 600
	case "bold":
		weight = 700
	case "extrabold", "ultrabold":
		weight = 800
	case "black", "heavy":
		weight = 900
	}
	return prefix, weight, italic
}

func applyFontWeight(node *Node, weight float32) bool {
	prefix, saved, italic := namedFontWeight(node.FontStyle)
	if saved == 0 || !finite(weight) || weight < 100 || weight > 900 || float32(int(weight/100)*100) != weight {
		return false
	}
	if float32(saved) == weight {
		return true
	}
	names := [...]string{"", "Thin", "ExtraLight", "Light", "Regular", "Medium", "SemiBold", "Bold", "ExtraBold", "Black"}
	node.FontPostScript = ""
	node.FontStyle = prefix + names[int(weight)/100]
	if italic {
		node.FontStyle += " Italic"
	}
	return true
}

// replaceTextStyleIDs 保留最长共同前后缀。替换取首个被替换字符的样式；插入取左侧，开头取右侧。
func replaceTextStyleIDs(old, next string, ids []any) []any {
	if len(ids) == 0 || old == next {
		return ids
	}
	before := utf16.Encode([]rune(old))
	after := utf16.Encode([]rune(next))
	at := func(i int) any {
		if i < len(ids) {
			return ids[i]
		}
		return uint32(0)
	}
	start := 0
	for start < len(before) && start < len(after) && before[start] == after[start] {
		start++
	}
	if start != 0 && start < len(before) && utf16.IsSurrogate(rune(before[start])) &&
		before[start] >= 0xdc00 {
		start--
	}
	end := 0
	for end < len(before)-start && end < len(after)-start &&
		before[len(before)-1-end] == after[len(after)-1-end] {
		end++
	}
	if end != 0 && before[len(before)-end] >= 0xdc00 && before[len(before)-end] <= 0xdfff {
		end--
	}
	styleAt := start
	if start == len(before)-end && start != 0 {
		styleAt--
	}
	style := at(styleAt)
	result := make([]any, len(after))
	for index := range result {
		switch {
		case index < start:
			result[index] = at(index)
		case index >= len(after)-end:
			result[index] = at(index + len(before) - len(after))
		default:
			result[index] = style
		}
	}
	for len(result) != 0 && result[len(result)-1] == uint32(0) {
		result = result[:len(result)-1]
	}
	return result
}

// HasTextRuns 报告原记录是否包含需要按字符处理的样式。
func HasTextRuns(data map[string]any) bool {
	rows, _ := data["styleOverrideTable"].([]any)
	ids, _ := data["characterStyleIDs"].([]any)
	return len(rows) != 0 || slices.ContainsFunc(ids, func(id any) bool { return id != uint32(0) })
}

// CheckNativeTextRuns 验证分段文字的段落和图层外观。
func (d *Document) CheckNativeTextRuns(ctx context.Context, node Node, source, derived map[string]any) error {
	if (node.ParagraphIndent != 0 || node.ParagraphSpacing != 0) &&
		!node.HasHangingList(source) && !LiveList(source, derived) {
		return errors.New("分段文字的段落间距或缩进需要额外排版能力")
	}
	return d.checkNativeTextRunFields(ctx, node, source, derived)
}

// CheckPlacedTextRuns 验证保存的放置文字。组件分段赋值和段落度量需要匹配的基线。
func (d *Document) CheckPlacedTextRuns(ctx context.Context, node Node, source, derived map[string]any, propertyText bool) error {
	if !finite(node.ParagraphIndent) || !finite(node.ParagraphSpacing) || node.ParagraphSpacing < 0 {
		return errors.New("实例文字的段落间距或缩进无效")
	}
	if node.Text != "" && (propertyText || node.ParagraphIndent != 0 || node.ParagraphSpacing != 0) {
		check := checkPlacedTextBaselines
		if !HasTextRuns(source) {
			check = checkPlainPlacedBaselines
		}
		if err := check(node.Text, derived); err != nil {
			return err
		}
	}
	return d.checkNativeTextRunFields(ctx, node, source, derived)
}

func (d *Document) checkNativeTextRunFields(ctx context.Context, node Node, source, derived map[string]any) error {
	if LiveList(source, derived) {
		if _, err := LiveParagraphs(node, source); err != nil {
			return err
		}
	} else if node.HasHangingList(source) && node.TextFormat.Truncate {
		if _, err := archivedTruncatedListMarkers(node, source, derived); err != nil {
			return err
		}
	} else if hasSourceTextList(source) {
		if _, err := archivedListMarkers(node.Text, source, derived); err != nil {
			return err
		}
	} else {
		lines, _ := source["lines"].([]any)
		for _, item := range lines {
			line, _ := item.(map[string]any)
			if err := checkComponentTextLine(line); err != nil {
				return err
			}
		}
	}
	for _, field := range []string{"blockquotes", "mentionBoxes", "fallbackFonts"} {
		a, _ := source[field].([]any)
		b, _ := derived[field].([]any)
		if len(a) != 0 || len(b) != 0 {
			return fmt.Errorf("分段文字的 %q 需要额外排版能力", field)
		}
	}
	return d.VisitFields(ctx, node.ID, func(field *kiwi.Field, raw []byte) error {
		switch field.Name {
		case "vectorData", "strokeGeometry", "fillGeometry", "textPathStart", "textPathData":
			// 已转为普通文字的原路径可带独立描边；排版使用新的字符范围。
			if node.Kind == "TEXT" && node.HasStrokeWidth() {
				paths, err := d.Geometry(ctx, node.ID, true)
				if err != nil || len(paths) != 0 {
					return err
				}
			}
			return fmt.Errorf("分段文字的 %q 需要额外路径绘制能力", field.Name)
		case "leadingTrim", "textDecorationStyle", "textUnderlineOffset",
			"textDecorationThickness", "detachOpticalSizeFromFontSize", "fontVariations",
			"textDecorationFillPaints", "textDecorationSkipInk":
			value, err := field.DecodeValue(ctx, raw, 1024)
			if err != nil {
				return err
			}
			if field.Name == "leadingTrim" && value == "NONE" {
				return nil
			}
			return checkTextRunFields(map[string]any{field.Name: value}, false, len(textOutlineRecords(node.Text, derived, true)) != 0)
		default:
			return nil
		}
	})
}

// TextRunPaints 解析分段的画笔，保留图层或实例的颜色变量作用域。
func (r *StyleResolver) TextRunPaints(ctx context.Context, id ID, styles map[uint32]TextRunStyle,
	base, strokes []Paint, scope *VariableScope) (map[uint32]Paint, error) {
	for _, stroke := range strokes {
		if stroke.Visible && stroke.Opacity > 0 && !stroke.Bound {
			if err := CheckStrokePaint(stroke); err != nil {
				return nil, err
			}
		}
	}
	resolve := func(p Paint) (Paint, error) {
		if !p.Bound {
			return p, nil
		}
		if scope == nil {
			resolver, err := r.Variables(ctx, nil)
			if err != nil {
				return Paint{}, err
			}
			scope, err = resolver.Scope(ctx, id)
			if err != nil {
				return Paint{}, err
			}
		}
		resolved, _, err := scope.ResolvePaintColor(p)
		return resolved, err
	}
	chooseBase := func(paints []Paint) (Paint, error) {
		for _, p := range paints {
			if !p.Visible || p.Opacity <= 0 {
				continue
			}
			return resolve(p)
		}
		return Paint{}, nil
	}
	defaultPaint, err := chooseBase(base)
	if err != nil {
		return nil, err
	}
	result := make(map[uint32]Paint, len(styles))
	for _, id := range slices.Sorted(maps.Keys(styles)) {
		paint := defaultPaint
		if fills := styles[id].Fills; len(fills) != 0 {
			// 已发布画布的实时段落只把区间的首个可见纯色当作前景覆盖；
			// 渐变和图片仍继承当前图层 fill 的 shader。
			for _, fill := range fills {
				if !fill.Visible || fill.Opacity <= 0 || fill.Kind != "SOLID" {
					continue
				}
				paint, err = resolve(fill)
				if err != nil {
					return nil, fmt.Errorf("字符样式 %d: %w", id, err)
				}
				break
			}
		}
		result[id] = paint
	}
	return result, nil
}

// ErrDetachedOpticalLayout 表示当前光学字号需要原排版引擎重排。
var ErrDetachedOpticalLayout = errors.New("文字的独立光学字号缺少可用于当前内容的原始字形")

func (d *Document) checkTextRunEdit(ctx context.Context, node Node, literal bool) error {
	effective, err := NewStyleResolver(d).TextNode(ctx, node)
	if err != nil {
		return err
	}
	if err := effective.ArchivedFontLayoutError(); err != nil && len(effective.FontAxes) == 0 {
		return err
	}
	source, derived, err := d.TextData(ctx, node.ID)
	if err == nil && hasSourceTextList(source) {
		if _, err := LiveParagraphs(effective, source); err != nil {
			return err
		}
	}
	if err != nil || !HasTextRuns(source) {
		return err
	}
	if err := d.CheckNativeTextRuns(ctx, node, source, derived); err != nil {
		return err
	}
	if literal {
		refs, err := d.componentReferences(ctx, node.ID)
		if err != nil {
			return err
		}
		if slices.ContainsFunc(refs, func(ref ComponentPropertyReference) bool { return ref.Field == "TEXT_DATA" }) {
			return errors.New("组件文本属性绑定的分段文字需要保真编辑")
		}
	}
	resolver := NewStyleResolver(d)
	node, err = resolver.TextNode(ctx, node)
	if err != nil {
		return err
	}
	_, styles, err := resolver.NativeTextRuns(ctx, node, source, derived, nil)
	if err != nil {
		return err
	}
	for _, style := range styles {
		if err := style.Node.ArchivedFontLayoutError(); err != nil && len(style.Node.FontAxes) == 0 {
			return err
		}
	}
	fills, err := resolver.Paints(ctx, node.ID, false)
	if err != nil {
		return err
	}
	strokes, err := resolver.Paints(ctx, node.ID, true)
	if err != nil {
		return err
	}
	_, err = resolver.TextRunPaints(ctx, node.ID, styles, fills, strokes, nil)
	return err
}
