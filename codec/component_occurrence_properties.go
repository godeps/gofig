package codec

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/godeps/gofig/codec/kiwi"
)

type occurrenceProperty struct {
	value ComponentPropertyValue
	level int // -1 是默认值，0 是本实例，较大的值来自更外层的声明。
}

func (w *occurrenceWalk) instanceProperties(ctx context.Context, instance, definition ID,
	root InstanceEdit, outer []occurrenceContext) (map[ID]occurrenceProperty, error) {
	defaults, err := w.definitions.componentDefaults(ctx, definition, nil)
	if err != nil {
		return nil, err
	}
	var bindings map[ID]occurrenceProperty
	set := func(id ID, value ComponentPropertyValue, level int) {
		if bindings == nil {
			bindings = make(map[ID]occurrenceProperty)
		}
		bindings[id] = occurrenceProperty{value: value, level: level}
	}
	for id, value := range defaults {
		set(id, value, -1)
	}
	assign := func(rows []any, level int) error {
		if err := CheckComponentPropertyAssignments(rows); err != nil {
			return err
		}
		for id, value := range ComponentPropertyAssignments(rows) {
			set(id, value, level)
		}
		return nil
	}
	local, err := w.document.instanceAssignments(ctx, instance)
	if err != nil {
		return nil, err
	}
	if err := assign(local, 0); err != nil {
		return nil, err
	}
	if err := assign(root.ComponentAssignments, 0); err != nil {
		return nil, err
	}
	for i, scope := range outer {
		if scope.scope == nil {
			continue
		}
		edit := scope.scope.geometry.Overrides[scope.prefix+instance.String()]
		if err := assign(edit.ComponentAssignments, i+1); err != nil {
			return nil, err
		}
	}
	return bindings, nil
}

type occurrenceProperties struct {
	visible, text occurrenceProperty
	slot          *ID
}

func (w *occurrenceWalk) layerProperties(ctx context.Context, source Node, scopes []occurrenceContext) (occurrenceProperties, error) {
	result := occurrenceProperties{visible: occurrenceProperty{level: -1}, text: occurrenceProperty{level: -1}}
	refs, err := w.document.componentReferences(ctx, source.ID)
	if err != nil {
		return result, err
	}
	for _, ref := range refs {
		if err := ref.CheckNative(source.Kind); err != nil {
			return result, err
		}
		if len(scopes) == 0 {
			continue
		}
		property, found := scopes[0].properties[ref.ID]
		if !found {
			continue // 无绑定值时保留源图层，行为与 TS 导入器一致。
		}
		if ref.Field != "TEXT_DATA" || property.value.Text == nil || !RequiresPlacedTextDrawing(property.value.TextData) {
			if err := ref.CheckNativeValue(property.value); err != nil {
				return result, err
			}
		}
		switch ref.Field {
		case "SLOT_CONTENT_ID":
			if next := property.value.SlotContent; next != nil {
				if result.slot != nil && *next != *result.slot {
					return result, fmt.Errorf("图层 %s 引用多个插槽内容框", source.ID)
				}
				result.slot = next
			}
		case "VISIBLE":
			result.visible = property
		case "TEXT_DATA":
			result.text = property
		}
	}
	return result, nil
}

// CheckNativeValue 检查活动引用的值类型和原生排版支持。
func (ref ComponentPropertyReference) CheckNativeValue(value ComponentPropertyValue) error {
	switch ref.Field {
	case "SLOT_CONTENT_ID":
		if value.Slot {
			return nil
		}
	case "VISIBLE":
		if value.Visible != nil {
			return nil
		}
	case "TEXT_DATA":
		if value.Text != nil {
			return CheckComponentTextData(value.TextData)
		}
	case "OVERRIDDEN_SYMBOL_ID":
		if value.Symbol != nil {
			return nil
		}
	}
	return fmt.Errorf("组件属性 %s 的 %q 值无效", ref.ID, ref.Field)
}

func (o *InstanceOccurrence) applyPropertyVisibility(property occurrenceProperty) {
	if property.value.Visible != nil {
		o.Layer.Visible = *property.value.Visible
		o.literalVisible = true
	}
}

