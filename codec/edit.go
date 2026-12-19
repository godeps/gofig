package codec

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/godeps/gofig/codec/kiwi"
)

// Edit 提交一组编辑。回调失败则保留编辑前的文档。
func (d *Document) Edit(apply func(*Document) error) error {
	return d.edit(apply, false)
}

func (d *Document) edit(apply func(*Document) error, detached bool) error {
	draft := *d
	draft.records = slices.Clone(d.records)
	draft.order = slices.Clone(d.order)
	draft.pages = slices.Clone(d.pages)
	draft.connectorIDs = slices.Clone(d.connectorIDs)
	draft.nodes = maps.Clone(d.nodes)
	draft.sharedNodes = d.nodes
	draft.assets = maps.Clone(d.assets)
	draft.dirtyBooleans = maps.Clone(d.dirtyBooleans)
	draft.generatedAppearance = maps.Clone(d.generatedAppearance)
	if detached {
		// 快照在本次调用后仍可能与源文档同时存在。
		for id, node := range draft.nodes {
			if node != nil {
				draft.mutableNode(id)
			}
		}
	}
	if err := apply(&draft); err != nil {
		return err
	}
	draft.sharedNodes = d.sharedNodes
	*d = draft
	return nil
}

// mutableNode 在当前事务第一次改写该图层前复制它。原始编码通过替换切片项写入。
func (d *Document) mutableNode(id ID) *Node {
	node := d.nodeRef(id)
	if node == nil || d.sharedNodes == nil || d.sharedNodes[id] != node {
		return node
	}
	copy := *node
	copy.Children = slices.Clone(node.Children)
	d.nodes[id] = &copy
	return &copy
}

// Rename 修改一个图层的名称，保留其余字段的原始编码。
func (d *Document) Rename(ctx context.Context, id ID, name string) error {
	node := d.mutableNode(id)
	if node == nil {
		return fmt.Errorf("FIG 图层不存在: %s", id)
	}
	if !utf8.ValidString(name) || len(name) > 4096 {
		return errors.New("FIG 图层名称无效或超出长度")
	}
	if node.Name == name {
		return nil
	}
	field := d.node.Field("name")
	if field == nil {
		return errors.New("文件 schema 不支持修改图层名称")
	}
	encoded, err := field.EncodeValue(ctx, name)
	if err != nil {
		return err
	}
	patched, err := d.node.Rewrite(ctx, d.records[node.recordIndex], map[string][]byte{"name": encoded})
	if err != nil {
		return err
	}
	d.records[node.recordIndex] = patched
	d.edited = true
	node.Name = name
	return nil
}

// SetText 修改原文，并在替换跨度之外保留源 UTF-16 字符样式。
func (d *Document) SetText(ctx context.Context, id ID, content string) error {
	node := d.mutableNode(id)
	if node != nil && node.Kind == "TEXT_PATH" {
		return errors.New("路径文字需要额外保真编辑能力")
	}
	if node == nil || node.Kind != "TEXT" {
		return fmt.Errorf("文字图层不存在: %s", id)
	}
	replacement, err := d.unbindProperties(ctx, node, "TEXT_DATA")
	if err != nil || node.Text == content && len(replacement) == 0 {
		return err
	}
	if len(content) > 1<<20 || !utf8.ValidString(content) || strings.ContainsRune(content, 0) {
		return errors.New("FIG 文字无效或过长")
	}
	if err := d.checkTextRunEdit(ctx, *node, true); err != nil {
		return err
	}
	textField := d.node.Field("textData")
	if textField == nil || textField.RecordDefinition() == nil {
		return errors.New("文件 schema 不支持修改该文字图层")
	}
	raw := d.records[node.recordIndex]
	textData, err := lookupField(ctx, d.node, raw, "textData")
	if err != nil {
		return err
	}
	textDef := textField.RecordDefinition()
	if textData == nil {
		textData = []byte{0}
	}
	patchedText, err := updateLiteralText(ctx, textDef, textData, content)
	if err != nil {
		return err
	}
	replacement["textData"] = patchedText
	if err := d.invalidateTextLayout(ctx, raw, replacement); err != nil {
		return err
	}
	patched, err := d.node.Rewrite(ctx, raw, replacement)
	if err != nil {
		return err
	}
	if err := d.checkPlacedBooleanEdits(ctx, d.nodeRef(node.Parent)); err != nil {
		return err
	}
	d.records[node.recordIndex] = patched
	d.edited = true
	node.Text = content
	d.invalidateBooleansAbove(node)
	return nil
}

