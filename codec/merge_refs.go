package codec

import (
	"bytes"
	"context"
	"fmt"

	"github.com/godeps/gofig/codec/kiwi"
)

// validateMergeReferences 校验已知的本地依赖。原生文件也允许外部组件和外部图像引用。
func validateMergeReferences(ctx context.Context, base, input *mergeInput) error {
	doc := input.doc
	for _, id := range doc.order {
		if err := ctx.Err(); err != nil {
			return err
		}
		node := doc.nodeRef(id)
		if node.HasSymbol {
			original, target := base.doc.nodeRef(node.MainSymbol), doc.nodeRef(node.MainSymbol)
			if original != nil && (target == nil || original.Kind == "SYMBOL" && target.Kind != original.Kind) ||
				target != nil && node.Kind == "INSTANCE" && target.Kind != "SYMBOL" {
				return fmt.Errorf("FIG 图层 %s 引用失效的本地组件 %s", id, node.MainSymbol)
			}
		}
		err := visitMergeResources(ctx, input, id, func(field string, index uint32) error {
			if uint64(index) >= uint64(len(doc.blobs)) {
				return fmt.Errorf("FIG 图层 %s 的 %s 引用不存在的 Blob %d", id, field, index)
			}
			return nil
		}, func(field, hash string) error {
			member := "images/" + hash
			if doc.archive.members[member] == nil && base.doc.archive.members[member] != nil {
				return fmt.Errorf("FIG 图层 %s 的 %s 引用已删除的本地图像 %s", id, field, hash)
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// visitMergeResources 读取已知图层字段中的本地图像哈希和 Blob 索引。
func visitMergeResources(ctx context.Context, input *mergeInput, id ID, blob func(string, uint32) error, image func(string, string) error) error {
	doc := input.doc
	fields := input.nodes[id]
	checkBlob := func(parent string) func(*kiwi.Field, []byte) error {
		return func(field *kiwi.Field, raw []byte) error {
			if field.Name != "commandsBlob" && field.Name != "vectorNetworkBlob" && field.Name != "dataBlob" {
				return nil
			}
			index, err := readScalar[uint32](ctx, field, raw)
			if err != nil {
				return err
			}
			return blob(parent+"."+field.Name, index)
		}
	}
	if raw := fields["vectorData"]; raw != nil {
		if err := visitRecord(ctx, doc.node.Field("vectorData"), raw, checkBlob("vectorData")); err != nil {
			return err
		}
	}
	for _, name := range [...]string{"fillGeometry", "strokeGeometry"} {
		if raw := fields[name]; raw != nil {
			err := doc.node.Field(name).VisitRecords(ctx, raw, func(def *kiwi.Definition, raw []byte) error {
				return def.Visit(ctx, raw, checkBlob(name))
			})
			if err != nil {
				return err
			}
		}
	}
	for _, name := range [...]string{"fillPaints", "strokePaints", "backgroundPaints"} {
		raw := fields[name]
		if raw == nil {
			continue
		}
		err := doc.node.Field(name).VisitRecords(ctx, raw, func(def *kiwi.Definition, raw []byte) error {
			return def.Visit(ctx, raw, func(field *kiwi.Field, raw []byte) error {
				if field.Name != "image" && field.Name != "imageThumbnail" && field.Name != "animatedImage" {
					return nil
				}
				path := name + "." + field.Name
				hash, err := readImageHash(ctx, field, raw)
				if err != nil {
					return err
				}
				if hash != "" {
					if err := image(path+".hash", hash); err != nil {
						return err
					}
				}
				return visitRecord(ctx, field, raw, checkBlob(path))
			})
		})
		if err != nil {
			return err
		}
	}
	return nil
}

func (p *mergePlan) describeResourceFallback(ctx context.Context, conflict *MergeConflict) error {
	if conflict.Kind != "blob_dependencies" && conflict.Kind != "archive_metadata_or_assets" {
		return nil
	}
	b := p.inputs[0]
	// 比较具体引用目标，只有无法定位到图层的资源变化保留文档摘要。
	for _, source := range p.inputs {
		for _, id := range source.doc.order {
			var field, target string
			var details [3]string
			err := visitMergeResources(ctx, source, id, func(path string, index uint32) error {
				if conflict.Kind != "blob_dependencies" || field != "" {
					return nil
				}
				var before []byte
				if uint64(index) < uint64(len(b.doc.blobs)) {
					before = b.doc.blobs[index]
				}
				var different bool
				for i, input := range p.inputs {
					details[i] = "(absent)"
					if uint64(index) < uint64(len(input.doc.blobs)) {
						value := input.doc.blobs[index]
						details[i] = fmt.Sprintf("%d bytes", len(value))
						different = different || !bytes.Equal(before, value)
					} else {
						different = different || uint64(index) < uint64(len(b.doc.blobs))
					}
				}
				if different {
					field, target = path, fmt.Sprintf("Blob %d", index)
				}
				return nil
			}, func(path, hash string) error {
				if conflict.Kind != "archive_metadata_or_assets" || field != "" {
					return nil
				}
				member := "images/" + hash
				before := b.doc.archive.members[member]
				var different bool
				for i, input := range p.inputs {
					file := input.doc.archive.members[member]
					details[i] = "(absent)"
					if file != nil {
						details[i] = fmt.Sprintf("%d bytes · CRC32 %08x", file.UncompressedSize64, file.CRC32)
					}
					different = different || (before == nil) != (file == nil) ||
						before != nil && file != nil && (before.CRC32 != file.CRC32 || before.UncompressedSize64 != file.UncompressedSize64)
				}
				if different {
					field, target = path, "image "+hash
				}
				return nil
			})
			if err != nil {
				return err
			}
			if field != "" {
				conflict.NodeID, conflict.Path = id.String(), mergePath(source.doc, id)
				// Field 表明选择仍作用于完整版本，原生依赖字段记录在摘要里。
				summary := func(i int) string {
					return fmt.Sprintf("%s · %s → %s · %s", mergeLocation(p.inputs[i], id), field, target, details[i])
				}
				conflict.Base, conflict.Current, conflict.Candidate = summary(0), summary(1), summary(2)
				return nil
			}
		}
	}
	return nil
}

// mergeTextEqual 只归一化已知文字记录的字段顺序，保留原有编码供写回。
func mergeTextEqual(ctx context.Context, def *kiwi.Definition, left, right []byte) (bool, error) {
	if bytes.Equal(left, right) {
		return true, nil
	}
	if def == nil || left == nil || right == nil {
		return false, nil
	}
	a, err := mergeRecordFields(ctx, def, left)
	if err != nil {
		return false, err
	}
	b, err := mergeRecordFields(ctx, def, right)
	if err != nil {
		return false, err
	}
	return mergeRawFieldsEqual(a, b), nil
}

// simpleMergeSymbol 只允许改指已知本地组件的直接引用，覆盖层与派生数据需要一起解释。
func simpleMergeSymbol(ctx context.Context, doc *Document, id ID, base, side map[string][]byte) (bool, error) {
	if doc.nodeRef(id).Kind != "INSTANCE" {
		return false, nil
	}
	def := doc.node.Field("symbolData").RecordDefinition()
	if def == nil || def.Field("symbolID") == nil {
		return false, nil
	}
	for _, fields := range []map[string][]byte{base, side} {
		for _, name := range []string{"derivedSymbolData", "componentPropAssignments", "componentPropRefs", "overriddenSymbolID"} {
			if fields[name] != nil {
				return false, nil
			}
		}
		raw := fields["symbolData"]
		if raw == nil {
			return false, nil
		}
		values, err := mergeRecordFields(ctx, def, raw)
		if err != nil {
			return false, err
		}
		if len(values) != 1 || values["symbolID"] == nil {
			return false, nil
		}
		target, err := readID(ctx, def.Field("symbolID"), values["symbolID"])
		if err != nil {
			return false, err
		}
		if node := doc.nodeRef(target); node == nil || node.Kind != "SYMBOL" {
			return false, nil
		}
	}
	return true, nil
}

// mergeBlobTable 只接受逐条原生记录保留的追加。不同追加不能共享原索引空间。
func mergeBlobTable(ctx context.Context, base, current, candidate *mergeInput) ([]byte, bool, error) {
	b, c, n := base.top["blobs"], current.top["blobs"], candidate.top["blobs"]
	var result []byte
	switch {
	case bytes.Equal(c, n), bytes.Equal(b, n):
		result = c
	case bytes.Equal(b, c):
		result = n
	default:
		return nil, false, nil
	}
	if bytes.Equal(b, result) {
		return result, true, nil
	}
	field := base.doc.message.Field("blobs")
	if field == nil || result == nil {
		return nil, false, nil
	}
	var before [][]byte
	if b != nil {
		if err := field.VisitRecords(ctx, b, func(_ *kiwi.Definition, raw []byte) error {
			before = append(before, raw)
			return nil
		}); err != nil {
			return nil, false, err
		}
	}
	index, prefix := 0, true
	err := field.VisitRecords(ctx, result, func(_ *kiwi.Definition, raw []byte) error {
		if index < len(before) && !bytes.Equal(before[index], raw) {
			prefix = false
		}
		index++
		return nil
	})
	return result, prefix && index >= len(before), err
}

type mergeComponentEdge struct {
	from, target, instance ID
	source                 *mergeInput
}

// mergeComponentCycle 检查本地组件嵌套。外部组件不参加本地图的回路判断。
func mergeComponentCycle(ctx context.Context, inputs ...*mergeInput) (mergeComponentEdge, bool, error) {
	graph := make(map[ID][]mergeComponentEdge)
	var order []ID
	for _, input := range inputs {
		doc := input.doc
		for _, id := range doc.order {
			if err := ctx.Err(); err != nil {
				return mergeComponentEdge{}, false, err
			}
			node := doc.nodeRef(id)
			if !node.HasSymbol || node.Kind != "INSTANCE" {
				continue
			}
			target := doc.nodeRef(node.MainSymbol)
			if target == nil || target.Kind != "SYMBOL" {
				continue
			}
			for parent := doc.nodeRef(node.Parent); parent != nil; parent = doc.nodeRef(parent.Parent) {
				if parent.Kind == "SYMBOL" {
					if graph[parent.ID] == nil {
						order = append(order, parent.ID)
					}
					graph[parent.ID] = append(graph[parent.ID], mergeComponentEdge{parent.ID, target.ID, id, input})
					break
				}
				if !parent.HasParent {
					break
				}
			}
		}
	}
	type visit struct {
		id   ID
		next int
	}
	status := make(map[ID]uint8, len(graph))
	for _, id := range order {
		if status[id] != 0 {
			continue
		}
		status[id] = 1
		stack := []visit{{id: id}}
		for len(stack) > 0 {
			if err := ctx.Err(); err != nil {
				return mergeComponentEdge{}, false, err
			}
			last := &stack[len(stack)-1]
			edges := graph[last.id]
			if last.next == len(edges) {
				status[last.id] = 2
				stack = stack[:len(stack)-1]
				continue
			}
			edge := edges[last.next]
			last.next++
			switch status[edge.target] {
			case 0:
				status[edge.target] = 1
				stack = append(stack, visit{id: edge.target})
			case 1:
				return edge, true, nil
			}
		}
	}
	return mergeComponentEdge{}, false, nil
}
