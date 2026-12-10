package codec

import (
	"bytes"
	"context"
	"errors"
	"maps"
	"slices"

	"github.com/godeps/gofig/codec/kiwi"
)

// GeneratedSlotMutation 保存常规图层编辑前的投影，以便比较实际变动的源字段。
type GeneratedSlotMutation struct {
	layer  ID
	size   [2]float32
	fields map[string][]byte
}

// BeginGeneratedSlotMutation 记录临时图层的编辑前状态。
func (d *Document) BeginGeneratedSlotMutation(ctx context.Context, layer ID) (GeneratedSlotMutation, error) {
	mutation := GeneratedSlotMutation{layer: layer, fields: make(map[string][]byte)}
	if node := d.nodeRef(layer); node != nil {
		mutation.size = [2]float32{node.Width, node.Height}
	}
	err := d.VisitFields(ctx, layer, func(field *kiwi.Field, raw []byte) error {
		switch field.Name {
		case "guid", "phase", "type", "parentIndex", "size", "transform",
			"derivedTextData", "fillGeometry", "strokeGeometry", "vectorData":
			// 投影的身份、路径和字形缓存不能写回原文档。
		default:
			mutation.fields[field.Name] = raw
		}
		return nil
	})
	return mutation, err
}

// ApplyGeneratedSlotMutation 将普通图层编辑的结果应用到其 FigJam 原生模板槽。
func (d *Document) ApplyGeneratedSlotMutation(
	ctx context.Context, owner ID, slot uint32, projection *Document, before GeneratedSlotMutation,
) (bool, error) {
	host := d.nodeRef(owner)
	child := projection.nodeRef(before.layer)
	if host == nil || !host.IsGeneratedFrame() || child == nil || child.Parent != owner {
		return false, errors.New("FIG 生成图层的宿主或编辑投影无效")
	}
	after, err := projection.BeginGeneratedSlotMutation(ctx, before.layer)
	if err != nil {
		return false, err
	}
	changed := make(map[string]any)
	for name, raw := range after.fields {
		if bytes.Equal(before.fields[name], raw) {
			continue
		}
		value, err := d.node.Field(name).DecodeValue(ctx, raw, 4_000_000)
		if err != nil {
			return false, err
		}
		changed[name] = value
	}
	for name := range before.fields {
		if _, ok := after.fields[name]; !ok {
			changed[name] = nil
		}
	}
	saved, session := make(map[string]any), make(map[string]any)
	for name, value := range changed {
		if generatedAuthoredField(host.Kind, slot, name) {
			saved[name] = value
		} else {
			session[name] = value
		}
	}
	var size map[string]any
	if child.Kind == "TEXT" && host.Kind != "SHAPE_WITH_TEXT" {
		switch child.TextFormat.AutoResize {
		case "NONE":
			// 固定大小的文本更改后，沿用当前用于排版的尺寸。
			if len(saved) != 0 || before.size[0] != child.Width || before.size[1] != child.Height {
				size = encodeGeneratedSize(child)
			}
		case "HEIGHT":
			if host.Kind == "CONNECTOR" && (before.size[0] != child.Width || len(saved) != 0) {
				size = encodeGeneratedSize(child)
			}
		}
	}
	if len(saved) != 0 || size != nil {
		if err := d.patchGeneratedSlot(ctx, host, slot, saved, size); err != nil {
			return false, err
		}
	}
	if len(session) != 0 {
		if d.generatedAppearance == nil {
			d.generatedAppearance = make(map[ID]map[uint32]map[string]any)
		}
		slots := maps.Clone(d.generatedAppearance[owner])
		if slots == nil {
			slots = make(map[uint32]map[string]any)
		}
		appearance := maps.Clone(slots[slot])
		if appearance == nil {
			appearance = make(map[string]any, len(session))
		}
		maps.Copy(appearance, session)
		slots[slot] = appearance
		d.generatedAppearance[owner] = slots
	}
	return len(changed) != 0 || size != nil, nil
}

