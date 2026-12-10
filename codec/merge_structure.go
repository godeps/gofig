package codec

import (
	"bytes"
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/godeps/gofig/codec/kiwi"
)

type mergePlacement struct {
	parent   ID
	position string
	present  bool
}

func placement(n *Node) mergePlacement {
	if n == nil {
		return mergePlacement{}
	}
	return mergePlacement{n.Parent, n.Position, true}
}

func sameNativePlacement(a, b *mergeInput, id ID) bool {
	return placement(a.doc.nodeRef(id)) == placement(b.doc.nodeRef(id)) &&
		bytes.Equal(a.nodes[id]["parentIndex"], b.nodes[id]["parentIndex"]) &&
		bytes.Equal(a.nodes[id]["transform"], b.nodes[id]["transform"])
}

func mergePath(d *Document, id ID) string {
	var path []string
	for node := d.nodeRef(id); node != nil; node = d.nodeRef(node.Parent) {
		path = append(path, fmt.Sprintf("%s[%s]", node.ID, mergeValueName(node.Name)))
		if !node.HasParent || len(path) == 8 {
			break
		}
	}
	slices.Reverse(path)
	return strings.Join(path, "/")
}

func mergeValueName(name string) string {
	return mergeQuotedString(name, 64)
}

func mergeLocation(input *mergeInput, id ID) string {
	node := input.doc.nodeRef(id)
	if node == nil {
		return "(absent)"
	}
	return fmt.Sprintf("%s · %s · parent %s · position %s", mergePath(input.doc, id), node.Kind, node.Parent, mergeValueName(node.Position))
}

type mergeStructuralGroup struct {
	owner   *mergeStructuralGroup
	ids     []ID
	root    ID
	related ID
	kind    string
	full    bool
}

