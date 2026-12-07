package prepare

import (
	"context"
	"fmt"

	figcodec "github.com/godeps/gofig/codec"
	"github.com/godeps/gofig/codec/kiwi"
)

type importedNodeIDs struct {
	next     uint32
	reserved map[uint32]struct{}
}

func newImportedNodeIDs(scene *sceneProjection, records []figcodec.ID) importedNodeIDs {
	ids := importedNodeIDs{next: 1, reserved: make(map[uint32]struct{})}
	for _, id := range records {
		ids.reserve(id)
	}
	if root, err := figcodec.ParseID(scene.rootView); err == nil && root.String() == scene.rootView {
		ids.reserve(root)
	}
	// SceneGraph 创建的临时首页先领取一个 ID。读取资源后它被删除，但计数器继续推进。
	ids.mint()
	for _, entry := range scene.values.collections {
		collection, _ := entry[1].(map[string]any)
		modes, _ := collection["modes"].([]map[string]string)
		for _, mode := range modes {
			if id, err := figcodec.ParseID(mode["modeId"]); err == nil {
				ids.reserve(id)
			}
		}
	}
	return ids
}

func (ids *importedNodeIDs) reserve(id figcodec.ID) {
	if id.Session == 0 {
		ids.reserved[id.Local] = struct{}{}
	}
}

func (ids *importedNodeIDs) mint() figcodec.ID {
	for {
		local := ids.next
		ids.next++
		if _, taken := ids.reserved[local]; !taken {
			return figcodec.ID{Local: local}
		}
	}
}

// 保留 materializeReader 的页面加载顺序。每次只遍历当前页和它的依赖，
// 并在为普通实例赋号之前，按 planComponents 的顺序完成组件定义。
func expandImportedPages(ctx context.Context, expansion *componentExpansion, nativeScope map[figcodec.ID]bool) error {
	plan := importedPageExpansion{
		ctx: ctx, expansion: expansion,
		references: make(map[figcodec.ID][]figcodec.ID), structures: make(map[figcodec.ID]importedInstanceStructure),
		components: make(map[figcodec.ID]bool),
	}
	pages := expansion.scene.document.Pages()
	if nativeScope != nil {
		return plan.expandScope(pages, nativeScope)
	}
	for _, page := range pages {
		scope, err := plan.pageScope(page)
		if err != nil {
			return err
		}
		if err := plan.expandScope(pages, scope); err != nil {
			return err
		}
	}
	return nil
}

func (p *importedPageExpansion) expandScope(pages []figcodec.ID, scope map[figcodec.ID]bool) error {
	// TS 先按树顺序为当前页和依赖创建 FigJam 子层，再构建组件、展开同页实例。
	if len(p.expansion.scene.pendingGenerated) != 0 {
		for _, page := range pages {
			if _, relevant := scope[page]; relevant {
				if err := p.populateGenerated(page, scope); err != nil {
					return err
				}
			}
		}
	}
	for _, root := range pages {
		if _, relevant := scope[root]; relevant {
			if err := p.visitPage(root, scope); err != nil {
				return err
			}
		}
	}
	for _, root := range pages {
		if _, relevant := scope[root]; relevant {
			if err := p.populate(root, scope); err != nil {
				return err
			}
		}
	}
	return nil
}

type importedPageExpansion struct {
	ctx        context.Context
	expansion  *componentExpansion
	references map[figcodec.ID][]figcodec.ID
	structures map[figcodec.ID]importedInstanceStructure
	// false 表示正在访问依赖，true 表示定义已构建。
	components map[figcodec.ID]bool
}

// 闭包中 true 为完整内容，false 为维持源父级所需的容器。
func (p *importedPageExpansion) pageScope(roots ...figcodec.ID) (map[figcodec.ID]bool, error) {
	return p.sourceScope(roots, p.expansion.nativeOnly)
}

