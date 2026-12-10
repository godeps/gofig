package codec

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"unicode/utf8"
)

// ReplaceOccurrenceInlineText 写入选定放置路径的文字、字符样式和段落。
// parse 接收用于计算相对样式的继承排版。自动尺寸由 measure 计算并写入放置的派生记录。
func (d *Document) ReplaceOccurrenceInlineText(ctx context.Context, path string,
	parse func(Node) (string, []InlineTextRun, []InlineTextParagraph),
	measure func(Node, map[string]any) (Node, error),
) (string, error) {
	id, relative, err := parseOccurrenceEditPath(path)
	if err != nil {
		return "", err
	}
	target, parent, err := d.occurrenceContentTargetWithParent(ctx, id, path, OccurrenceContentChange{})
	if err != nil {
		return "", err
	}
	if err := d.CheckOccurrenceInlineTextBase(ctx, target); err != nil {
		return "", err
	}
	for _, edit := range target.Edits {
		if literal, ok := edit.TextData["characters"].(string); ok && !edit.IsDerivedRecord() {
			if err := checkInlineReplacement(literal, edit.TextData, edit.TextMetrics); err != nil {
				return "", err
			}
		} else if edit.TextData != nil {
			return "", errors.New("实例文字覆盖缺少明确的字面量")
		} else if err := checkInlineReplacement("", nil, edit.TextMetrics); err != nil {
			return "", err
		}
	}
	content, runs, paragraphs := parse(target.Layer)
	if len(content) > 1<<20 || !utf8.ValidString(content) || strings.ContainsRune(content, 0) {
		return "", errors.New("FIG 文字无效或过长")
	}
	assets := make(map[string][]byte)
	next, _, err := d.inlineReplacementData(ctx, target.Layer, content, runs, paragraphs, assets)
	if err != nil {
		return "", err
	}
	if err := checkInlineReplacement(content, next, nil); err != nil {
		return "", err
	}
	if target.HasInheritedSingleLineTruncation() && !LiveList(next, nil) {
		return "", errors.New("带单行截断的实例 Markdown 需要列表段落")
	}
	placement := target.Layer
	var geometryPath []ID
	var placedSize map[string]any
	var layout *occurrenceLayoutNode
	caches := make(map[string]*occurrenceLayoutNode)
	if occurrenceTextAutoSize(placement) {
		if parent.IsFittedGroup() {
			return "", errors.New("实例子层的覆盖需要重排父容器")
		}
		if measure == nil {
			return "", errors.New("实例 Markdown 自动尺寸需要原生文字排版")
		}
		input := placement
		input.Text = content
		measured, err := measure(input, next)
		if err != nil {
			return "", err
		}
		if !finite(measured.Width) || !finite(measured.Height) || measured.Width < 0 || measured.Height <= 0 ||
			placement.TextFormat.AutoResize == "HEIGHT" && measured.Width != placement.Width {
			return "", errors.New("实例 Markdown 的测量尺寸无效")
		}
		sizeChanged := placement.Width != measured.Width || placement.Height != measured.Height
		if sizeChanged {
			placedSize = map[string]any{"x": measured.Width, "y": measured.Height}
		}
		if parent.autoLayout() && !placement.LayoutAbsolute {
			layout, err = d.occurrenceLayoutTarget(ctx, path)
			if err != nil {
				return "", err
			}
			// TS 可能保存新文字尺寸，却保留兄弟图层重排前的缓存。
			if err := d.reflowOccurrenceInlineText(ctx, layout, measured, caches); err != nil {
				return "", err
			}
			placement = layout.node
		} else if sizeChanged {
			geometryPath, err = d.instanceGeometryWritePath(ctx, id, relative)
			if err != nil {
				return "", err
			}
		}
		placement.Width, placement.Height = measured.Width, measured.Height
	}
	field := d.node.Field("textData")
	if field == nil || field.RecordDefinition() == nil {
		return "", errors.New("文件 schema 缺少文字数据")
	}
	raw, err := field.RecordDefinition().Build(ctx, next)
	if err != nil {
		return "", err
	}
	patch := occurrenceContentPatch{textData: raw}
	if placedSize != nil && slices.ContainsFunc(target.Edits, func(edit InstanceEdit) bool {
		return edit.Size != nil && !edit.IsDerivedRecord()
	}) {
		// TS 保存的同路径文字覆盖可能同时带有一份与派生记录一致的尺寸。
		patch.fields = map[string]any{"size": placedSize}
	}
	patched, err := d.rewriteOccurrenceContent(ctx, id, relative, patch)
	if err != nil {
		return "", err
	}
	if len(geometryPath) != 0 {
		patched, err = d.encodeDerivedInstanceGeometry(ctx, patched, geometryPath, map[string]any{"size": placedSize})
		if err != nil {
			return "", err
		}
	}
	if err := d.Edit(func(draft *Document) error {
		draft.records[draft.nodeRef(id).recordIndex] = patched
		if len(caches) != 0 {
			owner := layout.root()
			if err := draft.writeOccurrenceLayoutCaches(ctx, owner, caches); err != nil {
				return err
			}
			// 校验整个放置，防止子容器尺寸变化隐式移动未参与重排的后代。
			if err := draft.checkOccurrenceLayoutEdit(ctx, owner, layout, owner.layoutGeometry()); err != nil {
				return err
			}
		}
		result, err := draft.occurrenceAppearanceTarget(ctx, id, path)
		if err != nil {
			return err
		}
		if err := verifyOccurrenceInlineText(placement, result, next); err != nil {
			return err
		}
		draft.keepCreatedImages(assets)
		draft.edited = true
		return nil
	}); err != nil {
		return "", err
	}
	return content, nil
}