// 按稳定 ID 聚合存在性与位置相互依赖的变更。整组选择时仍独立合并组外的普通字段。
func (p *mergePlan) structuralGroups(ids []ID) (map[ID]*mergeStructuralGroup, map[ID]mergeInsertion) {
	b, c, n := p.inputs[0], p.inputs[1], p.inputs[2]
	owners := make(map[ID]*mergeStructuralGroup)
	changed := make(map[ID]bool)
	for _, id := range ids {
		changed[id] = !sameNativePlacement(b, c, id) || !sameNativePlacement(b, n, id)
	}
	rootOf := func(g *mergeStructuralGroup) *mergeStructuralGroup {
		for g.owner != nil {
			if g.owner.owner != nil {
				g.owner = g.owner.owner
			}
			g = g.owner
		}
		return g
	}
	group := func(id ID) *mergeStructuralGroup {
		if g := owners[id]; g != nil {
			return rootOf(g)
		}
		g := &mergeStructuralGroup{root: id}
		owners[id] = g
		return g
	}
	join := func(g, h *mergeStructuralGroup) {
		if g == h {
			return
		}
		h.owner = g
		if h.kind != "" && (g.kind == "" || h.full && !g.full) {
			g.root, g.related, g.kind = h.root, h.related, h.kind
		}
		g.full = g.full || h.full
	}
	// 只以最高被删除的基线祖先为冲突根。包含移入或移出子树的图层及原生墓碑。
	for side, removed := range []*mergeInput{c, n} {
		retained := []*mergeInput{n, c}[side]
		for _, root := range b.doc.order {
			baseNode := b.doc.nodeRef(root)
			if removed.doc.nodeRef(root) != nil || removed.doc.nodeRef(baseNode.Parent) == nil {
				continue
			}
			members := mergeSubtree(b.doc, root)
			members = append(members, mergeSubtree(retained.doc, root)...)
			var g *mergeStructuralGroup
			for _, id := range members {
				if retained.nodes[id] == nil || mergeRawFieldsEqual(b.nodes[id], retained.nodes[id]) {
					continue
				}
				g = group(root)
				g.kind, g.full, g.related = "delete_subtree", true, id
				break
			}
			if g != nil {
				for _, id := range members {
					join(g, group(id))
				}
			}
		}
	}
	// 删除本地组件与新建或改指该组件的实例是一项联动选择。
	for side, removed := range []*mergeInput{c, n} {
		retained := []*mergeInput{n, c}[side]
		for _, id := range retained.doc.order {
			node := retained.doc.nodeRef(id)
			if !node.HasSymbol || retained.doc.nodeRef(node.MainSymbol) == nil || removed.doc.nodeRef(node.MainSymbol) != nil {
				continue
			}
			other := removed.doc.nodeRef(id)
			if other != nil && other.HasSymbol && other.MainSymbol == node.MainSymbol {
				continue
			}
			if b.doc.nodeRef(node.MainSymbol) == nil {
				// 新组件与实例在同一侧，只有实例存在竞争时才需绑定。
				if n.doc.nodeRef(id) == nil || c.doc.nodeRef(id) == nil || mergeRawFieldsEqual(c.nodes[id], n.nodes[id]) {
					continue
				}
			}
			g := group(node.MainSymbol)
			g.kind, g.full, g.related = "component_dependencies", true, id
			join(g, group(id))
			for _, input := range p.inputs {
				for _, child := range mergeSubtree(input.doc, node.MainSymbol) {
					join(g, group(child))
				}
			}
		}
	}
	for _, id := range ids {
		if b.nodes[id] == nil && c.nodes[id] != nil && n.nodes[id] != nil && !mergeRawFieldsEqual(c.nodes[id], n.nodes[id]) {
			g := group(id)
			if !g.full {
				g.kind, g.full = "competing_add", true
			}
			for _, input := range []*mergeInput{c, n} {
				for _, child := range mergeSubtree(input.doc, id) {
					join(g, group(child))
				}
			}
		}
	}
	type siblingEdits struct {
		ids [2][]ID
	}
	siblings := make(map[ID]*siblingEdits)
	slots := make(map[mergePlacement][2][]ID)
	occupied := make(map[mergePlacement]bool)
	insertions := make(map[ID]mergeInsertion)
	for _, input := range p.inputs {
		for _, id := range input.doc.order {
			occupied[placement(input.doc.nodeRef(id))] = true
		}
	}
	for _, id := range ids {
		if !changed[id] {
			continue
		}
		x, y, z := placement(b.doc.nodeRef(id)), placement(c.doc.nodeRef(id)), placement(n.doc.nodeRef(id))
		g := group(id)
		if !sameNativePlacement(b, c, id) && !sameNativePlacement(b, n, id) && !sameNativePlacement(c, n, id) && g.kind == "" {
			g.kind = "competing_position"
		}
		for side, pos := range []mergePlacement{y, z} {
			if !pos.present || pos == x {
				continue
			}
			doc := []*mergeInput{c, n}[side].doc
			for ancestor := doc.nodeRef(pos.parent); ancestor != nil; ancestor = doc.nodeRef(ancestor.Parent) {
				if changed[ancestor.ID] {
					join(g, group(ancestor.ID))
				}
				if !ancestor.HasParent {
					break
				}
			}
			if y != z {
				entries := slots[pos]
				entries[side] = append(entries[side], id)
				slots[pos] = entries
			}
			if x.present && x.parent == pos.parent && y != z {
				edits := siblings[pos.parent]
				if edits == nil {
					edits = &siblingEdits{}
					siblings[pos.parent] = edits
				}
				edits.ids[side] = append(edits.ids[side], id)
			}
		}
	}
	couple := func(entries [2][]ID, kind string) {
		if len(entries[0]) == 0 || len(entries[1]) == 0 {
			return
		}
		g := group(entries[0][0])
		for _, side := range entries {
			for _, id := range side {
				join(g, group(id))
			}
		}
		if g.kind == "" {
			g.kind, g.related = kind, entries[1][0]
		}
	}
	// 遍历顺序固定，确保多个相交冲突的键与摘要可重现。
	for _, id := range ids {
		if edits := siblings[id]; edits != nil {
			couple(edits.ids, "sibling_order")
		}
		for _, input := range []*mergeInput{c, n} {
			pos := placement(input.doc.nodeRef(id))
			entries := slots[pos]
			if len(entries[0]) == 1 && len(entries[1]) == 1 {
				first, second := entries[0][0], entries[1][0]
				// 仅对在各自分支独立创建并碰巧使用同一个位置的图层补一个位置。
				// 原位置的最小合法后继若已占用，就由人工选择该位置的版本。
				next := pos
				next.position += "!"
				if n.nodes[first] == nil && c.nodes[second] == nil && b.nodes[first] == nil && b.nodes[second] == nil &&
					pos.position != "" && strings.IndexFunc(pos.position, func(r rune) bool { return r < '!' || r > '~' }) < 0 &&
					!occupied[next] {
					insertions[second] = mergeInsertion{first, next.position}
					delete(slots, pos)
					continue
				}
			}
			couple(entries, "sibling_position")
			delete(slots, pos)
		}
	}
	for _, id := range ids {
		if g := owners[id]; g != nil {
			g = rootOf(g)
			owners[id] = g
			g.ids = append(g.ids, id)
		}
	}
	seen := make(map[*mergeStructuralGroup]bool)
	// 两侧在同一父子变更链上各有独占变更时，选用一侧的整条位置链，
	// 防止合法的单侧移动合成环或使被删除的父级重新被引用。
	for _, id := range ids {
		g := owners[id]
		if g == nil || g.kind != "" || len(g.ids) < 2 || seen[g] {
			continue
		}
		seen[g] = true
		var current, candidate bool
		for _, member := range g.ids {
			x, y, z := placement(b.doc.nodeRef(member)), placement(c.doc.nodeRef(member)), placement(n.doc.nodeRef(member))
			current = current || x != y && x == z
			candidate = candidate || x != z && x == y
		}
		if current && candidate {
			g.root = id
			g.kind = "interacting_hierarchy"
			for _, member := range g.ids {
				if member != id {
					g.related = member
					break
				}
			}
		}
	}
	return owners, insertions
}

