package codec

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"

	"github.com/godeps/gofig/codec/kiwi"
)

// ResolveInstanceEdits 将覆盖路径转为源 ID。普通容器不参与标识，嵌套实例的 ID
// 则保留在路径中，以区分同一个主组件在稿件中的多次放置。
func (d *Document) ResolveInstanceEdits(ctx context.Context, geometry InstanceGeometry) (InstanceGeometry, error) {
	return d.resolveInstanceEdits(ctx, geometry, ID{}, false)
}

// ResolveInstanceEditsForReview 兼容旧稿中的失效路径，保留原始记录并将未匹配项返回给预览准备包。
// 多义路径和主组件或结构数据错误继续返回错误。
func (d *Document) ResolveInstanceEditsForReview(ctx context.Context, geometry InstanceGeometry) (InstanceGeometry, error) {
	return d.resolveInstanceEdits(ctx, geometry, ID{}, true)
}

// InstanceComponentStructure 只读取会改变实例主组件和子树的覆盖，用于规划组件构建顺序。
func (d *Document) InstanceComponentStructure(ctx context.Context, id ID) (InstanceGeometry, error) {
	node := d.nodeRef(id)
	if node == nil || node.Kind != "INSTANCE" || !node.HasSymbol {
		return InstanceGeometry{}, errors.New("FIG 实例缺少有效的主组件")
	}
	resolver := NewComponentDefinitionResolver(d).instancePaths(true)
	geometry, routing, err := resolver.instanceStructureRouting(ctx, node, ID{})
	if err != nil {
		return InstanceGeometry{}, err
	}
	return resolver.resolveRoutedEdits(ctx, geometry, routing, true)
}

// ResolveReplacedInstanceEditsForReview 在外层选择的主组件上重新定位实例自己的声明。
func (d *Document) ResolveReplacedInstanceEditsForReview(ctx context.Context, geometry InstanceGeometry, replacement ID) (InstanceGeometry, error) {
	return d.resolveInstanceEdits(ctx, geometry, replacement, true)
}

// ResolveReplacedInstanceEdits 按原生编辑规则解析外层换件后仍适用的实例声明。
func (d *Document) ResolveReplacedInstanceEdits(ctx context.Context, geometry InstanceGeometry, replacement ID) (InstanceGeometry, error) {
	return d.resolveInstanceEdits(ctx, geometry, replacement, false)
}

func (d *Document) resolveInstanceEdits(ctx context.Context, geometry InstanceGeometry, replacement ID, review bool) (InstanceGeometry, error) {
	return NewComponentDefinitionResolver(d).resolveInstanceEdits(ctx, geometry, replacement, review)
}

func (r *ComponentDefinitionResolver) resolveInstanceEdits(ctx context.Context, geometry InstanceGeometry, replacement ID, review bool) (InstanceGeometry, error) {
	resolver := r.instancePaths(false)
	routing, err := resolver.routing(ctx, geometry, replacement)
	if err != nil {
		return InstanceGeometry{}, err
	}
	return resolver.resolveRoutedEdits(ctx, geometry, routing, review)
}

// EffectiveInstanceGeometry 先选择实际展开的主组件，再读取有效路径上的作者覆盖和缓存。
func (d *Document) EffectiveInstanceGeometry(ctx context.Context, id, replacement ID, review bool) (InstanceGeometry, error) {
	return NewComponentDefinitionResolver(d).effectiveInstanceGeometry(ctx, id, replacement, review)
}

