package prepare

import (
	"context"
	"fmt"
	"maps"
	"reflect"

	figcodec "github.com/godeps/gofig/codec"
	"github.com/godeps/gofig/codec/kiwi"
)

func hasVisibilityAssignment(layer map[string]any, bindings map[figcodec.ID]figcodec.ComponentPropertyValue) bool {
	refs, _ := layer["componentPropertyReferences"].([]map[string]string)
	for _, ref := range refs {
		id, err := figcodec.ParseID(ref["propertyId"])
		property := bindings[id]
		if err == nil && ref["field"] == "VISIBLE" && property.Assigned && property.Visible != nil {
			return true
		}
	}
	return false
}

func (p *sceneProjection) assignedSlotContent(
	layer map[string]any,
	bindings map[figcodec.ID]figcodec.ComponentPropertyValue,
) (*figcodec.ID, error) {
	refs, _ := layer["componentPropertyReferences"].([]map[string]string)
	var content *figcodec.ID
	for _, ref := range refs {
		if ref["field"] != "SLOT_CONTENT" {
			continue
		}
		id, err := figcodec.ParseID(ref["propertyId"])
		if err != nil {
			return nil, err
		}
		property, found := bindings[id]
		if !found || !property.Slot || property.SlotContent == nil {
			continue
		}
		if content != nil && *content != *property.SlotContent {
			return nil, fmt.Errorf("%w: 图层引用多个插槽内容", ErrUnsupported)
		}
		selected := *property.SlotContent
		content = &selected
	}
	if content != nil {
		if _, found := p.document.Node(*content); !found {
			if p.nativeOnly {
				return nil, fmt.Errorf("%w: 插槽内容框 %s 不存在", ErrUnsupported, *content)
			}
			p.diagnostics++
			return nil, nil
		}
	}
	return content, nil
}

// 源稿删除了内部内容框时，审阅器保留组件默认内容，实例不再声明这次赋值。
func (p *sceneProjection) removeMissingSlotAssignments(layer map[string]any, bindings map[figcodec.ID]figcodec.ComponentPropertyValue) {
	assignments, _ := layer["componentPropertyAssignments"].(map[string]string)
	if len(assignments) == 0 {
		return
	}
	var filtered map[string]string
	for id, property := range bindings {
		if property.SlotContent == nil {
			continue
		}
		if _, found := p.document.Node(*property.SlotContent); found {
			continue
		}
		if filtered == nil {
			filtered = maps.Clone(assignments)
		}
		delete(filtered, id.String())
	}
	if filtered != nil {
		layer["componentPropertyAssignments"] = filtered
	}
}

func (p *sceneProjection) instanceProperties(ctx context.Context, instance, definition figcodec.ID,
	override []any) (map[figcodec.ID]figcodec.ComponentPropertyValue, error) {
	bindings, err := p.definitionResolver().InstancePropertyBindings(ctx, instance, definition, override)
	return bindings, prepareDefinitionError(err)
}

// A repeated placement can rebind a text property to the same visible characters.
// Its character styles still come from the winning binding, separately from a layer-wide link.
type componentTextBinding struct {
	rebound   bool
	hyperlink map[string]any
}