func mergeSubtree(doc *Document, root ID) []ID {
	if doc.nodeRef(root) == nil {
		return nil
	}
	ids := []ID{root}
	for i := 0; i < len(ids); i++ {
		ids = append(ids, doc.nodeRef(ids[i]).Children...)
	}
	return ids
}

func mergeNativeFields(ctx context.Context, input *mergeInput, id ID, fields ...string) string {
	parts := []string{mergeLocation(input, id)}
	for _, field := range fields {
		if value := input.nodes[id][field]; value != nil {
			parts = append(parts, field+"="+mergeValueSummary(ctx, input.doc.node.Field(field), value))
		}
	}
	return strings.Join(parts, " · ")
}

func (p *mergePlan) describeFallback(ctx context.Context, conflict *MergeConflict) {
	switch conflict.Kind {
	case "component_dependencies", "opaque_field_dependencies", "text_dependencies", "node_structure":
	default:
		return
	}
	b := p.inputs[0]
	for _, id := range b.doc.order {
		for _, input := range p.inputs[1:] {
			if input.nodes[id] == nil {
				continue
			}
			reason, _ := safeMergeNode(ctx, b.doc, id, b.nodes[id], input.nodes[id])
			if reason != conflict.Kind {
				continue
			}
			fields := []string{"name"}
			for _, name := range mergeFieldNames(b.nodes[id], input.nodes[id]) {
				if !bytes.Equal(b.nodes[id][name], input.nodes[id][name]) && len(fields) < 5 {
					fields = append(fields, name)
				}
			}
			conflict.NodeID, conflict.Path = id.String(), mergePath(b.doc, id)
			conflict.Base = mergeNativeFields(ctx, b, id, fields...)
			conflict.Current = mergeNativeFields(ctx, p.inputs[1], id, fields...)
			conflict.Candidate = mergeNativeFields(ctx, p.inputs[2], id, fields...)
			return
		}
	}
}