func (r *ComponentDefinitionResolver) effectiveInstanceGeometry(ctx context.Context, id, replacement ID, review bool) (InstanceGeometry, error) {
	node := r.document.nodeRef(id)
	if node == nil || node.Kind != "INSTANCE" || !node.HasSymbol {
		return InstanceGeometry{}, errors.New("FIG 实例缺少有效的主组件")
	}
	resolver := r.instancePaths(true)
	_, routing, err := resolver.instanceStructureRouting(ctx, node, replacement)
	if err != nil {
		return InstanceGeometry{}, err
	}
	var unavailable map[string]bool
	readPath := func(path []ID, derived bool, fields []kiwi.EncodedField) (string, bool) {
		if routing.dangling {
			return routing.root.ID.String(), !derived && len(path) == 1 && routing.matchesRoot(path[0])
		}
		if len(path) == 1 && routing.matchesRoot(path[0]) {
			return routing.root.ID.String(), !derived || !routing.replacedAbsent()
		}
		key := InstancePathKey(path)
		if !derived && (routing.anchoredPaths[key] || routing.rootDecisions[key] && onlyStructuralFields(fields)) {
			return key, false
		}
		_, _, _, err := resolver.resolveInstancePath(ctx, routing, path, false, nil)
		_, absent := errors.AsType[missingInstanceDefinition](err)
		_, unmatched := errors.AsType[missingInstanceSegment](err)
		if absent || unmatched && routing.replacedAbsent() {
			if unavailable == nil {
				unavailable = make(map[string]bool)
			}
			unavailable[key] = true
			return key, false
		}
		return key, true
	}
	geometry, err := r.document.readInstanceGeometry(ctx, id, readPath, routing.dangling)
	if err != nil {
		return InstanceGeometry{}, err
	}
	geometry.UnavailablePaths = slices.Sorted(maps.Keys(unavailable))
	return resolver.resolveRoutedEdits(ctx, geometry, routing, review)
}

// 已被下一次根换件替代的纯结构行已完成路由，不再作为无法应用的属性报告。
func onlyStructuralFields(fields []kiwi.EncodedField) bool {
	for _, entry := range fields {
		if entry.Field.Name != "componentPropAssignments" && entry.Field.Name != "overriddenSymbolID" {
			return false
		}
	}
	return true
}

func (r *ComponentDefinitionResolver) instancePaths(allowMissing bool) *instancePathResolver {
	return &instancePathResolver{document: r.document, definitions: r, allowMissing: allowMissing,
		nested: make(map[[2]ID]instanceRouting), active: make(map[ID]bool)}
}

func (resolver *instancePathResolver) resolveRoutedEdits(ctx context.Context, geometry InstanceGeometry, routing instanceRouting, review bool) (InstanceGeometry, error) {
	geometry.MissingDefinition = routing.dangling
	geometry.ReplacedDefinition = len(routing.replacedRoots) != 0
	geometry.Definition = routing.root.ID
	if routing.priorRoot != nil {
		geometry.priorDefinition = routing.priorRoot.ID
	}
	geometry.PropertyReplacements = nil
	if len(routing.properties) != 0 {
		geometry.PropertyReplacements = make(map[string]ID, len(routing.properties))
		for key, node := range routing.properties {
			geometry.PropertyReplacements[key] = node.ID
		}
	}
	geometry.UnmatchedAssignments = nil
	geometry.UnmatchedHistoricalOverrides = nil
	geometry.HistoricalPaths = nil
	geometry.UnmatchedOverrides, geometry.UnmatchedDerived = nil, nil
	var archived map[string]InstancePathDiagnostic
	if review && !routing.dangling {
		var err error
		archived, err = resolver.historicalSwapOverrides(ctx, geometry, routing)
		if err != nil {
			return InstanceGeometry{}, err
		}
	}
	overrides, err := resolver.resolveEdits(ctx, routing, &geometry, archived, false, review)
	if err != nil {
		return InstanceGeometry{}, err
	}
	for path, routed := range routing.anchoredEdits {
		if overrides == nil {
			overrides = make(map[string]InstanceEdit)
		}
		edit := overrides[path]
		if edit.Path == nil {
			edit.Path = routed.Path
		}
		if routed.Replacement != nil {
			edit.Replacement = routed.Replacement
		}
		edit.ComponentAssignments = append(edit.ComponentAssignments, routed.ComponentAssignments...)
		overrides[path] = edit
	}
	derived, err := resolver.resolveEdits(ctx, routing, &geometry, nil, true, review)
	if err != nil {
		return InstanceGeometry{}, err
	}
	geometry.Overrides, geometry.Derived = overrides, derived
	slices.Sort(geometry.UnmatchedHistoricalOverrides)
	return geometry, nil
}

