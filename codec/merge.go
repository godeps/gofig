package codec

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/godeps/gofig/codec/kiwi"
)

// MergeConflict 描述待人工采纳的原生 FIG 冲突及其有界纯文本摘要。
type MergeConflict struct {
	Key       string `json:"key"`
	Path      string `json:"path,omitempty"`
	NodeID    string `json:"node_id"`
	Field     string `json:"field"`
	Kind      string `json:"kind"`
	Base      string `json:"base"`
	Current   string `json:"current"`
	Candidate string `json:"candidate"`
}

type mergeInput struct {
	doc    *Document
	top    map[string][]byte
	nodes  map[ID]map[string][]byte
	digest [sha256.Size]byte
	layout *mergeZIP
}

// MergeArchives 比较或合并三个原生 FIG 文件。choices 使用冲突键指定 current 或 candidate。
// 未解决冲突或验证失败时不写入 output。调用方应在写入成功后再发布文件。
func MergeArchives(ctx context.Context, base, current, candidate *Archive, choices map[string]string, output io.Writer) ([]MergeConflict, error) {
	inputs := [3]*mergeInput{}
	for i, archive := range []*Archive{base, current, candidate} {
		input, err := loadMergeInput(ctx, archive)
		if err != nil {
			return nil, fmt.Errorf("FIG %s: %w", [...]string{"base", "current", "candidate"}[i], err)
		}
		inputs[i] = input
	}
	b, c, n := inputs[0], inputs[1], inputs[2]
	for _, input := range inputs {
		if err := validateMergeReferences(ctx, b, input); err != nil {
			return nil, err
		}
		if edge, cycle, err := mergeComponentCycle(ctx, input); err != nil {
			return nil, err
		} else if cycle {
			return nil, fmt.Errorf("FIG 图层 %s 引用组件 %s 形成循环", edge.instance, edge.target)
		}
	}
	plan := mergePlan{choices: choices, inputs: inputs}
	var selected *mergeInput
	var records [][]byte
	var blobTable []byte
	switch {
	case c.equal(n), b.equal(n):
		selected = c
	case b.equal(c):
		selected = n
	default:
		reason, err := mergeFallback(ctx, b, c, n)
		if err != nil {
			return nil, err
		}
		if reason == "" {
			var ok bool
			blobTable, ok, err = mergeBlobTable(ctx, b, c, n)
			if err != nil {
				return nil, err
			}
			if !ok {
				reason = "blob_dependencies"
			}
		}
		var componentEdge mergeComponentEdge
		if reason == "" {
			var cycle bool
			componentEdge, cycle, err = mergeComponentCycle(ctx, c, n)
			if err != nil {
				return nil, err
			}
			if cycle {
				reason = "component_graph"
			}
		}
		if reason == "" {
			records, reason, err = plan.mergeRecords(ctx)
			if err != nil {
				return nil, err
			}
		}
		if reason != "" {
			conflict := MergeConflict{Field: "document", Kind: reason,
				Base: b.summary(), Current: c.summary(), Candidate: n.summary()}
			plan.describeFallback(ctx, &conflict)
			if reason == "component_graph" {
				id := componentEdge.instance
				conflict.NodeID, conflict.Path = id.String(), mergePath(componentEdge.source.doc, id)
				summary := func(input *mergeInput) string {
					return mergeNativeFields(ctx, input, id, "symbolData") +
						fmt.Sprintf(" · symbolData.symbolID · component %s → %s", componentEdge.from, componentEdge.target)
				}
				conflict.Base, conflict.Current, conflict.Candidate = summary(b), summary(c), summary(n)
			}
			if err := plan.describeResourceFallback(ctx, &conflict); err != nil {
				return nil, err
			}
			switch plan.choose(conflict) {
			case "current":
				selected = c
			case "candidate":
				selected = n
			}
		}
	}
	if plan.used != len(choices) || plan.invalid {
		return nil, errors.New("FIG 合并选项无效、已过期或没有对应冲突")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(plan.pending) != 0 {
		return plan.pending, nil
	}
	if selected != nil {
		if output == nil {
			return nil, nil
		}
		archive := selected.doc.archive
		_, err := io.Copy(contextWriter{ctx, output}, io.NewSectionReader(archive.source, 0, archive.size))
		return nil, err
	}
	return nil, writeMergedFIG(ctx, c, b, records, blobTable, inputs, output)
}

func loadMergeInput(ctx context.Context, archive *Archive) (*mergeInput, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if archive == nil || archive.source == nil {
		return nil, errors.New("缺少 FIG 归档")
	}
	doc, err := OpenDocument(ctx, archive)
	if err != nil {
		return nil, err
	}
	for _, id := range doc.order {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		node := doc.nodeRef(id)
		if id != doc.root && (!node.HasParent || doc.nodeRef(node.Parent) == nil) {
			return nil, fmt.Errorf("FIG 图层 %s 缺少父级", id)
		}
		if node.Kind == "CANVAS" && node.Parent != doc.root {
			return nil, fmt.Errorf("FIG 页面 %s 的父级无效", id)
		}
	}
	if archive.zip != nil {
		for _, member := range archive.zip.File {
			if member != archive.canvas {
				if err := verifyZipMember(ctx, member); err != nil {
					return nil, err
				}
			}
		}
	}
	input := &mergeInput{doc: doc, top: make(map[string][]byte), nodes: make(map[ID]map[string][]byte, doc.NodeCount())}
	hasher := sha256.New()
	if _, err := io.Copy(hasher, contextReader{ctx, io.NewSectionReader(archive.source, 0, archive.size)}); err != nil {
		return nil, err
	}
	hasher.Sum(input.digest[:0])
	input.layout, err = inspectMergeZIP(ctx, archive)
	if err != nil {
		return nil, err
	}
	index := 0
	err = doc.message.ScanRecordArray(ctx, doc.canvas.Data, "nodeChanges", func(_ *kiwi.Definition, _ []byte, fields []kiwi.EncodedField) error {
		values := make(map[string][]byte, len(fields))
		for _, item := range fields {
			if err := mergeCapture(values, item.Field, item.Data); err != nil {
				return err
			}
		}
		recordIndex := index
		index++
		if raw := values["guid"]; raw != nil {
			id, err := readID(ctx, doc.node.Field("guid"), raw)
			if err != nil {
				return err
			}
			if node := doc.nodeRef(id); node != nil && node.recordIndex == recordIndex {
				input.nodes[id] = values
			}
		}
		return nil
	}, func(field *kiwi.Field, raw []byte) error {
		return mergeCapture(input.top, field, raw)
	})
	return input, err
}

func mergeRawFieldsEqual(a, b map[string][]byte) bool {
	return maps.EqualFunc(a, b, bytes.Equal)
}

func mergeCapture(values map[string][]byte, field *kiwi.Field, raw []byte) error {
	if _, exists := values[field.Name]; exists {
		return fmt.Errorf("Kiwi 字段 %q 重复", field.Name)
	}
	values[field.Name] = raw
	return nil
}

func (a *mergeInput) sameEnvelope(b *mergeInput) bool {
	return a.layout != nil && b.layout != nil && a.layout.fingerprint == b.layout.fingerprint
}

func (a *mergeInput) sameFormat(b *mergeInput) bool {
	x, y := a.doc.canvas, b.doc.canvas
	return x.Kind == y.Kind && x.Version == y.Version && bytes.Equal(x.Schema, y.Schema)
}

func (a *mergeInput) sameRecords(b *mergeInput) bool {
	if len(a.doc.records) != len(b.doc.records) || !slices.Equal(a.doc.order, b.doc.order) {
		return false
	}
	next := 0
	for i, raw := range a.doc.records {
		if next < len(a.doc.order) && a.doc.nodeRef(a.doc.order[next]).recordIndex == i {
			id := a.doc.order[next]
			next++
			if b.doc.nodeRef(id).recordIndex != i {
				return false
			}
		} else if !bytes.Equal(raw, b.doc.records[i]) {
			return false
		}
	}
	return true
}

func (a *mergeInput) equal(b *mergeInput) bool {
	if a.digest == b.digest {
		return true
	}
	return a.sameEnvelope(b) && a.sameFormat(b) &&
		slices.EqualFunc(a.doc.canvas.extraChunks, b.doc.canvas.extraChunks, bytes.Equal) &&
		maps.EqualFunc(a.top, b.top, bytes.Equal) && a.sameRecords(b) &&
		maps.EqualFunc(a.nodes, b.nodes, mergeRawFieldsEqual)
}

func (a *mergeInput) summary() string {
	return fmt.Sprintf("%s v%d · %d nodes · sha256:%x", a.doc.canvas.Kind, a.doc.canvas.Version, len(a.nodes), a.digest[:8])
}

// 编辑器正常保存会重新生成 ZIP 头。只接受用基线归档重写该侧画布后能逐字节复现的差异。
func (a *mergeInput) acceptsEnvelope(ctx context.Context, side *mergeInput) (bool, error) {
	if a.sameEnvelope(side) {
		return true, nil
	}
	if a.layout == nil {
		return false, nil
	}
	digest := sha256.New()
	if err := a.doc.archive.WriteCanvas(ctx, digest, side.doc.canvas); err != nil {
		return false, err
	}
	return bytes.Equal(digest.Sum(nil), side.digest[:]), nil
}

func mergeFallback(ctx context.Context, b, c, n *mergeInput) (string, error) {
	switch {
	case !b.sameFormat(c) || !b.sameFormat(n) || b.doc.canvas.Kind != Design:
		return "canvas_format", nil
	case len(b.doc.canvas.extraChunks)+len(c.doc.canvas.extraChunks)+len(n.doc.canvas.extraChunks) != 0:
		return "opaque_canvas_chunks", nil
	case !sameMergeMetadata(b.top, c.top) || !sameMergeMetadata(b.top, n.top):
		return "document_metadata", nil
	}
	for _, side := range []*mergeInput{c, n} {
		ok, err := b.acceptsEnvelope(ctx, side)
		if err != nil {
			return "", err
		}
		if !ok {
			return "archive_metadata_or_assets", nil
		}
	}
	return "", nil
}

func sameMergeMetadata(base, side map[string][]byte) bool {
	for _, name := range mergeFieldNames(base, side) {
		if name != "blobs" && !bytes.Equal(base[name], side[name]) {
			return false
		}
	}
	return true
}

func safeMergeNode(ctx context.Context, doc *Document, id ID, base, side map[string][]byte) (string, error) {
	for _, name := range mergeFieldNames(base, side) {
		if bytes.Equal(base[name], side[name]) {
			continue
		}
		switch name {
		case "guid", "phase", "type":
			return "node_structure", nil
		case "transform":
			parent, err := mergeParent(ctx, doc, side["parentIndex"])
			if err != nil {
				return "", err
			}
			if doc.nodeRef(id).Parent == parent {
				return "opaque_field_dependencies", nil
			}
		case "parentIndex", "name", "visible", "locked", "opacity", "textData", "derivedTextData":
		case "symbolData":
			ok, err := simpleMergeSymbol(ctx, doc, id, base, side)
			if !ok || err != nil {
				return "component_dependencies", err
			}
		case "componentPropAssignments", "componentPropDefs", "componentPropRefs", "derivedSymbolData":
			return "component_dependencies", nil
		default:
			return "opaque_field_dependencies", nil
		}
	}
	if equal, err := mergeTextEqual(ctx, mergeTextDefinition(doc), base["textData"], side["textData"]); err != nil {
		return "", err
	} else if equal {
		if !bytes.Equal(base["derivedTextData"], side["derivedTextData"]) {
			return "text_dependencies", nil
		}
		return "", nil
	}
	if doc.nodeRef(id).Kind != "TEXT" || side["textData"] == nil {
		return "text_dependencies", nil
	}
	if field := doc.node.Field("derivedTextData"); field != nil {
		expected, err := textFontMetadata(ctx, field.RecordDefinition(), base[field.Name])
		if err != nil {
			return "", err
		}
		if side[field.Name] != nil && !bytes.Equal(expected, side[field.Name]) {
			return "text_dependencies", nil
		}
	}
	def := mergeTextDefinition(doc)
	if def == nil {
		return "text_dependencies", nil
	}
	raw := base["textData"]
	if raw == nil {
		raw = []byte{0}
	}
	old, err := mergeRecordFields(ctx, def, raw)
	if err != nil {
		return "", err
	}
	newFields, err := mergeRecordFields(ctx, def, side["textData"])
	if err != nil {
		return "", err
	}
	if newFields["characters"] == nil {
		return "text_dependencies", nil
	}
	value, err := readScalar[string](ctx, def.Field("characters"), newFields["characters"])
	if err != nil {
		return "", err
	}
	expected, err := updateLiteralText(ctx, def, raw, value)
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "text_dependencies", nil
	}
	expectedFields, err := mergeRecordFields(ctx, def, expected)
	if err != nil {
		return "", err
	}
	if !maps.EqualFunc(expectedFields, newFields, bytes.Equal) || bytes.Equal(old["characters"], newFields["characters"]) {
		return "text_dependencies", nil
	}
	return "", nil
}