func lookupField(ctx context.Context, def *kiwi.Definition, raw []byte, name string) ([]byte, error) {
	var result []byte
	err := def.Visit(ctx, raw, func(field *kiwi.Field, value []byte) error {
		if field.Name == name {
			if result != nil {
				return fmt.Errorf("待编辑的 Kiwi 字段 %q 不唯一", name)
			}
			result = value
		}
		return nil
	})
	return result, err
}

func updateLiteralText(ctx context.Context, def *kiwi.Definition, raw []byte, content string) ([]byte, error) {
	var source string
	data := make(map[string]any)
	err := def.Visit(ctx, raw, func(field *kiwi.Field, encoded []byte) error {
		switch field.Name {
		case "characters":
			var err error
			source, err = readScalar[string](ctx, field, encoded)
			return err
		case "characterStyleIDs", "styleOverrideTable":
			value, err := field.DecodeValue(ctx, encoded, 1<<20)
			data[field.Name] = value
			return err
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	table := TextStyleTable(data)
	if err := validateTextStyleIDs(source, data, table); err != nil {
		return nil, err
	}
	for _, row := range table {
		if err := checkNativeTextRun(row); err != nil {
			return nil, err
		}
	}
	characters := def.Field("characters")
	if characters == nil {
		return nil, errors.New("文件 schema 缺少文字内容字段")
	}
	encoded, err := characters.EncodeValue(ctx, content)
	if err != nil {
		return nil, err
	}
	change := map[string][]byte{"characters": encoded}
	err = def.Visit(ctx, raw, func(field *kiwi.Field, value []byte) error {
		switch field.Name {
		case "characterStyleIDs":
			ids, _ := data[field.Name].([]any)
			ids = replaceTextStyleIDs(source, content, ids)
			if len(ids) == 0 {
				change[field.Name] = nil
				return nil
			}
			change[field.Name], err = field.EncodeValue(ctx, ids)
			return err
		case "lines":
			if content == source {
				return nil
			}
			if err := field.VisitRecords(ctx, value, func(def *kiwi.Definition, raw []byte) error {
				return validatePlainTextLine(ctx, def, raw)
			}); err != nil {
				return err
			}
			if n := strings.Count(content, "\n"); n != strings.Count(source, "\n") {
				lines := make([]any, n+1)
				plain := map[string]any{"lineType": "PLAIN"}
				for i := range lines {
					lines[i] = plain
				}
				change[field.Name], err = field.EncodeValue(ctx, lines)
				return err
			}
		case "blockquotes", "mentionBoxes", "fallbackFonts":
			value, err := field.DecodeValue(ctx, value, 1<<20)
			if err != nil {
				return err
			}
			if items, _ := value.([]any); len(items) != 0 {
				return fmt.Errorf("文字字段 %q 需要保真编辑", field.Name)
			}
		case "layoutSize", "baselines", "glyphs", "decorations",
			"hyperlinkBoxes", "truncationStartIndex", "truncatedHeight", "logicalIndexToCharacterOffsetMap",
			"derivedLines", "minContentHeight":
			change[field.Name] = nil
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return def.Rewrite(ctx, raw, change)
}

func (d *Document) invalidateTextLayout(ctx context.Context, raw []byte, updates map[string][]byte) error {
	field := d.node.Field("derivedTextData")
	if field == nil {
		return nil
	}
	derived, err := lookupField(ctx, d.node, raw, field.Name)
	if err != nil {
		return err
	}
	updates[field.Name], err = textFontMetadata(ctx, field.RecordDefinition(), derived)
	return err
}

// 字体元数据描述字体本身，可以在字形位置与装饰几何被清除之后继续使用。
func textFontMetadata(ctx context.Context, def *kiwi.Definition, raw []byte) ([]byte, error) {
	if raw == nil || def == nil {
		return nil, nil
	}
	var original []byte
	err := def.Visit(ctx, raw, func(field *kiwi.Field, raw []byte) error {
		if field.Name == "fontMetaData" {
			original = raw
		}
		return nil
	})
	if err != nil || original == nil {
		return nil, err
	}
	return def.Rewrite(ctx, []byte{0}, map[string][]byte{"fontMetaData": original})
}

func validatePlainTextLine(ctx context.Context, def *kiwi.Definition, raw []byte) error {
	return def.Visit(ctx, raw, func(field *kiwi.Field, raw []byte) error {
		value, err := field.DecodeValue(ctx, raw, 16)
		if err != nil {
			return err
		}
		return checkComponentTextLine(map[string]any{field.Name: value})
	})
}

// Write 写出独立文件。未编辑的文档从原始输入复制。
func (d *Document) Write(ctx context.Context, output io.Writer) error {
	if !d.edited {
		if d.archive.sourceCanvas != nil {
			return d.archive.WriteCanvas(ctx, output, d.canvas)
		}
		_, err := io.Copy(contextWriter{ctx, output}, io.NewSectionReader(d.archive.source, 0, d.archive.size))
		return err
	}
	resolved, err := d.ResolvedBooleanEdits(ctx)
	if err != nil {
		return err
	}
	return resolved.writeEdited(ctx, output)
}

func (d *Document) writeEdited(ctx context.Context, output io.Writer) error {
	if len(d.canvas.Data) >= 64<<20 || d.pagedSource {
		return d.writeEditedStream(ctx, output)
	}
	field := d.message.Field("nodeChanges")
	encoded, err := field.EncodeRecords(d.records)
	if err != nil {
		return err
	}
	changes := map[string][]byte{"nodeChanges": encoded}
	if len(d.blobs) > d.sourceBlobCount {
		records, err := d.appendedBlobRecords(ctx)
		if err != nil {
			return err
		}
		changes["blobs"], err = d.message.Field("blobs").EncodeRecords(records)
		if err != nil {
			return err
		}
	}
	data, err := d.message.Rewrite(ctx, d.canvas.Data, changes)
	if err != nil {
		return err
	}
	canvas := *d.canvas
	canvas.Data = data
	return d.archive.writeArchive(ctx, output, &canvas, d.assets)
}

func (d *Document) appendedBlobRecords(ctx context.Context) ([][]byte, error) {
	field := d.message.Field("blobs")
	if field == nil {
		return nil, errors.New("FIG schema 不支持新增路径 Blob")
	}
	original, err := lookupField(ctx, d.message, d.canvas.Data, "blobs")
	if err != nil {
		return nil, err
	}
	records := make([][]byte, 0, len(d.blobs))
	if original != nil {
		if err := field.VisitRecords(ctx, original, func(_ *kiwi.Definition, raw []byte) error {
			records = append(records, raw)
			return nil
		}); err != nil {
			return nil, err
		}
	}
	if len(records) != d.sourceBlobCount {
		return nil, errors.New("FIG 源 Blob 序号在编辑期间发生变化")
	}
	var additions []any
	for _, blob := range d.blobs[d.sourceBlobCount:] {
		additions = append(additions, map[string]any{"bytes": blob})
	}
	encoded, err := field.EncodeValue(ctx, additions)
	if err != nil {
		return nil, err
	}
	if err := field.VisitRecords(ctx, encoded, func(_ *kiwi.Definition, raw []byte) error {
		records = append(records, raw)
		return nil
	}); err != nil {
		return nil, err
	}
	return records, nil
}