type instancePathResolver struct {
	document     *Document
	definitions  *ComponentDefinitionResolver
	nested       map[[2]ID]instanceRouting
	active       map[ID]bool
	allowMissing bool
}

func (r *instancePathResolver) routing(ctx context.Context, geometry InstanceGeometry, replacement ID) (instanceRouting, error) {
	d := r.document
	routing := instanceRouting{
		original: r.componentTarget(geometry.Definition), replacements: make(map[string]*Node), properties: make(map[string]*Node),
	}
	routing.root = routing.original
	routing.rootDecisions = make(map[string]bool)
	var assignments []any
	rows := geometry.structuralRows
	if rows == nil {
		for _, key := range slices.Sorted(maps.Keys(geometry.Overrides)) {
			rows = append(rows, geometry.Overrides[key])
		}
	}
	keys := []*Node{routing.original}
	for _, edit := range rows {
		if len(edit.Path) != 1 || !slices.ContainsFunc(keys, func(node *Node) bool {
			return matchesInstanceSegment(node, edit.Path[0])
		}) {
			continue
		}
		routing.rootDecisions[InstancePathKey(edit.Path)] = true
		if edit.Replacement != nil {
			routing.rootExplicit = true
			if *edit.Replacement != routing.root.ID {
				routing.replacedRoots = append(routing.replacedRoots, routing.root)
				routing.root = r.componentTarget(*edit.Replacement)
				keys = append(keys, routing.root)
			}
		}
		assignments = append(assignments, edit.ComponentAssignments...)
	}
	if replacement != (ID{}) {
		routing.priorRoot = routing.root
		if replacement != routing.root.ID {
			routing.replacedRoots = append(routing.replacedRoots, routing.root)
			routing.root = r.componentTarget(replacement)
		}
	}
	if routing.root.Kind == "" {
		if !r.allowMissing {
			return instanceRouting{}, d.missingComponent(ctx, geometry.Owner, routing.root.ID)
		}
		routing.dangling = true
		return routing, nil
	}
	if routing.root.Kind != "SYMBOL" {
		return instanceRouting{}, fmt.Errorf("FIG 实例的主组件 %s 无效", routing.root.ID)
	}
	if err := r.definitions.routePropertySwaps(ctx, &routing, "", geometry.Owner, routing.root, assignments, nil); err != nil {
		return instanceRouting{}, err
	}
	var structuralPaths []string
	for key, edit := range geometry.Overrides {
		if !routing.rootDecisions[key] && (edit.Replacement != nil || len(edit.ComponentAssignments) != 0) {
			structuralPaths = append(structuralPaths, key)
		}
	}
	swapDepth := func(edit InstanceEdit) int {
		if len(edit.Path) != 0 && routing.matchesRoot(edit.Path[0]) {
			return len(edit.Path) - 1
		}
		return len(edit.Path)
	}
	slices.SortFunc(structuralPaths, func(first, second string) int {
		return cmp.Or(cmp.Compare(swapDepth(geometry.Overrides[first]), swapDepth(geometry.Overrides[second])), cmp.Compare(first, second))
	})
	for _, rawPath := range structuralPaths {
		edit := geometry.Overrides[rawPath]
		findDefinition := edit.Replacement == nil && len(edit.ComponentAssignments) != 0
		key, target, inherited, err := r.resolveInstanceLayer(ctx, routing, edit.Path, findDefinition, nil, true)
		if err != nil {
			missing, isMissing := errors.AsType[missingInstanceSegment](err)
			_, absent := errors.AsType[missingInstanceDefinition](err)
			if r.allowMissing && (absent || isMissing && routing.replacedAbsent()) ||
				isMissing && (missing.terminal && assignmentOnly(edit) && CheckComponentPropertyAssignments(edit.ComponentAssignments) == nil ||
					replacement != (ID{}) && r.retiredPath(ctx, routing, edit.Path, missing).Reason != "") {
				continue
			}
			return instanceRouting{}, fmt.Errorf("主组件 %s 的替换路径 %s: %w", routing.original.ID, rawPath, d.withDependencyEvidence(ctx, err))
		}
		var next *Node
		if edit.Replacement != nil {
			next = r.componentTarget(*edit.Replacement)
			if !r.allowMissing && next.Kind == "" {
				return instanceRouting{}, fmt.Errorf("替换路径 %s: %w", rawPath, d.missingComponent(ctx, geometry.Owner, *edit.Replacement))
			}
			if !r.allowMissing && next.Kind != "SYMBOL" {
				return instanceRouting{}, fmt.Errorf("替换路径 %s 的主组件 %s 无效", rawPath, next.ID)
			}
			if target.Kind != "INSTANCE" || !r.allowMissing && routing.replacements[key] != nil {
				return instanceRouting{}, fmt.Errorf("替换路径 %s 没有唯一的实例目标", rawPath)
			}
			routing.replacements[key] = next
		}
		if r.allowMissing && target.Kind == "INSTANCE" && len(edit.Path) > 1 {
			ordinary, _, _, ordinaryErr := r.resolveInstancePath(ctx, routing, edit.Path, false, nil)
			if ordinaryErr != nil || ordinary != key {
				if routing.anchoredEdits == nil {
					routing.anchoredEdits = make(map[string]InstanceEdit)
					routing.anchoredPaths = make(map[string]bool)
				}
				saved := routing.anchoredEdits[key]
				saved.Path = edit.Path
				if edit.Replacement != nil {
					saved.Replacement = edit.Replacement
				}
				saved.ComponentAssignments = append(saved.ComponentAssignments, edit.ComponentAssignments...)
				routing.anchoredEdits[key] = saved
				routing.anchoredPaths[rawPath] = true
			}
		}
		if target.Kind == "INSTANCE" && len(edit.ComponentAssignments) != 0 {
			if next == nil {
				next = inherited
			}
			if r.allowMissing && (next == nil || next.Kind == "") {
				continue
			}
			var explicit map[string]*Node
			if d.nodeRef(target.MainSymbol) != nil {
				own, err := r.nestedRouting(ctx, target, ID{})
				if err != nil {
					return instanceRouting{}, err
				}
				if own.root.ID == next.ID {
					explicit = own.replacements
				}
			}
			if err := r.definitions.routePropertySwaps(ctx, &routing, key+"/", target.ID, next, edit.ComponentAssignments, explicit); err != nil {
				return instanceRouting{}, err
			}
		}
	}
	return routing, nil
}