// HasInheritedSingleLineTruncation 报告放置是否继承固定文字框的单行截断。
func (o InstanceOccurrence) HasInheritedSingleLineTruncation() bool {
	f := o.Layer.TextFormat
	return o.Layer.Kind == "TEXT" && f.AutoResize == "NONE" && f.Vertical == "TOP" &&
		f.EffectiveLineLimit() == 1 && !slices.ContainsFunc(o.Edits, func(edit InstanceEdit) bool {
		_, declared := edit.Presentation["maxLines"]
		return declared
	})
}

// CheckOccurrenceInlineTextBase 检查实例文字是否可用继承的原生排版重绘。
func (d *Document) CheckOccurrenceInlineTextBase(ctx context.Context, target InstanceOccurrence) error {
	node := target.Layer
	auto := occurrenceTextAutoSize(node)
	if node.Kind != "TEXT" || !node.HasSize || !finite(node.Width) || !finite(node.Height) || node.Width < 0 || node.Height <= 0 ||
		node.Width == 0 && node.TextFormat.AutoResize != "WIDTH_AND_HEIGHT" ||
		target.Scale != 1 || !auto && node.TextFormat.AutoResize != "NONE" ||
		node.ParagraphIndent != 0 || node.ParagraphSpacing != 0 || node.ListSpacing != 0 ||
		len(target.FillOutline.Paths) != 0 || len(target.StrokeOutline.Paths) != 0 {
		return errors.New("实例 Markdown 需要可重新排版的原生文字")
	}
	if (node.TextFormat.Truncate || node.TextFormat.MaxLines != 0) && !target.HasInheritedSingleLineTruncation() {
		return errors.New("实例 Markdown 的文字截断需要继承固定文字框的单行限制")
	}
	if auto && (node.SizingError() != nil || node.SizeLimits != (SizeLimits{}) || node.TargetAspectRatio != nil) {
		return errors.New("实例 Markdown 自动尺寸需要独立且无限制的文字尺寸")
	}
	source, ok := d.Node(node.ID)
	if !ok || source.HasPropertyVariables() || source.HasFontAxes || source.DetachedOpticalSize ||
		target.literalPropertyText || target.TextChanged {
		return errors.New("实例 Markdown 需要继承未绑定的普通文字样式")
	}
	refs, err := d.componentReferences(ctx, source.ID)
	if err != nil {
		return err
	}
	if slices.ContainsFunc(refs, func(ref ComponentPropertyReference) bool { return ref.Field == "TEXT_DATA" }) {
		return errors.New("实例 Markdown 需要未绑定组件属性的文字")
	}
	for i, edit := range target.Edits {
		direction := slices.ContainsFunc(edit.PluginData, func(entry PluginDataEntry) bool {
			return entry.PluginID == "open-pencil" && entry.Key == "textDirection"
		})
		if len(edit.Typography) != 0 || len(edit.FontFeatures) != 0 || len(edit.FontFeatureTags) != 0 || edit.Hyperlink != nil || direction {
			return errors.New("实例 Markdown 需要继承主图层排版")
		}
		if auto && edit.Size != nil && !edit.IsDerivedRecord() && !matchesOccurrenceInlineTextSize(target, i) {
			return errors.New("实例 Markdown 自动尺寸需要继承主图层尺寸设置")
		}
		bindings, err := edit.PropertyVariableEntries()
		if err != nil {
			return err
		}
		for _, field := range []string{"TEXT_DATA", "FONT_FAMILY", "FONT_STYLE", "FONT_SIZE", "LINE_HEIGHT", "LETTER_SPACING"} {
			if bindings[field] != nil {
				return errors.New("实例 Markdown 需要未绑定变量的排版")
			}
		}
		if auto && (bindings["WIDTH"] != nil || bindings["HEIGHT"] != nil) {
			return errors.New("实例 Markdown 自动尺寸需要未绑定变量的宽高")
		}
	}
	styles := NewStyleResolver(d)
	style, err := styles.TextStyle(ctx, source.ID)
	if err != nil {
		return err
	}
	if style.Kind != "" {
		return errors.New("实例 Markdown 需要普通文字样式")
	}
	// 字符样式由本次 Markdown 整体替换。仍检查源文字中的不透明内容及整层排版。
	return styles.checkComponentTextSource(ctx, source, source.Text, func(data map[string]any) error {
		if CheckComponentTextData(data) == nil {
			return nil
		}
		_, derived, err := d.TextData(ctx, source.ID)
		if err != nil {
			return err
		}
		return checkInlineReplacement(source.Text, data, derived)
	})
}