func (p *mergePlan) mergeRecords(ctx context.Context) ([][]byte, string, error) {
	b, c, n := p.inputs[0], p.inputs[1], p.inputs[2]
	all := make(map[ID]bool)
	var ids []ID
	for _, input := range p.inputs {
		for _, id := range input.doc.order {
			if !all[id] {
				ids = append(ids, id)
				all[id] = true
			}
		}
	}
	slices.SortFunc(ids, func(a, b ID) int {
		if a.Session == b.Session {
			return cmp.Compare(a.Local, b.Local)
		}
		return cmp.Compare(a.Session, b.Session)
	})
	if b.doc.root != c.doc.root || b.doc.root != n.doc.root {
		return nil, "opaque_node_records", nil
	}
	var sequences [3]mergeSequence
	for i, input := range p.inputs {
		seq, ok, err := mergeRecordSequence(ctx, input, all)
		if err != nil || !ok {
			return nil, "opaque_node_records", err
		}
		sequences[i] = seq
		if i != 0 && !compatibleMergeSequence(p.inputs[0], input, sequences[0], seq) ||
			i == 2 && !compatibleMergeSequence(p.inputs[1], input, sequences[1], seq) {
			return nil, "opaque_node_records", nil
		}
	}
	owners, insertions := p.structuralGroups(ids)
	// 在发出选择键之前检查无法分解的字段变更。
	for _, id := range ids {
		if g := owners[id]; g != nil && g.full || b.nodes[id] == nil {
			continue
		}
		for _, input := range []*mergeInput{c, n} {
			if input.nodes[id] == nil || mergeRawFieldsEqual(b.nodes[id], input.nodes[id]) {
				continue
			}
			if reason, err := safeMergeNode(ctx, b.doc, id, b.nodes[id], input.nodes[id]); reason != "" || err != nil {
				return nil, reason, err
			}
		}
	}
	resolutions := make(map[*mergeStructuralGroup]int)
	merged := make(map[ID][]byte, len(ids))
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return nil, "", err
		}
		side := 1
		if mergeRawFieldsEqual(b.nodes[id], c.nodes[id]) || n.nodes[id] == nil && b.nodes[id] != nil {
			side = 2
		}
		g := owners[id]
		if g != nil && g.kind != "" {
			if selected, ok := resolutions[g]; ok {
				side = selected
			} else {
				summary := func(input *mergeInput) string {
					text := mergeNativeFields(ctx, input, g.root, "name")
					if g.kind == "component_dependencies" && g.related != (ID{}) {
						node := input.doc.nodeRef(g.related)
						if node != nil && node.HasSymbol {
							text += fmt.Sprintf(" · instance %s → symbol %s", mergePath(input.doc, g.related), node.MainSymbol)
						}
					} else if g.related != (ID{}) && g.related != g.root {
						text += " · " + mergeNativeFields(ctx, input, g.related, "name", "textData", "symbolData")
					}
					return text
				}
				side = 1
				path := mergePath(b.doc, g.root)
				if path == "" {
					path = mergePath(c.doc, g.root)
				}
				if path == "" {
					path = mergePath(n.doc, g.root)
				}
				field := "parentIndex"
				if g.full {
					field = "node"
				}
				if g.kind == "component_dependencies" {
					field = "symbolData.symbolID"
				}
				if p.choose(MergeConflict{NodeID: g.root.String(), Path: path, Field: field, Kind: g.kind,
					Base: summary(b), Current: summary(c), Candidate: summary(n)}) == "candidate" {
					side = 2
				}
				resolutions[g] = side
			}
		}
		raw := sequences[side].byID[id]
		if g != nil && g.full || b.nodes[id] == nil || c.nodes[id] == nil || n.nodes[id] == nil {
			merged[id] = raw
			continue
		}
		// 父级位置及 Reparent 计算的局部仿射变换必须取自同一次保存。
		if g == nil || g.kind == "" {
			side = 1
			if sameNativePlacement(b, c, id) {
				side = 2
			}
		}
		changes, err := p.mergeFields(ctx, id)
		if err != nil {
			return nil, "", err
		}
		raw = sequences[1].byID[id]
		for _, name := range []string{"parentIndex", "transform"} {
			if value := p.inputs[side].nodes[id][name]; !bytes.Equal(c.nodes[id][name], value) {
				changes[name] = value
			}
		}
		if len(changes) != 0 {
			raw, err = c.doc.node.Rewrite(ctx, raw, changes)
			if err != nil {
				return nil, "", err
			}
		}
		merged[id] = raw
	}
	// 已有记录沿用当前顺序；仅在其他版本存在的记录沿用其原生邻接位置。
	for _, id := range ids {
		insert, ok := insertions[id]
		if !ok || merged[id] == nil || merged[insert.after] == nil {
			continue
		}
		raw, err := mergeSetPosition(ctx, n, id, merged[id], insert.position)
		if err != nil {
			return nil, "", err
		}
		merged[id] = raw
	}
	return weaveMergeRecords(sequences, merged), "", nil
}

// mergeSequence 同时保存原生墓碑和无法解释的记录，后者只在三侧序列一致时保留。
type mergeSequence struct {
	order  []mergeRecordSlot
	byID   map[ID][]byte
	opaque [][]byte
}

type mergeRecordSlot struct {
	id     ID
	known  bool
	opaque int
}