type instanceRouting struct {
	original, root *Node
	priorRoot      *Node
	replacedRoots  []*Node
	replacements   map[string]*Node
	properties     map[string]*Node
	rootDecisions  map[string]bool
	rootExplicit   bool
	dangling       bool
	previous       map[string][]ID
	anchoredPaths  map[string]bool
	anchoredEdits  map[string]InstanceEdit
}

func (r instanceRouting) matchesRoot(id ID) bool {
	return matchesInstanceSegment(r.original, id) || matchesInstanceSegment(r.root, id)
}

func (r instanceRouting) replacedAbsent() bool {
	return slices.ContainsFunc(r.replacedRoots, func(node *Node) bool { return node.Kind == "" })
}

func (r *instancePathResolver) componentTarget(id ID) *Node {
	if node := r.document.nodeRef(id); node != nil {
		return node
	}
	return &Node{ID: id}
}

func (r *instanceRouting) rememberComponent(path string, previous, effective ID) {
	if previous == effective || slices.Contains(r.previous[path], previous) {
		return
	}
	if r.previous == nil {
		r.previous = make(map[string][]ID)
	}
	r.previous[path] = append(r.previous[path], previous)
}

func (r instanceRouting) replacementFor(path string) *Node {
	if explicit := r.replacements[path]; explicit != nil {
		return explicit
	}
	return r.properties[path]
}