// ReadableSourceLayers 收集公开页面引用的组件、样式及它们的必要祖先，用于按 ID 只读查询。
func ReadableSourceLayers(ctx context.Context, doc *figcodec.Document) (map[figcodec.ID]bool, error) {
	var pages []figcodec.ID
	for _, id := range doc.Pages() {
		if page, ok := doc.Node(id); ok && !page.Internal {
			pages = append(pages, id)
		}
	}
	scene := &sceneProjection{document: doc, styles: figcodec.NewStyleResolver(doc)}
	plan := importedPageExpansion{ctx: ctx, expansion: &componentExpansion{scene: scene}, references: make(map[figcodec.ID][]figcodec.ID)}
	return plan.sourceScope(pages, true)
}

func (p *importedPageExpansion) sourceScope(roots []figcodec.ID, sourceStyles bool) (map[figcodec.ID]bool, error) {
	scene := p.expansion.scene
	scope := make(map[figcodec.ID]bool)
	pending := append([]figcodec.ID(nil), roots...)
	for len(pending) != 0 {
		if err := p.ctx.Err(); err != nil {
			return nil, err
		}
		id := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		if scope[id] {
			continue
		}
		node, found := scene.document.Node(id)
		if !found || scene.document.IsUnprojectedInstanceDescendant(id) {
			continue
		}

		scope[id] = true
		for owner := node; owner.HasParent; {
			if _, known := scope[owner.Parent]; known {
				break
			}
			scope[owner.Parent] = false
			owner, _ = scene.document.Node(owner.Parent)
		}
		refs, scanned := p.references[id]
		if !scanned {
			var err error
			refs, err = scene.document.ComponentReferences(p.ctx, id, scene.styles)
			if err != nil {
				return nil, fmt.Errorf("图层 %s 的组件引用: %w", id, err)
			}
			if sourceStyles {
				styles, err := scene.document.SourceStyleDependencies(p.ctx, id, scene.styles)
				if err != nil {
					return nil, fmt.Errorf("图层 %s 的样式引用: %w", id, err)
				}
				refs = append(refs, styles...)
			}
			p.references[id] = refs
		}
		pending = append(pending, scene.document.SceneSourceChildren(node)...)
		pending = append(pending, refs...)
		pending = append(pending, scene.styleDeps[id]...)
	}
	return scope, nil
}

func (p *importedPageExpansion) visitPage(id figcodec.ID, scope map[figcodec.ID]bool) error {
	if err := p.ctx.Err(); err != nil {
		return err
	}
	node, _ := p.expansion.scene.document.Node(id)
	switch node.Kind {
	case "SYMBOL":
		if scope[id] {
			return p.ensureComponent(id, 0)
		}
	case "INSTANCE":
		return p.visitOccurrence(node, "", nil, 0)
	case "VARIABLE", "VARIABLE_SET":
		return nil
	}
	for _, child := range node.Children {
		if _, relevant := scope[child]; relevant {
			if err := p.visitPage(child, scope); err != nil {
				return err
			}
		}
	}
	return nil
}

func (p *importedPageExpansion) ensureComponent(id figcodec.ID, depth int) error {
	if built, seen := p.components[id]; seen {
		if !built {
			return fmt.Errorf("%w: 组件 %s 的依赖形成环", ErrUnsupported, id)
		}
		return nil
	}
	if depth >= 256 {
		return kiwi.ErrLimit
	}
	node, found := p.expansion.scene.document.Node(id)
	if !found {
		return nil
	}
	if node.Kind != "SYMBOL" {
		return fmt.Errorf("%w: 实例的主组件 %s 不是组件定义", ErrUnsupported, id)
	}
	p.components[id] = false
	for _, child := range node.Children {
		source, _ := p.expansion.scene.document.Node(child)
		if err := p.visitOccurrence(source, "", nil, depth+1); err != nil {
			return err
		}
	}
	for _, child := range node.Children {
		if err := p.populate(child, nil); err != nil {
			return err
		}
	}
	p.components[id] = true
	return nil
}