// 只有同一外层放置的最后一对记录可以证明显式尺寸是该文字的快照。
func matchesOccurrenceInlineTextSize(target InstanceOccurrence, index int) bool {
	if index != len(target.Edits)-2 {
		return false
	}
	edit, cache := target.Edits[index], target.Edits[index+1]
	owner, _, _ := strings.Cut(target.Path, "/")
	_, hasLiteral := edit.TextData["characters"].(string)
	return hasLiteral && cache.IsDerivedRecord() && cache.Size != nil && *cache.Size == *edit.Size &&
		*cache.Size == [2]float32{target.Layer.Width, target.Layer.Height} &&
		cache.origin.placement == owner && slices.Equal(cache.Path, edit.Path) &&
		edit.PlacementUnits() == 1 && cache.PlacementUnits() == 1
}

func verifyOccurrenceInlineText(expected Node, after InstanceOccurrence, next map[string]any) error {
	if after.Layer.Width != expected.Width || after.Layer.Height != expected.Height || after.Layer.Transform != expected.Transform {
		return errors.New("实例 Markdown 覆盖的放置几何与测量结果不符")
	}
	for i, edit := range slices.Backward(after.Edits) {
		if edit.IsDerivedRecord() || edit.TextData == nil {
			continue
		}
		if edit.PlacementUnits() == 1 && reflect.DeepEqual(edit.TextData, next) && !slices.ContainsFunc(after.Edits[i:], func(e InstanceEdit) bool {
			return e.TextMetrics != nil
		}) {
			return nil
		}
		break
	}
	return errors.New("实例 Markdown 的覆盖或排版缓存未正确更新")
}