func (r *instancePathResolver) resolveEdits(ctx context.Context, routing instanceRouting, geometry *InstanceGeometry,
	archived map[string]InstancePathDiagnostic, derived, review bool) (map[string]InstanceEdit, error) {
	edits, unmatched := geometry.Overrides, &geometry.UnmatchedOverrides
	if derived {
		edits, unmatched = geometry.Derived, &geometry.UnmatchedDerived
	}
	result := make(map[string]InstanceEdit, len(edits))
	for _, rawPath := range slices.Sorted(maps.Keys(edits)) {
		edit := edits[rawPath]
		if !derived && routing.anchoredPaths[rawPath] {
			continue
		}
		if routing.dangling && (derived || len(edit.Path) != 1 || !routing.matchesRoot(edit.Path[0])) {
			continue
		}
		key, _, _, err := r.resolveInstancePath(ctx, routing, edit.Path, false, nil)
		if err != nil {
			missing, missingSegment := errors.AsType[missingInstanceSegment](err)
			_, missingDependency := errors.AsType[missingInstanceDefinition](err)
			if r.allowMissing && (missingDependency || missingSegment && routing.replacedAbsent()) {
				continue
			}
			if missingSegment {
				proof := archived[rawPath]
				if !review {
					var proofErr error
					proof, proofErr = r.historicalPath(ctx, routing, *geometry, edit, missing, derived)
					if proofErr != nil {
						return nil, fmt.Errorf("实例 %s 主组件 %s 的覆盖路径 %s: %w",
							geometry.Owner, routing.original.ID, rawPath, r.document.withDependencyEvidence(ctx, proofErr))
					}
				}
				if proof.Reason == "" && (review || routing.priorRoot != nil) {
					proof = r.retiredPath(ctx, routing, edit.Path, missing)
				}
				if routing.priorRoot != nil && (proof.Reason == "" || proof.Reason == "missing-target") {
					prior, err := r.priorPlacementPath(ctx, routing, geometry.Owner, edit.Path, missing)
					if err != nil {
						return nil, fmt.Errorf("实例 %s 的原放置路径 %s: %w", geometry.Owner, rawPath, err)
					}
					if prior.Reason != "" {
						proof = prior
					}
				}
				if proof.Reason != "" && proof.Record == "" {
					proof.Owner, proof.Path, proof.Record = geometry.Owner, slices.Clone(edit.Path), "property"
					if derived {
						proof.Record = "derived"
					}
				}
				if proof.Reason != "" {
					geometry.recordHistoricalPath(proof)
					continue
				}
			}
			if missingSegment || missingDependency {
				// 已完整到达的组件作用域中，末段零命中的纯赋值没有绘制目标。
				// 缺少主组件、中间路径或未知载荷仍交由严格读取和审阅诊断处理。
				if !derived && missingSegment && missing.terminal && missing.scope != nil && assignmentOnly(edit) &&
					CheckComponentPropertyAssignments(edit.ComponentAssignments) == nil {
					geometry.UnmatchedAssignments = append(geometry.UnmatchedAssignments, rawPath)
					geometry.recordHistoricalPath(InstancePathDiagnostic{
						Owner: geometry.Owner, ActiveComponent: missing.scope.ID, MissingSegment: missing.id,
						Path: slices.Clone(edit.Path), Record: "assignment", Reason: "missing-target",
					})
					continue
				}
				if review {
					*unmatched = append(*unmatched, rawPath)
					continue
				}
			}
			return nil, fmt.Errorf("实例 %s 主组件 %s 的覆盖路径 %s: %w",
				geometry.Owner, routing.original.ID, rawPath, r.document.withDependencyEvidence(ctx, err))
		}
		if _, exists := result[key]; exists {
			return nil, fmt.Errorf("主组件 %s 的多条覆盖指向 %s", routing.original.ID, key)
		}
		result[key] = edit
	}
	return result, nil
}

// 已删除图层可能仍有孤立的赋值记录。记录原路径，保持原始编码，且不给其他图层套用。
func assignmentOnly(edit InstanceEdit) bool {
	if len(edit.ComponentAssignments) == 0 {
		return false
	}
	edit.Path, edit.ComponentAssignments, edit.OverrideLevel = nil, nil, nil
	return reflect.ValueOf(edit).IsZero()
}