func (property *occurrenceProperty) applyTextOverride(edit *InstanceEdit, level int) error {
	if edit.TextData == nil {
		return nil
	}
	if err := CheckComponentTextData(edit.TextData); err != nil && !hasSourceTextList(edit.TextData) {
		return err
	}
	literal, ok := edit.TextData["characters"].(string)
	if !ok {
		return fmt.Errorf("组件文字覆盖缺少字符")
	}
	if level >= property.level {
		property.value.Text = &literal
		property.value.TextData = edit.TextData
		property.level = level
	}
	edit.TextData = nil
	return nil
}

func (o *InstanceOccurrence) applyPropertyText(ctx context.Context, styles *StyleResolver, source Node,
	property occurrenceProperty, cacheIndex int, painting bool) error {
	if property.value.Text == nil {
		return nil
	}
	o.literalPropertyText = true
	text := *property.value.Text
	var metrics map[string]any
	if cacheIndex >= 0 {
		metrics = o.Edits[cacheIndex].TextMetrics
	}
	usePlacement := func() {
		o.Layer.Text, o.PropertyTextData = text, property.value.TextData
		for i := range o.Edits {
			if i != cacheIndex {
				o.Edits[i].TextMetrics = nil
			}
		}
	}
	sourceText, placementMetrics := NativeTextIndexes(text, property.value.TextData, metrics)
	if RequiresPlacedTextDrawing(sourceText) {
		// A hidden ancestor has already been resolved with the actual variable
		// scope. Keep the assignment and its source ranges, without borrowing
		// an old glyph cache for characters that cannot currently paint.
		if (!painting || !o.Layer.Visible && o.literalVisible) && metrics == nil && !hasSourceTextList(sourceText) {
			if err := checkHiddenComponentTextData(text, sourceText); err != nil {
				return err
			}
			cacheIndex = -1
			usePlacement()
			o.TextChanged = true
			return nil
		}
		if err := checkPlacedTextBaselines(text, placementMetrics); err != nil {
			return fmt.Errorf("组件分段文字缺少匹配当前赋值的放置字形: %w", err)
		}
		if hasSourceTextList(property.value.TextData) {
			if _, err := archivedListMarkers(text, sourceText, placementMetrics); err != nil {
				return err
			}
		}
		usePlacement()
		return nil
	}
	if text != o.Layer.Text && len(o.FillOutline.Paths) == 0 && len(o.StrokeOutline.Paths) == 0 {
		// 此记录来自赋值所处的放置路径。改动字符的编辑会在写回时移除该路径缓存。
		// 其他级别和主组件的排版不能作为当前放置的字形。
		glyphs, _ := metrics["glyphs"].([]any)
		if len(glyphs) != 0 && checkPlainPlacedBaselines(text, placementMetrics) == nil {
			usePlacement()
			return nil
		}
	}
	if text == o.Layer.Text {
		// 组件属性未改变字符时，原稿的分段样式和保存字形仍然有效。
		return nil
	}
	if err := styles.CheckComponentTextSource(ctx, source, text); err != nil {
		return err
	}
	if text != source.Text {
		if len(o.FillOutline.Paths) != 0 || len(o.StrokeOutline.Paths) != 0 {
			return fmt.Errorf("组件文字含不能用于新字符的实例轮廓")
		}
		o.Layer.Text = text
		o.TextChanged = true
		// 派生文字缓存属于旧字符，不能用来恢复字形或样式。
		for i := range o.Edits {
			o.Edits[i].TextMetrics = nil
		}
	}
	return nil
}

func checkHiddenComponentTextData(text string, data map[string]any) error {
	fields := maps.Clone(data)
	delete(fields, "styleOverrideTable")
	delete(fields, "characterStyleIDs")
	if err := CheckComponentTextData(fields); err != nil {
		return err
	}
	styles := TextStyleTable(data)
	if err := validateTextStyleIDs(text, data, styles); err != nil {
		return err
	}
	for _, style := range styles {
		if err := checkNativeTextRun(style); err != nil {
			return err
		}
	}
	return nil
}