// 对照 TS node-change/generated 的各槽编码器及 serializeTextProps 的文字字段。
func generatedAuthoredField(kind string, slot uint32, name string) bool {
	if kind == "CONNECTOR" {
		switch slot {
		case 0: // 连接线
			switch name {
			case "strokePaints", "strokeWeight", "cornerRadius", "dashPattern":
				return true
			}
			return false
		case 2: // 标签底板
			return name == "visible" || name == "fillPaints" || name == "cornerRadius"
		}
	}
	switch name {
	case "textAutoResize", "textTruncation", "maxLines":
		return kind != "SHAPE_WITH_TEXT"
	case "visible", "fillPaints", "textData", "fontName", "fontSize",
		"fontVariations", "detachOpticalSizeFromFontSize", "fontVariantCommonLigatures",
		"fontVariantContextualLigatures", "fontVersion", "emojiImageSet",
		"textAlignHorizontal", "textAlignVertical", "textCase", "leadingTrim", "lineHeight",
		"letterSpacing", "paragraphIndent", "paragraphSpacing", "textDecoration",
		"textDecorationStyle", "textDecorationThickness", "textUnderlineOffset",
		"textDecorationFillPaints", "textDecorationSkipInk":
		return true
	}
	return false
}

func encodeGeneratedSize(node *Node) map[string]any {
	return map[string]any{"x": node.Width, "y": node.Height}
}

func (d *Document) patchGeneratedSlot(
	ctx context.Context, host *Node, slot uint32, changes map[string]any, size map[string]any,
) error {
	const name = "nodeGenerationData"
	field := d.node.Field(name)
	if field == nil {
		return errors.New("FIG 文件缺少生成图层字段")
	}
	raw, err := lookupField(ctx, d.node, d.records[host.recordIndex], name)
	if err != nil {
		return err
	}
	if raw == nil {
		return errors.New("FIG 生成图层缺少源字段")
	}
	value, err := field.DecodeValue(ctx, raw, 4_000_000)
	if err != nil {
		return err
	}
	source, _ := value.(map[string]any)
	entries, _ := source["overrides"].([]any)
	for _, item := range slices.Backward(entries) {
		entry, _ := item.(map[string]any)
		key, ok := generatedSlotKey(entry)
		if !ok || key != slot {
			continue
		}
		for name, value := range changes {
			if value == nil {
				delete(entry, name)
			} else {
				entry[name] = value
			}
		}
		updates := map[string]any{name: source}
		if size != nil || generatedLayoutChanged(changes) {
			if err := d.patchGeneratedDerived(ctx, host, slot, size, updates); err != nil {
				return err
			}
		}
		return d.patchFields(ctx, host, updates)
	}
	return errors.New("FIG 生成图层缺少对应的源槽")
}

// 清除受影响的布局缓存，保留同宿主的其他槽与文档资源。
func (d *Document) patchGeneratedDerived(
	ctx context.Context, host *Node, slot uint32, size, updates map[string]any,
) error {
	const name = "derivedImmutableFrameData"
	field := d.node.Field(name)
	if field == nil {
		if size != nil {
			return errors.New("FIG 文件缺少生成布局字段")
		}
		return nil
	}
	raw, err := lookupField(ctx, d.node, d.records[host.recordIndex], name)
	if err != nil {
		return err
	}
	if raw == nil && size == nil {
		return nil
	}
	derived := map[string]any{"version": uint32(1)}
	if raw != nil {
		value, err := field.DecodeValue(ctx, raw, 4_000_000)
		if err != nil {
			return err
		}
		derived, _ = value.(map[string]any)
	}
	entries, _ := derived["overrides"].([]any)
	entries = slices.DeleteFunc(entries, func(item any) bool {
		entry, _ := item.(map[string]any)
		key, ok := generatedSlotKey(entry)
		if !ok {
			return false
		}
		if host.Kind == "CONNECTOR" && slot == 1 {
			// 标签尺寸会使底板和线路上的缺口一起变化。
			return key <= 2
		}
		return key == slot
	})
	if size != nil {
		entry := figJamSlot(slot)
		entry["size"] = size
		entries = append(entries, entry)
	}
	if len(entries) == 0 {
		updates[name] = nil
		if d.node.Field(name+"Version") != nil {
			updates[name+"Version"] = nil
		}
		return nil
	}
	derived["overrides"] = entries
	updates[name] = derived
	return nil
}

func generatedLayoutChanged(changes map[string]any) bool {
	for name := range changes {
		switch name {
		case "fillPaints", "strokePaints", "visible":
		default:
			return true
		}
	}
	return false
}