type instanceRouteScope struct {
	route instanceRouting
	start int
}

type retiredInstancePath struct {
	root, effective *Node
	path            []ID
}

// 原放置自己的属性也可以选择嵌套组件。只有整条路径在换件前确实可达，才归档其覆盖。
func (r *instancePathResolver) priorPlacementPath(ctx context.Context, routing instanceRouting, owner ID, path []ID, missing missingInstanceSegment) (InstancePathDiagnostic, error) {
	placed := r.document.nodeRef(owner)
	if placed == nil || !placed.HasSymbol || placed.MainSymbol != routing.original.ID {
		return InstancePathDiagnostic{}, nil
	}
	prior, err := r.nestedRouting(ctx, placed, ID{})
	if err != nil || prior.root == routing.root {
		return InstancePathDiagnostic{}, err
	}
	_, target, _, err := r.resolveInstancePath(ctx, prior, path, false, nil)
	if err != nil {
		if _, absent := errors.AsType[missingInstanceSegment](err); absent {
			return InstancePathDiagnostic{}, nil
		}
		if _, absent := errors.AsType[missingInstanceDefinition](err); absent {
			return InstancePathDiagnostic{}, nil
		}
		return InstancePathDiagnostic{}, err
	}
	return InstancePathDiagnostic{
		ActiveComponent: routing.root.ID, SourceComponent: prior.root.ID, SourceTarget: target.ID,
		MissingSegment: missing.id, Reason: "replaced-component",
	}, nil
}

func (r *instancePathResolver) retiredPath(ctx context.Context, routing instanceRouting, path []ID, missing missingInstanceSegment) InstancePathDiagnostic {
	var retired []retiredInstancePath
	_, _, _, _ = r.resolveInstancePath(ctx, routing, path, false, &retired)
	for _, candidate := range retired {
		target, err := r.document.sourceInstancePath(ctx, candidate.root, candidate.path)
		if err == nil && target != nil {
			return InstancePathDiagnostic{
				ActiveComponent: candidate.effective.ID, MissingSegment: missing.id,
				SourceComponent: candidate.root.ID, SourceTarget: target.ID, Reason: "replaced-component",
			}
		}
	}
	return InstancePathDiagnostic{}
}

func (r *instancePathResolver) resolveInstancePath(ctx context.Context, routing instanceRouting, path []ID,
	findDefinition bool, retired *[]retiredInstancePath) (string, *Node, *Node, error) {
	return r.resolveInstanceLayer(ctx, routing, path, findDefinition, retired, false)
}