func mergeRecordSequence(ctx context.Context, input *mergeInput, all map[ID]bool) (mergeSequence, bool, error) {
	seq := mergeSequence{byID: make(map[ID][]byte)}
	for i, raw := range input.doc.records {
		guid, err := lookupField(ctx, input.doc.node, raw, "guid")
		if err != nil {
			return seq, false, err
		}
		if guid != nil {
			id, err := readID(ctx, input.doc.node.Field("guid"), guid)
			if err != nil {
				return seq, false, err
			}
			if all[id] {
				if node := input.doc.nodeRef(id); node == nil || node.recordIndex == i {
					if seq.byID[id] != nil {
						return seq, false, nil
					}
					seq.byID[id] = raw
					seq.order = append(seq.order, mergeRecordSlot{id: id, known: true})
					continue
				}
			}
		}
		seq.order = append(seq.order, mergeRecordSlot{opaque: len(seq.opaque)})
		seq.opaque = append(seq.opaque, raw)
	}
	return seq, true, nil
}

func compatibleMergeSequence(a, b *mergeInput, first, second mergeSequence) bool {
	if sameMergeSequence(first, second) {
		return true
	}
	if len(first.opaque) != 0 || len(second.opaque) != 0 {
		return false
	}
	// 所有记录的身份已知且同胞位置唯一时，数组顺序不参与原生层叠顺序。
	for _, input := range []*mergeInput{a, b} {
		seen := make(map[mergePlacement]bool)
		for _, id := range input.doc.order {
			node := input.doc.nodeRef(id)
			if !node.HasParent {
				continue
			}
			pos := placement(node)
			if seen[pos] {
				return false
			}
			seen[pos] = true
		}
	}
	return true
}

func sameMergeSequence(base, side mergeSequence) bool {
	if !slices.EqualFunc(base.opaque, side.opaque, bytes.Equal) {
		return false
	}
	common := func(a, b mergeSequence) []mergeRecordSlot {
		var result []mergeRecordSlot
		for _, entry := range a.order {
			if !entry.known || b.byID[entry.id] != nil {
				result = append(result, entry)
			}
		}
		return result
	}
	return slices.Equal(common(base, side), common(side, base))
}

func weaveMergeRecords(sequences [3]mergeSequence, merged map[ID][]byte) [][]byte {
	// 从基线、当前、候选补齐空缺锚点。每个锚点的附加记录按源顺序输出。
	type entry struct {
		slot  mergeRecordSlot
		extra []*entry
	}
	head := &entry{}
	anchors := make(map[mergeRecordSlot]*entry)
	for _, index := range []int{1, 0, 2} {
		prev := head
		for _, slot := range sequences[index].order {
			if e := anchors[slot]; e != nil {
				prev = e
				continue
			}
			e := &entry{slot: slot}
			anchors[slot] = e
			prev.extra = append(prev.extra, e)
			prev = e
		}
	}
	var result [][]byte
	stack := []*entry{head}
	for len(stack) != 0 {
		e := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if e != head {
			if e.slot.known {
				if raw := merged[e.slot.id]; raw != nil {
					result = append(result, raw)
				}
			} else {
				result = append(result, sequences[1].opaque[e.slot.opaque])
			}
		}
		stack = append(stack, e.extra...)
	}
	return result
}

func mergeParent(ctx context.Context, doc *Document, raw []byte) (ID, error) {
	if raw == nil {
		return ID{}, nil
	}
	var node Node
	err := readParent(ctx, &node, doc.node.Field("parentIndex"), raw)
	return node.Parent, err
}

type mergeInsertion struct {
	after    ID
	position string
}

func mergeSetPosition(ctx context.Context, input *mergeInput, id ID, record []byte, position string) ([]byte, error) {
	field := input.doc.node.Field("parentIndex")
	def := field.RecordDefinition()
	if def == nil || def.Field("position") == nil {
		return nil, fmt.Errorf("FIG 图层 %s 缺少原生位置字段", id)
	}
	raw, err := def.Field("position").EncodeValue(ctx, position)
	if err != nil {
		return nil, err
	}
	original := input.nodes[id]["parentIndex"]
	var parent, fields []byte
	err = def.Visit(ctx, original, func(field *kiwi.Field, value []byte) error {
		fields = append(fields, value...)
		if field.Name == "position" {
			value = raw
		}
		parent = append(parent, value...)
		return nil
	})
	if err != nil {
		return nil, err
	}
	// ParentIndex 通常是结构，成员之间没有消息标签。其余成员逐字节保留。
	if !bytes.Equal(fields, original) {
		parent, err = def.Rewrite(ctx, original, map[string][]byte{"position": raw})
		if err != nil {
			return nil, err
		}
	}

	return input.doc.node.Rewrite(ctx, record, map[string][]byte{"parentIndex": parent})
}