// CheckComponentTextData 检查保存的属性值和显式覆盖是否可以按单一样式重新排版。
func CheckComponentTextData(data map[string]any) error {
	for field, value := range data {
		switch field {
		case "characters", "layoutVersion", "layoutSize", "baselines", "glyphs", "decorations", "fontMetaData",
			"truncationStartIndex", "truncatedHeight", "logicalIndexToCharacterOffsetMap", "derivedLines", "minContentHeight":
			// 这些是字面量或可以丢弃的排版缓存。
		case "styleOverrideTable", "hyperlinkBoxes", "mentionBoxes", "blockquotes", "fallbackFonts":
			if rows, _ := value.([]any); len(rows) != 0 {
				return fmt.Errorf("组件文字的 %q 需要保真排版", field)
			}
		case "characterStyleIDs":
			ids, _ := value.([]any)
			if slices.ContainsFunc(ids, func(id any) bool { return id != uint32(0) }) {
				return fmt.Errorf("组件文字含字符样式")
			}
		case "lines":
			lines, _ := value.([]any)
			for _, item := range lines {
				line, _ := item.(map[string]any)
				if err := checkComponentTextLine(line); err != nil {
					return err
				}
			}
		default:
			return fmt.Errorf("组件文字含未知字段 %q", field)
		}
	}
	return nil
}

func checkComponentTextLine(line map[string]any) error {
	for field, value := range line {
		switch field {
		case "lineType":
			if value == "PLAIN" {
				continue
			}
		case "isFirstLineOfList":
			if value == false {
				continue
			}
		case "styleId", "indentationLevel", "listStartOffset", "downgradeStyleId", "consistencyStyleId":
			if value == int32(0) {
				continue
			}
		case "sourceDirectionality":
			if value == "AUTO" {
				continue
			}
		case "directionality":
			// 旧稿的派生方向由原生排版器按新字符重算。
			continue
		case "directionalityIntent":
			if value == "IMPLICIT" {
				continue
			}
		}
		return fmt.Errorf("组件文字含段落样式 %q", field)
	}
	return nil
}

// CheckComponentTextSource 保证更换字符时可使用源图层的整层文字样式重新排版。
func (r *StyleResolver) CheckComponentTextSource(ctx context.Context, source Node, text string) error {
	return r.checkComponentTextSource(ctx, source, text, CheckComponentTextData)
}

func (r *StyleResolver) checkComponentTextSource(ctx context.Context, source Node, text string, checkData func(map[string]any) error) error {
	if source.Kind != "TEXT" || len(text) > 1<<20 || !utf8.ValidString(text) || strings.ContainsRune(text, 0) {
		return fmt.Errorf("组件文字图层或新字符无效")
	}
	if source.ParagraphIndent < 0 || source.ParagraphSpacing < 0 ||
		(source.ParagraphIndent != 0 || source.ParagraphSpacing != 0) && source.TextFormat.Truncate && strings.Contains(text, "\n") {
		return fmt.Errorf("组件文字段落无法保真重新排版")
	}
	return r.document.VisitFields(ctx, source.ID, func(field *kiwi.Field, raw []byte) error {
		switch field.Name {
		case "textData", "styleIdForText", "leadingTrim", "hangingList", "fontVariations",
			"detachOpticalSizeFromFontSize", "textCase", "textDecorationSkipInk":
			value, err := field.DecodeValue(ctx, raw, 65_536)
			if err != nil {
				return err
			}
			switch field.Name {
			case "textData":
				data, _ := value.(map[string]any)
				return checkData(data)
			case "styleIdForText":
				ref, _ := value.(map[string]any)
				id, found, exact, err := r.Reference(ctx, ref)
				if err != nil {
					return err
				}
				if _, declared := styleGUID(ref["guid"]); !declared && ref["assetRef"] == nil {
					return nil
				}
				if !found || !exact {
					return fmt.Errorf("组件文字缺少共享文字样式")
				}
				style, err := r.Read(ctx, id)
				if err != nil {
					return err
				}
				if style.Kind != "TEXT" || style.Node.Kind != "TEXT" || style.Linked ||
					!SupportsTextCase(style.Node.TextFormat.Case) {
					return fmt.Errorf("组件文字的共享样式需要额外排版能力")
				}
			case "leadingTrim":
				if value != "NONE" {
					return fmt.Errorf("组件文字需要垂直留白裁剪")
				}
			case "hangingList":
				if value == true {
					return fmt.Errorf("组件文字需要 %q 排版", field.Name)
				}
			case "fontVariations":
				if axes, _ := value.([]any); len(axes) != 0 {
					return fmt.Errorf("组件文字含可变字体轴")
				}
			case "textCase":
				mode, ok := value.(string)
				if !ok || !SupportsTextCase(mode) {
					return fmt.Errorf("组件文字大小写模式不受支持")
				}
			case "textDecorationSkipInk":
				if value == false && source.TextFormat.Decoration != "NONE" {
					return fmt.Errorf("组件文字需要保留装饰线笔划相交方式")
				}
			}
		}
		return nil
	})
}