func (r *instancePathResolver) resolveInstanceLayer(ctx context.Context, routing instanceRouting, path []ID,
	findDefinition bool, retired *[]retiredInstancePath, structural bool) (string, *Node, *Node, error) {
	if retired != nil && routing.original != routing.root {
		*retired = append(*retired, retiredInstancePath{routing.original, routing.root, path})
		for _, parent := range routing.replacedRoots {
			*retired = append(*retired, retiredInstancePath{parent, routing.root, path})
		}
	}
	var offset int
	if len(path) != 0 && routing.matchesRoot(path[0]) {
		path = path[1:]
		offset = 1
	}
	target := routing.root
	var boundaries []ID
	scopes := []instanceRouteScope{{route: routing}}
	var placement *Node
	var placementRouting instanceRouting
	var enclosing []instanceRouteScope
	scope := target
	for index, step := range path {
		if target.Kind == "INSTANCE" {
			placement, enclosing = target, scopes
			boundaries = append(boundaries, target.ID)
			rootSegment := structural && matchesInstanceSegment(r.componentTarget(target.MainSymbol), step)
			if rootSegment && index == len(path)-1 && !findDefinition {
				return InstancePathKey(boundaries), target, nil, nil
			}
			definition, own, err := r.effectiveNestedDefinition(ctx, target, boundaries, scopes)
			if err != nil {
				return "", nil, nil, err
			}
			rootSegment = rootSegment || structural && own.matchesRoot(step)
			if rootSegment && index == len(path)-1 {
				return InstancePathKey(boundaries), target, definition, nil
			}
			if retired != nil {
				// 失效地址只在当时确实被替换的组件树中查证。
				parents := append([]*Node{own.original, own.root}, own.replacedRoots...)
				for _, scope := range scopes {
					key := InstancePathKey(boundaries[scope.start:])
					parents = append(parents, scope.route.properties[key], scope.route.replacements[key])
					for _, id := range scope.route.previous[key] {
						parents = append(parents, r.document.nodeRef(id))
					}
				}
				for _, parent := range parents {
					if parent != nil && parent != definition {
						*retired = append(*retired, retiredInstancePath{parent, definition, path[index:]})
					}
				}
			}
			if own.dangling {
				return "", nil, nil, missingInstanceDefinition{instance: target.ID, component: definition.ID}
			}
			placementRouting = own
			if definition == own.root && (len(own.replacements) != 0 || len(own.properties) != 0 || len(own.previous) != 0) {
				scopes = append(scopes, instanceRouteScope{route: own, start: len(boundaries)})
			}
			target, scope = definition, definition
			if rootSegment {
				continue
			}
		}
		var err error
		target, err = r.document.findInstanceSegment(ctx, target, step, index == len(path)-1)
		if err != nil {
			if missing, ok := errors.AsType[missingInstanceSegment](err); ok {
				missing.scope, missing.index = scope, index+offset
				if missing.searchRoot == scope {
					missing.own = placementRouting
					missing.replaced = replacedInstanceComponents(routing, placement, scope, placementRouting, boundaries, enclosing)
				}
				return "", nil, nil, missing
			}
			return "", nil, nil, err
		}
	}
	boundaries = append(boundaries, target.ID)
	var definition *Node
	if findDefinition && target.Kind == "INSTANCE" {
		// 组件属性和子层路径使用同一套内外层作用域，继承实例有效的主组件。
		var err error
		definition, _, err = r.effectiveNestedDefinition(ctx, target, boundaries, scopes)
		if err != nil {
			return "", nil, nil, err
		}
	}
	return InstancePathKey(boundaries), target, definition, nil
}

func (r *instancePathResolver) effectiveNestedDefinition(ctx context.Context, target *Node, boundaries []ID,
	scopes []instanceRouteScope) (*Node, instanceRouting, error) {
	var replacement ID
	for _, owner := range scopes {
		if definition := owner.route.replacementFor(InstancePathKey(boundaries[owner.start:])); definition != nil {
			replacement = definition.ID
			break
		}
	}
	own, err := r.nestedRouting(ctx, target, replacement)
	if err != nil {
		return nil, instanceRouting{}, err
	}
	return own.root, own, nil
}

func (r *instancePathResolver) nestedRouting(ctx context.Context, node *Node, replacement ID) (instanceRouting, error) {
	key := [2]ID{node.ID, replacement}
	if cached, ok := r.nested[key]; ok {
		return cached, nil
	}
	if r.active[node.ID] || len(r.active) >= 256 {
		return instanceRouting{}, fmt.Errorf("FIG 实例 %s 的替换路径循环或嵌套过深", node.ID)
	}
	r.active[node.ID] = true
	defer delete(r.active, node.ID)
	_, result, err := r.instanceStructureRouting(ctx, node, replacement)
	if err != nil {
		return instanceRouting{}, err
	}
	r.nested[key] = result
	return result, nil
}

func (r *instancePathResolver) instanceStructureRouting(ctx context.Context, node *Node, replacement ID) (InstanceGeometry, instanceRouting, error) {
	swaps, rows, err := r.document.instanceStructure(ctx, node.ID)
	if err != nil {
		return InstanceGeometry{}, instanceRouting{}, err
	}
	geometry := InstanceGeometry{Owner: node.ID, Definition: node.MainSymbol, Overrides: swaps, structuralRows: rows}
	routing, err := r.routing(ctx, geometry, replacement)
	return geometry, routing, err
}