type importedInstanceStructure struct {
	definition   figcodec.ID
	replacements map[string]figcodec.ID
}

type importedOverrideScope struct {
	replacements map[string]figcodec.ID
	start        int
	outer        *importedOverrideScope
}

func (p *importedPageExpansion) instanceStructure(id figcodec.ID) (importedInstanceStructure, error) {
	if structure, found := p.structures[id]; found {
		return structure, nil
	}
	geometry, err := p.expansion.scene.document.InstanceComponentStructure(p.ctx, id)
	if err != nil {
		return importedInstanceStructure{}, fmt.Errorf("实例 %s 的组件结构: %w", id, err)
	}
	replacements := geometry.PropertyReplacements
	for key, edit := range geometry.Overrides {
		if edit.Replacement == nil || key == geometry.Definition.String() {
			continue
		}
		if replacements == nil {
			replacements = make(map[string]figcodec.ID)
		}
		replacements[key] = *edit.Replacement
	}
	structure := importedInstanceStructure{definition: geometry.Definition, replacements: replacements}
	p.structures[id] = structure
	return structure, nil
}

func (p *importedPageExpansion) visitOccurrence(node figcodec.Node, path string, scope *importedOverrideScope, depth int) error {
	if err := p.ctx.Err(); err != nil {
		return err
	}
	if depth >= 256 {
		return kiwi.ErrLimit
	}
	switch node.Kind {
	case "VARIABLE", "VARIABLE_SET":
		return nil
	case "SYMBOL":
		return p.ensureComponent(node.ID, depth)
	case "INSTANCE":
		structure, err := p.instanceStructure(node.ID)
		if err != nil {
			return err
		}
		effective := structure.definition
		if scope != nil {
			path += node.ID.String()
			for owner := scope; owner != nil; owner = owner.outer {
				if id, found := owner.replacements[path[owner.start:]]; found {
					effective = id
				}
			}
			path += "/"
		}
		if err := p.ensureComponent(effective, depth+1); err != nil {
			return err
		}
		if effective == structure.definition && len(structure.replacements) != 0 {
			scope = &importedOverrideScope{replacements: structure.replacements, start: len(path), outer: scope}
		}
		if scope == nil {
			return nil // 未替换的子树已经在组件构建时访问过。
		}
		node, _ = p.expansion.scene.document.Node(effective)
	}
	for _, id := range node.Children {
		child, _ := p.expansion.scene.document.Node(id)
		if err := p.visitOccurrence(child, path, scope, depth+1); err != nil {
			return err
		}
	}
	return nil
}

func (p *importedPageExpansion) populate(id figcodec.ID, scope map[figcodec.ID]bool) error {
	if err := p.ctx.Err(); err != nil {
		return err
	}
	e := p.expansion
	node, _ := e.scene.document.Node(id)
	switch node.Kind {
	case "SYMBOL":
		// 完整定义已由 ensureComponent 展开。原生选区的祖先壳内仍可有显式选中的图层。
		if !e.nativeOnly || scope == nil || scope[id] {
			return nil
		}
	case "VARIABLE", "VARIABLE_SET":
		return nil
	case "INSTANCE":
		if e.expanded[id] {
			return nil
		}
		if err := e.expand(p.ctx, node, 0); err != nil {
			return fmt.Errorf("实例 %s: %w", id, err)
		}
		// 审阅包要完整展开，原生能力探测可在真实实例障碍处停止。
		if e.nativeOnly && e.scene.nativeBlock != "" {
			return fmt.Errorf("%w: 实例 %s 需要%s", ErrUnsupported, node.ID, e.scene.nativeBlock)
		}
		return nil
	}
	for _, child := range node.Children {
		if _, relevant := scope[child]; scope == nil || relevant {
			if err := p.populate(child, scope); err != nil {
				return err
			}
		}
	}
	return nil
}