func (p *sceneProjection) applyInstanceProperties(ctx context.Context, layer map[string]any, node *figcodec.Node,
	root figcodec.ID, bindings map[figcodec.ID]figcodec.ComponentPropertyValue, swapResolved bool, placed componentTextBinding) (bool, error) {
	if len(bindings) == 0 {
		return false, nil
	}
	var textBound bool
	refs, _ := layer["componentPropertyReferences"].([]map[string]string)
	for _, ref := range refs {
		id, err := figcodec.ParseID(ref["propertyId"])
		if err != nil {
			return textBound, err
		}
		property, ok := bindings[id]
		if !ok {
			continue
		}
		field := ref["field"]
		if p.nativeBlock == "" {
			nativeRef := figcodec.ComponentPropertyReference{ID: id, Field: sourcePropertyField(field)}
			if field == "TEXT" && property.Text != nil && figcodec.RequiresPlacedTextDrawing(property.TextData) {
				// 字符级属性必须使用该实例真实放置时的文字和字形，源节点里的默认缓存可能属于另一份文案。
				if err := p.checkPlacedDrawing(ctx, root, fmt.Sprintf("图层 %s 的分段组件文字", node.ID)); err != nil {
					return textBound, err
				}
			} else if err := nativeRef.CheckNativeValue(property); err != nil {
				p.nativeBlock = fmt.Sprintf("图层 %s 的%s", node.ID, err)
			}
		}
		switch field {
		case "VISIBLE":
			if property.Visible != nil {
				layer["visible"] = *property.Visible
				node.Visible = *property.Visible
			}
		case "TEXT":
			if property.Text == nil {
				continue
			}
			textBound = true
			if err := p.checkPropertyTextSource(ctx, root, layer, *node, *property.Text); err != nil {
				return textBound, err
			}
			data, hyperlink := property.TextData, placed.hyperlink
			table := textStyleTable(data)
			lines, _ := data["lines"].([]any)
			paragraphs := textParagraphs(lines, table)
			rebind := placed.rebound && property.Assigned
			if layer["text"] == *property.Text && len(table) == 0 && len(paragraphs) == 0 && !rebind {
				continue
			}
			if rebind && p.document != nil {
				// Materialized text already includes its previous owner's assignments. Merge
				// the new binding with the actual source record in the same order as FIG.
				var err error
				data, hyperlink, err = p.reboundTextData(ctx, node.ID, property, hyperlink)
				if err != nil {
					return textBound, err
				}
				table = textStyleTable(data)
				lines, _ = data["lines"].([]any)
				paragraphs = textParagraphs(lines, table)
			}
			node.Text = *property.Text
			runs, err := p.projectTextRuns(ctx, *node, map[string]any{"hyperlink": hyperlink}, data, nil, table)
			if err != nil {
				return textBound, err
			}
			if rebind && layer["text"] == node.Text && sameBoundTextRanges(layer["styleRuns"], runs) && sameBoundTextRanges(layer["textParagraphs"], paragraphs) {
				continue
			}
			layer["text"] = node.Text
			clearPreparedTextMetrics(layer)
			layer["styleRuns"] = append([]map[string]any{}, runs...)
			layer["textParagraphs"] = paragraphs
		case "INSTANCE_SWAP":
			if property.Symbol != nil && !swapResolved && layer["componentId"] != property.Symbol.String() {
				return textBound, fmt.Errorf("%w: 组件属性 %s 的替换目标与实例不符", ErrUnsupported, id)
			}
		case "SLOT_CONTENT":
			if !property.Slot || property.Symbol != nil {
				return textBound, fmt.Errorf("%w: 组件属性 %s 需要替换插槽内容", ErrUnsupported, id)
			}
		}
	}
	return textBound, nil
}

func sameBoundTextRanges(previous any, next []map[string]any) bool {
	switch old := previous.(type) {
	case nil:
		return len(next) == 0
	case []any:
		return len(old) == 0 && len(next) == 0
	case []map[string]any:
		return len(old) == 0 && len(next) == 0 || reflect.DeepEqual(old, next)
	default:
		return false
	}
}

func (p *sceneProjection) reboundTextData(ctx context.Context, id figcodec.ID, binding figcodec.ComponentPropertyValue,
	hyperlink map[string]any) (map[string]any, map[string]any, error) {
	if source, ok := p.document.Node(id); ok && source.Text != *binding.Text && binding.TextData["lines"] != nil && hyperlink != nil {
		// A new string with explicit paragraphs inherits no source character ranges.
		return binding.TextData, hyperlink, nil
	}
	var authored map[string]any
	err := p.document.VisitFields(ctx, id, func(field *kiwi.Field, bytes []byte) error {
		if field.Name != "textData" && (field.Name != "hyperlink" || hyperlink != nil) {
			return nil
		}
		value, err := field.DecodeValue(ctx, bytes, 1<<20)
		if field.Name == "textData" {
			authored, _ = value.(map[string]any)
		} else {
			hyperlink, _ = value.(map[string]any)
		}
		return err
	})
	if err != nil {
		return nil, nil, err
	}
	if authored == nil {
		authored = make(map[string]any)
	}
	if original, _ := authored["characters"].(string); original != *binding.Text {
		delete(authored, "characterStyleIDs")
		delete(authored, "styleOverrideTable")
	}
	maps.Copy(authored, binding.TextData)
	authored["characters"] = *binding.Text
	return authored, hyperlink, nil
}

func (p *sceneProjection) checkPropertyTextSource(ctx context.Context, root figcodec.ID, layer map[string]any, source figcodec.Node, text string) error {
	if p.nativeBlock != "" || p.document == nil {
		return nil
	}
	// 合成图层的 componentId 保留了真实源文字图层的 ID。
	if id, _ := layer["componentId"].(string); id != "" {
		if sourceID, err := figcodec.ParseID(id); err == nil {
			if original, found := p.document.Node(sourceID); found {
				source = original
			}
		}
	}
	if p.styles == nil {
		p.styles = figcodec.NewStyleResolver(p.document)
	}
	if source.DetachedOpticalSize && source.Text != text {
		return p.checkPlacedDrawing(ctx, root, fmt.Sprintf("图层 %s 的独立光学字号换字", source.ID))
	}
	if err := p.styles.CheckComponentTextSource(ctx, source, text); err != nil {
		return p.checkPlacedDrawing(ctx, root, fmt.Sprintf("图层 %s 的%s", source.ID, err))
	}
	return nil
}

func sourcePropertyField(field string) string {
	switch field {
	case "TEXT":
		return "TEXT_DATA"
	case "INSTANCE_SWAP":
		return "OVERRIDDEN_SYMBOL_ID"
	case "SLOT_CONTENT":
		return "SLOT_CONTENT_ID"
	}
	return field
}