func mergeTextDefinition(doc *Document) *kiwi.Definition {
	if field := doc.node.Field("textData"); field != nil {
		return field.RecordDefinition()
	}
	return nil
}

func mergeRecordFields(ctx context.Context, def *kiwi.Definition, raw []byte) (map[string][]byte, error) {
	fields := make(map[string][]byte)
	err := def.Visit(ctx, raw, func(field *kiwi.Field, value []byte) error {
		return mergeCapture(fields, field, value)
	})
	return fields, err
}

func mergeFieldNames(a, b map[string][]byte) []string {
	names := make([]string, 0, len(a)+len(b))
	for name := range a {
		names = append(names, name)
	}
	for name := range b {
		if _, exists := a[name]; !exists {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names
}

type mergePlan struct {
	inputs  [3]*mergeInput
	choices map[string]string
	pending []MergeConflict
	used    int
	invalid bool
}

func (p *mergePlan) choose(conflict MergeConflict) string {
	digest := sha256.New()
	for _, input := range p.inputs {
		digest.Write(input.digest[:])
	}
	io.WriteString(digest, conflict.NodeID+"/"+conflict.Field)
	conflict.Key = fmt.Sprintf("%x", digest.Sum(nil))
	if choice, exists := p.choices[conflict.Key]; exists {
		p.used++
		if choice == "current" || choice == "candidate" {
			return choice
		}
		p.invalid = true
	}
	p.pending = append(p.pending, conflict)
	return ""
}

func (p *mergePlan) mergeFields(ctx context.Context, id ID) (map[string][]byte, error) {
	b, c, n := p.inputs[0], p.inputs[1], p.inputs[2]
	base, current, candidate := b.nodes[id], c.nodes[id], n.nodes[id]
	changes := make(map[string][]byte)
	for _, name := range mergeFieldNames(current, candidate) {
		if name == "derivedTextData" || name == "parentIndex" || name == "transform" {
			continue
		}
		x, y, z := base[name], current[name], candidate[name]
		equal := func(a, b map[string][]byte) (bool, error) {
			if name != "textData" {
				return bytes.Equal(a[name], b[name]), nil
			}
			if !bytes.Equal(a["derivedTextData"], b["derivedTextData"]) {
				return false, nil
			}
			return mergeTextEqual(ctx, mergeTextDefinition(c.doc), a[name], b[name])
		}
		candidateMatchesCurrent, err := equal(current, candidate)
		if err != nil {
			return nil, err
		}
		candidateMatchesBase, err := equal(base, candidate)
		if err != nil {
			return nil, err
		}
		if candidateMatchesCurrent || candidateMatchesBase {
			continue
		}
		currentMatchesBase, err := equal(base, current)
		if err != nil {
			return nil, err
		}
		kind := "field"
		field := name
		if name == "symbolData" {
			kind, field = "component_dependencies", "symbolData.symbolID"
		}
		if !currentMatchesBase && p.choose(MergeConflict{
			Path: mergePath(c.doc, id), NodeID: id.String(), Field: field, Kind: kind,
			Base:      mergeValueSummary(ctx, c.doc.node.Field(name), x),
			Current:   mergeValueSummary(ctx, c.doc.node.Field(name), y),
			Candidate: mergeValueSummary(ctx, c.doc.node.Field(name), z),
		}) != "candidate" {
			continue
		}
		changes[name] = z
		if name == "textData" {
			if c.doc.node.Field("derivedTextData") != nil {
				changes["derivedTextData"] = candidate["derivedTextData"]
			}
		}
	}
	return changes, nil
}

func mergeValueSummary(ctx context.Context, field *kiwi.Field, raw []byte) string {
	if raw == nil {
		return "(absent)"
	}
	if field.Name == "symbolData" {
		if def := field.RecordDefinition(); def != nil && def.Field("symbolID") != nil {
			if value, err := lookupField(ctx, def, raw, "symbolID"); err == nil && value != nil {
				if id, err := readID(ctx, def.Field("symbolID"), value); err == nil {
					return id.String()
				}
			}
		}
	}
	if field.Name == "textData" {
		if def := field.RecordDefinition(); def != nil && def.Field("characters") != nil {
			if value, err := lookupField(ctx, def, raw, "characters"); err == nil && value != nil {
				return mergeValueSummary(ctx, def.Field("characters"), value)
			}
		}
	}
	if value, err := field.Scalar(ctx, raw); err == nil {
		switch value := value.(type) {
		case string:
			return mergeQuotedString(value, 96)
		case bool, float32:
			return fmt.Sprint(value)
		}
	}
	digest := sha256.Sum256(raw)
	return fmt.Sprintf("%d bytes · sha256:%x", len(raw), digest[:8])
}

func mergeQuotedString(value string, limit int) string {
	end := len(value)
	for i := range value {
		if i >= limit {
			end = i
			break
		}
	}
	text := strconv.QuoteToASCII(value[:end])
	text = strings.NewReplacer("<", `\u003c`, ">", `\u003e`, "&", `\u0026`).Replace(text)
	if end < len(value) {
		text += "…"
	}
	return text
}

func writeMergedFIG(ctx context.Context, input, envelope *mergeInput, records [][]byte, blobTable []byte, sources [3]*mergeInput, output io.Writer) error {
	doc := input.doc
	encoded, err := doc.message.Field("nodeChanges").EncodeRecords(records)
	if err != nil {
		return err
	}
	changes := map[string][]byte{"nodeChanges": encoded}
	if !bytes.Equal(input.top["blobs"], blobTable) {
		changes["blobs"] = blobTable
	}
	data, err := doc.message.Rewrite(ctx, doc.canvas.Data, changes)
	if err != nil {
		return err
	}
	canvas := *doc.canvas
	canvas.Data = data
	payload, err := envelope.layout.stage(ctx, envelope.doc.archive, &canvas)
	if err != nil {
		return err
	}
	archive, err := OpenArchive(payload, payload.size)
	if err != nil {
		return err
	}
	reopened, err := loadMergeInput(ctx, archive)
	if err != nil {
		return err
	}
	if !envelope.sameEnvelope(reopened) || !input.sameFormat(reopened) ||
		!bytes.Equal(data, reopened.doc.canvas.Data) {
		return errors.New("重新打开后的 FIG 画布或归档内容与合并结果不符")
	}
	for _, source := range sources {
		if err := validateMergeReferences(ctx, source, reopened); err != nil {
			return err
		}
	}
	if edge, cycle, err := mergeComponentCycle(ctx, reopened); err != nil {
		return err
	} else if cycle {
		return fmt.Errorf("重开的 FIG 图层 %s 引用组件 %s 形成循环", edge.instance, edge.target)
	}
	if output == nil {
		return nil
	}
	_, err = io.Copy(contextWriter{ctx, output}, io.NewSectionReader(payload, 0, payload.size))
	return err
}
