package codec

import (
	"bytes"
	"context"
	"fmt"
	"slices"

	"github.com/godeps/gofig/codec/kiwi"
)

// VariableResolver 复用一次画布读取中的图层声明、集合索引和模式值。
type VariableResolver struct {
	document     *Document
	index        *VariableIndex
	defaults     VariableScope
	scopes       map[ID]*VariableScope
	entries      map[ID]map[string]map[string]any
	cachedValues int
}

// NewVariableResolver 复用调用方建立的资源索引。
func NewVariableResolver(document *Document, index *VariableIndex) *VariableResolver {
	resolver := &VariableResolver{document: document, index: index}
	resolver.defaults.resolver = resolver
	return resolver
}

// VariableScope 表示一次继承路径上的模式选择。没有本地选择的后代共享父级上下文。
type VariableScope struct {
	resolver *VariableResolver
	parent   *VariableScope
	modes    map[ID]ID
	values   map[ID]VariableValue
}

// Scope 返回真实图层的模式。只有保存了模式的图层才需要扫描记录或缓存。
func (r *VariableResolver) Scope(ctx context.Context, id ID) (*VariableScope, error) {
	node := r.document.nodeRef(id)
	if node == nil {
		return &r.defaults, nil
	}
	if scope := r.scopes[id]; scope != nil {
		return scope, nil
	}
	scope := &r.defaults
	if node.HasParent {
		var err error
		scope, err = r.Scope(ctx, node.Parent)
		if err != nil {
			return nil, err
		}
	}
	if !node.hasVariableModes {
		return scope, nil
	}
	next, err := r.LocalScope(ctx, scope, id)
	if err != nil {
		return nil, err
	}
	if r.scopes == nil {
		r.scopes = make(map[ID]*VariableScope)
	}
	r.scopes[id] = next
	return next, nil
}

// LocalScope 将一个源图层的本地模式叠加到实际放置位置的继承上下文。
func (r *VariableResolver) LocalScope(ctx context.Context, parent *VariableScope, id ID) (*VariableScope, error) {
	modes, err := r.document.VariableModes(ctx, id, r.index)
	if err != nil {
		return nil, err
	}
	if parent == nil {
		parent = &r.defaults
	}
	return parent.withModes(modes), nil
}

// WithModes 在实例继承路径上应用图层的显式集合选择。
func (scope *VariableScope) WithModes(selections []VariableModeSelection) *VariableScope {
	if len(selections) == 0 {
		return scope
	}
	return scope.withModes(scope.resolver.index.ModeIDs(selections))
}

func (scope *VariableScope) withModes(modes map[ID]ID) *VariableScope {
	if len(modes) == 0 {
		return scope
	}
	return &VariableScope{resolver: scope.resolver, parent: scope, modes: modes}
}

// Entries 返回源图层的属性声明。调用方只读。
func (r *VariableResolver) Entries(ctx context.Context, node Node) (map[string]map[string]any, error) {
	if !node.hasVariableBindings {
		return nil, nil
	}
	if entries, found := r.entries[node.ID]; found {
		return entries, nil
	}
	entries, err := r.document.PropertyBindings(ctx, node)
	if err == nil {
		if r.entries == nil {
			r.entries = make(map[ID]map[string]map[string]any)
		}
		r.entries[node.ID] = entries
	}
	return entries, err
}

// Value 返回当前继承链中解析后的值。错误不进入缓存。
func (scope *VariableScope) Value(variable VariableResource) (VariableValue, error) {
	if value, found := scope.values[variable.ID]; found {
		return value, nil
	}
	value, err := scope.resolver.index.value(variable, scope.mode)
	// 复杂稿件可能有大量短命的实例模式，将缓存限制在一次读取且有总上限。
	if err == nil && scope.resolver.cachedValues < 32768 {
		if scope.values == nil {
			scope.values = make(map[ID]VariableValue)
		}
		scope.values[variable.ID] = value
		scope.resolver.cachedValues++
	}
	return value, err
}

func (scope *VariableScope) mode(collection ID) (ID, bool) {
	for current := scope; current != nil; current = current.parent {
		if mode, found := current.modes[collection]; found {
			return mode, true
		}
	}
	return ID{}, false
}