func (d *Document) instanceStructure(ctx context.Context, id ID) (map[string]InstanceEdit, []InstanceEdit, error) {
	var result map[string]InstanceEdit
	var rows []InstanceEdit
	err := d.VisitFields(ctx, id, func(field *kiwi.Field, raw []byte) error {
		if field.Name != "symbolData" {
			return nil
		}
		return visitRecord(ctx, field, raw, func(field *kiwi.Field, raw []byte) error {
			if field.Name != "symbolOverrides" {
				return nil
			}
			return field.VisitRecords(ctx, raw, func(def *kiwi.Definition, raw []byte) error {
				var pathBytes []byte
				var replacement *ID
				var assignments []any
				if err := def.Visit(ctx, raw, func(field *kiwi.Field, data []byte) error {
					switch field.Name {
					case "guidPath":
						pathBytes = data
					case "overriddenSymbolID":
						target, err := readID(ctx, field, data)
						replacement = &target
						return err
					case "componentPropAssignments":
						value, err := field.DecodeValue(ctx, data, 65_536)
						assignments, _ = value.([]any)
						return err
					}
					return nil
				}); err != nil {
					return err
				}
				if replacement == nil && len(assignments) == 0 {
					return nil
				}
				if pathBytes == nil {
					return nil
				}
				path, err := readInstancePath(ctx, def.Field("guidPath"), pathBytes)
				if err != nil {
					return err
				}
				if result == nil {
					result = make(map[string]InstanceEdit)
				}
				key := InstancePathKey(path)
				rows = append(rows, InstanceEdit{Path: path, Replacement: replacement, ComponentAssignments: assignments})
				edit := result[key]
				edit.Path = path
				if replacement != nil {
					edit.Replacement = replacement
				}
				edit.ComponentAssignments = append(edit.ComponentAssignments, assignments...)
				result[key] = edit
				return nil
			})
		})
	})
	return result, rows, err
}

type missingInstanceSegment struct {
	id         ID
	terminal   bool
	index      int
	scope      *Node
	searchRoot *Node
	own        instanceRouting
	replaced   []ID
}

func (e missingInstanceSegment) Error() string {
	return fmt.Sprintf("作用域 %s 中图层或覆盖键 %s 未匹配", e.searchRoot.ID, e.id)
}

type ambiguousInstanceSegment struct{ scope, segment, first, second ID }

func (e ambiguousInstanceSegment) Error() string {
	return fmt.Sprintf("作用域 %s 中标识 %s 同时匹配图层 %s 和 %s", e.scope, e.segment, e.first, e.second)
}

type missingInstanceDefinition struct{ instance, component ID }

func (e missingInstanceDefinition) Error() string {
	return fmt.Sprintf("实例 %s 的主组件 %s 不存在", e.instance, e.component)
}

func (d *Document) withDependencyEvidence(ctx context.Context, err error) error {
	missing, ok := errors.AsType[missingInstanceDefinition](err)
	if ok {
		if node := d.nodeRef(missing.instance); node != nil && node.HasSymbol {
			return d.missingComponent(ctx, missing.instance, missing.component)
		}
	}
	return err
}

func (d *Document) findInstanceSegment(ctx context.Context, root *Node, step ID, terminal bool) (*Node, error) {
	pending := slices.Clone(root.Children)
	var match *Node
	for len(pending) != 0 {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		id := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		candidate := d.nodeRef(id)
		if candidate == nil {
			return nil, fmt.Errorf("图层 %s 缺失", id)
		}
		if matchesInstanceSegment(candidate, step) {
			if match != nil {
				return nil, ambiguousInstanceSegment{scope: root.ID, segment: step, first: match.ID, second: candidate.ID}
			}
			match = candidate
		}
		if candidate.Kind != "INSTANCE" {
			pending = append(pending, candidate.Children...)
		}
	}
	if match == nil {
		return nil, missingInstanceSegment{id: step, terminal: terminal, searchRoot: root}
	}
	return match, nil
}

func matchesInstanceSegment(node *Node, id ID) bool {
	return node.ID == id || (node.OverrideKey != nil && *node.OverrideKey == id)
}