// SetVariableMode 修改单个集合在该图层上的模式，原始变量和其余条目保持不动。
func (d *Document) SetVariableMode(ctx context.Context, id, collection, mode ID, index *VariableIndex) error {
	node := d.mutableNode(id)
	set, found := index.Resource(collection)
	if node == nil || !found || set.Kind != "VARIABLE_SET" || set.ExtendedModes ||
		!slices.ContainsFunc(set.Modes, func(item VariableMode) bool { return item.ID == mode }) {
		return fmt.Errorf("FIG 图层、变量集合或模式无效")
	}
	const name = "variableModeBySetMap"
	field := d.node.Field(name)
	if field == nil || field.RecordDefinition() == nil {
		return fmt.Errorf("文件 schema 不支持图层变量模式")
	}
	def := field.RecordDefinition()
	list := def.Field("entries")
	entryDef := list.RecordArrayElement()
	if entryDef == nil || entryDef.Field("variableSetID") == nil || entryDef.Field("variableModeID") == nil {
		return fmt.Errorf("文件 schema 不支持图层变量模式条目")
	}
	raw, err := lookupField(ctx, d.node, d.records[node.recordIndex], name)
	if err != nil {
		return err
	}
	if raw == nil {
		raw = []byte{0}
	}
	current, err := lookupField(ctx, def, raw, "entries")
	if err != nil {
		return err
	}
	var entries [][]byte
	var replaced, changed bool
	if current != nil {
		err = list.VisitRecords(ctx, current, func(entry *kiwi.Definition, raw []byte) error {
			patched, selected, err := replaceSelectedMode(ctx, entry, raw, index, collection, mode)
			if err != nil {
				return err
			}
			if selected {
				if replaced {
					return fmt.Errorf("图层变量集合模式重复: %s", collection)
				}
				replaced, changed = true, !bytes.Equal(raw, patched)
			}
			entries = append(entries, patched)
			return nil
		})
		if err != nil {
			return err
		}
	}
	if replaced && !changed {
		return nil
	}
	if !replaced {
		entry, err := entryDef.Build(ctx, map[string]any{
			"variableSetID": map[string]any{"guid": encodeID(collection)}, "variableModeID": encodeID(mode),
		})
		if err != nil {
			return err
		}
		entries = append(entries, entry)
	}
	values, err := list.EncodeRecords(entries)
	if err != nil {
		return err
	}
	value, err := def.Rewrite(ctx, raw, map[string][]byte{"entries": values})
	if err != nil {
		return err
	}
	patched, err := d.node.Rewrite(ctx, d.records[node.recordIndex], map[string][]byte{name: value})
	if err != nil {
		return err
	}
	d.records[node.recordIndex], node.hasVariableModes, d.edited = patched, true, true
	return nil
}

// 只解释目标集合的模式；其他集合即使带扩展属性也原样保留。
func replaceSelectedMode(ctx context.Context, entry *kiwi.Definition, raw []byte, index *VariableIndex, collection, mode ID) ([]byte, bool, error) {
	setRaw, err := lookupField(ctx, entry, raw, "variableSetID")
	if err != nil || setRaw == nil {
		return raw, false, err
	}
	ref, err := readResourceRef(ctx, entry.Field("variableSetID"), setRaw)
	if err != nil {
		return nil, false, err
	}
	if target, found := index.Resolve(ref); !found || target.ID != collection {
		return raw, false, nil
	}
	selection, hasMode, err := readNodeMode(ctx, entry, raw)
	if err != nil || hasMode && selection.Mode == mode {
		return raw, true, err
	}
	value, err := entry.Field("variableModeID").EncodeValue(ctx, encodeID(mode))
	if err != nil {
		return nil, true, err
	}
	patched, err := entry.Rewrite(ctx, raw, map[string][]byte{"variableModeID": value})
	return patched, true, err
}

// 原始字段替换与本次编辑一起写入同一条记录。
func (d *Document) patchWithRaw(ctx context.Context, node *Node, updates map[string]any, raw map[string][]byte) error {
	if len(raw) == 0 {
		return d.patchFields(ctx, node, updates)
	}
	value, err := d.encodePatch(ctx, node, updates, raw)
	if err == nil {
		d.records[node.recordIndex], d.edited = value, true
	}
	return err
}
