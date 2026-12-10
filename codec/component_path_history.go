package codec

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
)

// InstancePathDiagnostic 保留确认为历史声明的原路径，以及不能向活动树应用的结构证据。
type InstancePathDiagnostic struct {
	Owner, ActiveComponent, SourceComponent, SourceTarget, MissingSegment ID
	Path                                                                  []ID
	Record                                                                string // property、assignment 或 derived。
	Reason                                                                string // detached-assignment、foreign-instance、replaced-component 或 missing-target。
}

// 替换历史只来自该放置边界实际读取的主组件和属性决策。
func replacedInstanceComponents(routing instanceRouting, placement, effective *Node, own instanceRouting,
	boundaries []ID, scopes []instanceRouteScope) []ID {
	var replaced []ID
	add := func(id ID) {
		if id != effective.ID && !slices.Contains(replaced, id) {
			replaced = append(replaced, id)
		}
	}
	addRootHistory := func(route instanceRouting) {
		for _, node := range []*Node{route.original, route.priorRoot, route.root} {
			if node != nil {
				add(node.ID)
			}
		}
		for _, node := range route.replacedRoots {
			add(node.ID)
		}
	}
	if placement == nil {
		addRootHistory(routing)
		return replaced
	}
	add(placement.MainSymbol)
	addRootHistory(own)
	for _, scope := range scopes {
		key := InstancePathKey(boundaries[scope.start:])
		for _, id := range scope.route.previous[key] {
			add(id)
		}
		if property := scope.route.properties[key]; property != nil {
			add(property.ID)
		}
		if explicit := scope.route.replacements[key]; explicit != nil {
			add(explicit.ID)
		}
	}
	return replaced
}

func (r *instancePathResolver) historicalPath(ctx context.Context, routing instanceRouting, geometry InstanceGeometry,
	edit InstanceEdit, missing missingInstanceSegment, derived bool) (InstancePathDiagnostic, error) {
	var proof InstancePathDiagnostic
	if missing.searchRoot != missing.scope || edit.Replacement != nil || len(edit.ComponentAssignments) != 0 {
		return proof, nil
	}
	proof = InstancePathDiagnostic{
		Owner: geometry.Owner, ActiveComponent: missing.scope.ID, MissingSegment: missing.id,
		Path: slices.Clone(edit.Path), Record: "property",
	}
	if derived {
		proof.Record = "derived"
	}
	rest := edit.Path[missing.index:]
	d := r.document
	// TS 先用实际被替换的组件验证该后缀。旧声明仍留在放置的源记录中。
	for _, id := range missing.replaced {
		root := d.nodeRef(id)
		if root == nil || root.Kind != "SYMBOL" {
			continue
		}
		target, err := d.sourceInstancePath(ctx, root, rest)
		if err != nil {
			return InstancePathDiagnostic{}, err
		}
		if target != nil {
			if proof.Reason != "" {
				return InstancePathDiagnostic{}, fmt.Errorf("历史路径在主组件 %s 和 %s 分别匹配 %s 和 %s",
					proof.SourceComponent, root.ID, proof.SourceTarget, target.ID)
			}
			proof.Reason, proof.SourceComponent, proof.SourceTarget = "replaced-component", root.ID, target.ID
		}
	}
	if proof.Reason == "" && derived {
		isSlot, err := r.slotCachePath(ctx, geometry, edit, missing)
		if err != nil {
			return InstancePathDiagnostic{}, err
		}
		if isSlot {
			proof.Reason = "missing-target"
			proof.SourceTarget = missing.id
			return proof, nil
		}
		component, target, found, err := d.variantTextCache(ctx, geometry, edit, missing)
		if err != nil {
			return InstancePathDiagnostic{}, err
		}
		if found {
			proof.Reason, proof.SourceComponent, proof.SourceTarget = "replaced-variant-text", component, target
		}
	}
	if proof.Reason != "" || derived {
		return proof, nil
	}
	if len(edit.Parameters) != 0 || len(edit.Consumption) != 0 {
		return InstancePathDiagnostic{}, nil
	}

	// 有独立赋值的旧分支仍要验证赋值的属性定义和主件，哪怕活动树没有目标。
	if missing.index == 0 && len(rest) > 1 && d.nodeRef(missing.id) == nil &&
		len(geometry.Overrides[missing.id.String()].ComponentAssignments) != 0 {
		if routing.rootExplicit || len(routing.replacements) != 0 || len(rest) > 3 {
			return InstancePathDiagnostic{}, nil
		}
		return r.detachedAssignmentPath(ctx, geometry, proof)
	}
	if missing.index != 0 && len(rest) == 2 && missing.own.root == missing.scope && fillStyleOnly(edit) {
		resolved, err := r.foreignInstancePath(ctx, routing, proof, missing)
		if err != nil || resolved.Reason != "" {
			return resolved, err
		}
	}
	if component, target, found, err := r.historicalIconStroke(ctx, routing, geometry, edit, missing); err != nil {
		return InstancePathDiagnostic{}, err
	} else if found {
		proof.Reason, proof.SourceComponent, proof.SourceTarget = "inactive-icon-stroke", component, target
		return proof, nil
	}
	return d.unaddressedPropertyPath(ctx, proof, rest)
}

// 已解码的作者覆盖只有在活动组件边界内零命中时才到这里。末段可以是
// 已删除的 GUID；中间段还须由独立源实例证明旧分支存在。
func (d *Document) unaddressedPropertyPath(ctx context.Context, proof InstancePathDiagnostic, rest []ID) (InstancePathDiagnostic, error) {
	sourceIndex := 0
	if d.nodeRef(rest[0]) == nil {
		if len(rest) == 1 {
			proof.Reason = "missing-target"
			return proof, nil
		}
		sourceIndex = 1
	}
	prior, source, err := d.historicalSourceInstance(ctx, rest[sourceIndex], proof.ActiveComponent)
	if prior == nil || err != nil {
		return InstancePathDiagnostic{}, err
	}
	if err := d.checkHistoricalInstanceBase(prior); err != nil {
		return InstancePathDiagnostic{}, err
	}
	proof.Reason, proof.SourceComponent = "missing-target", source.ID
	if sourceIndex == len(rest)-1 {
		proof.SourceTarget = prior.ID
	}
	return proof, nil
}

func (g *InstanceGeometry) recordHistoricalPath(proof InstancePathDiagnostic) {
	if proof.Record == "property" {
		g.UnmatchedHistoricalOverrides = append(g.UnmatchedHistoricalOverrides, InstancePathKey(proof.Path))
	}
	g.HistoricalPaths = append(g.HistoricalPaths, proof)
	if proof.Reason != "detached-assignment" {
		return
	}
	for i := range g.HistoricalPaths {
		previous := &g.HistoricalPaths[i]
		if previous.Record == "assignment" && len(previous.Path) == 1 && previous.Path[0] == proof.MissingSegment {
			previous.Reason = proof.Reason
			previous.SourceComponent = proof.SourceComponent
			return
		}
	}
}

func (r *instancePathResolver) detachedAssignmentPath(ctx context.Context, geometry InstanceGeometry,
	proof InstancePathDiagnostic) (InstancePathDiagnostic, error) {
	path := proof.Path
	d := r.document
	prior, source, err := d.historicalSourceInstance(ctx, path[1], proof.ActiveComponent)
	if prior == nil || err != nil {
		return InstancePathDiagnostic{}, err
	}
	assignment := geometry.Overrides[InstancePathKey(path[:1])]
	property, selected := historicalSwapAssignment(assignment)
	if selected == (ID{}) {
		return InstancePathDiagnostic{}, nil
	}
	ref, found, err := r.definitions.archivedSwapReference(ctx, prior, source)
	if err != nil || !found || ref != property {
		return InstancePathDiagnostic{}, err
	}
	if err := d.checkHistoricalInstanceBase(prior); err != nil {
		return InstancePathDiagnostic{}, err
	}
	definition := d.nodeRef(selected)
	if definition == nil {
		return InstancePathDiagnostic{}, fmt.Errorf("历史组件赋值引用的主组件 %s 不存在", selected)
	}
	if definition.Kind != "SYMBOL" {
		return InstancePathDiagnostic{}, fmt.Errorf("历史组件赋值的主组件 %s 无效", selected)
	}
	target := prior
	if len(path) == 3 {
		target, err = d.sourceInstancePath(ctx, definition, path[2:])
		if err != nil || target == nil {
			return InstancePathDiagnostic{}, err
		}
	}
	proof.Reason, proof.SourceComponent, proof.SourceTarget = "detached-assignment", source.ID, target.ID
	return proof, nil
}

func (r *instancePathResolver) foreignInstancePath(ctx context.Context, routing instanceRouting, proof InstancePathDiagnostic,
	missing missingInstanceSegment) (InstancePathDiagnostic, error) {
	d := r.document
	prior, source, err := d.historicalSourceInstance(ctx, missing.id, proof.ActiveComponent)
	if prior == nil || err != nil {
		return InstancePathDiagnostic{}, err
	}
	_, found, err := r.definitions.archivedSwapReference(ctx, prior, source)
	if err != nil || !found {
		return InstancePathDiagnostic{}, err
	}
	if err := d.checkHistoricalInstanceBase(prior); err != nil {
		return InstancePathDiagnostic{}, err
	}
	path, leaf := proof.Path, proof.Path[len(proof.Path)-1]
	// 叶 GUID 必须由该放置自己的活动换件选择解释。旧中段有独立父链，
	// 因此仅证明这个地址已失效，即使活动分支下有同一叶也不转移覆盖。
	for _, key := range slices.Sorted(maps.Keys(missing.own.properties)) {
		definition := missing.own.properties[key]
		active, err := ParseID(key)
		if err != nil || definition.ID == prior.MainSymbol {
			continue
		}
		node := d.nodeRef(active)
		if node == nil || node.Kind != "INSTANCE" || node.MainSymbol == definition.ID {
			continue
		}
		candidate := append(slices.Clone(path[:missing.index]), active, leaf)
		_, target, _, err := r.resolveInstancePath(ctx, routing, candidate, false, nil)
		if _, absent := errors.AsType[missingInstanceSegment](err); absent {
			continue
		}
		if err != nil {
			return InstancePathDiagnostic{}, err
		}
		if target.ID != leaf || target.Kind != "VECTOR" {
			continue
		}
		if proof.Reason != "" {
			return InstancePathDiagnostic{}, fmt.Errorf("历史路径 %s 的叶 %s 有多个活动放置", InstancePathKey(path), leaf)
		}
		proof.Reason, proof.SourceComponent, proof.SourceTarget = "foreign-instance", source.ID, prior.ID
	}
	return proof, nil
}

func (d *Document) checkHistoricalInstanceBase(instance *Node) error {
	definition := d.nodeRef(instance.MainSymbol)
	if definition == nil {
		return fmt.Errorf("独立历史实例 %s 的主组件 %s 不存在", instance.ID, instance.MainSymbol)
	}
	if definition.Kind != "SYMBOL" {
		return fmt.Errorf("历史实例 %s 的主组件 %s 无效", instance.ID, definition.ID)
	}
	return nil
}

// sourceInstancePath 用 TS 的源路径规则验证被替换组件内的地址，只沿原始主组件引用跨界。
func (d *Document) sourceInstancePath(ctx context.Context, root *Node, path []ID) (*Node, error) {
	if len(path) != 0 && matchesInstanceSegment(root, path[0]) {
		path = path[1:]
	}
	target := root
	for i, id := range path {
		if target.Kind == "INSTANCE" {
			instance := target
			target = d.nodeRef(instance.MainSymbol)
			if target == nil {
				return nil, missingInstanceDefinition{instance: instance.ID, component: instance.MainSymbol}
			}
			if target.Kind != "SYMBOL" {
				return nil, fmt.Errorf("历史路径的实例 %s 引用无效主组件 %s", instance.ID, target.ID)
			}
		}
		var err error
		target, err = d.findInstanceSegment(ctx, target, id, i == len(path)-1)
		if _, absent := errors.AsType[missingInstanceSegment](err); absent {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		if i < len(path)-1 && target.Kind != "INSTANCE" {
			return nil, nil
		}
	}
	return target, nil
}

func (d *Document) historicalSourceInstance(ctx context.Context, id, active ID) (instance, source *Node, err error) {
	instance = d.nodeRef(id)
	if instance == nil || instance.Kind != "INSTANCE" || !instance.HasSymbol {
		return nil, nil, nil
	}
	for parent := instance; parent.HasParent; {
		parent = d.nodeRef(parent.Parent)
		if parent == nil || parent.Kind == "INSTANCE" {
			break
		}
		if parent.Kind == "SYMBOL" {
			if parent.ID == active {
				break
			}
			target, err := d.findInstanceSegment(ctx, parent, id, true)
			if _, absent := errors.AsType[missingInstanceSegment](err); absent {
				return nil, nil, nil
			}
			if target == instance {
				return instance, parent, nil
			}
			return nil, nil, err
		}
	}
	return nil, nil, nil
}

func fillStyleOnly(edit InstanceEdit) bool {
	if len(edit.FillStyle) != 1 {
		return false
	}
	if _, ok := ComponentPropertyID(edit.FillStyle["guid"]); !ok {
		return false
	}
	edit.Path, edit.FillStyle = nil, nil
	// 解码器用此标记区分样式声明与同一条记录内的显式填充。
	edit.FillStyleOnly = false
	return reflect.ValueOf(edit).IsZero()
}

func historicalSwapAssignment(edit InstanceEdit) (property, selected ID) {
	if !assignmentOnly(edit) || len(edit.ComponentAssignments) != 1 {
		return ID{}, ID{}
	}
	row, _ := edit.ComponentAssignments[0].(map[string]any)
	def, ok := ComponentPropertyID(row["defID"])
	if !ok {
		return ID{}, ID{}
	}
	literal, _ := row["value"].(map[string]any)
	id, ok := ComponentPropertyID(literal["guidValue"])
	if !ok || len(literal) != 1 {
		return ID{}, ID{}
	}
	if len(row) == 2 {
		return def, id
	}
	variable, _ := row["varValue"].(map[string]any)
	value, _ := variable["value"].(map[string]any)
	symbol, _ := value["symbolIdValue"].(map[string]any)
	other, ok := ComponentPropertyID(symbol["guid"])
	if len(row) == 3 && len(variable) == 3 && len(value) == 1 && len(symbol) == 1 &&
		variable["dataType"] == "SYMBOL_ID" && variable["resolvedDataType"] == "SYMBOL_ID" && ok && other == id {
		return def, id
	}
	return ID{}, ID{}
}

// 旧嵌套图标可以同时保存两套路径。只有源记录能证实旧分支已断开，
// 且另有独立生效的同值声明时，才把旧覆盖留作诊断。
func (r *instancePathResolver) historicalSwapOverrides(ctx context.Context, geometry InstanceGeometry, routing instanceRouting) (map[string]InstancePathDiagnostic, error) {
	if routing.root != routing.original || len(routing.replacements) != 0 || len(routing.properties) != 1 {
		return nil, nil
	}
	d := r.document
	var active *Node
	var selected *Node
	for path, definition := range routing.properties {
		id, err := ParseID(path)
		if err != nil {
			return nil, nil
		}
		active, selected = d.nodeRef(id), definition
	}
	if active == nil || active.Kind != "INSTANCE" {
		return nil, nil
	}
	activeName := geometry.Overrides[active.ID.String()]
	if activeName.Name == nil || activeName.OverrideLevel == nil || *activeName.OverrideLevel != 1 {
		return nil, nil
	}
	var result map[string]InstancePathDiagnostic
	for key, edit := range geometry.Overrides {
		if edit.Replacement != nil {
			return nil, nil
		}
		if len(edit.Path) != 3 || !historicalVectorOverride(edit) {
			continue
		}
		missing, priorID, leafID := edit.Path[0], edit.Path[1], edit.Path[2]
		prior := d.nodeRef(priorID)
		if d.nodeRef(missing) != nil || prior == nil || prior.Kind != "INSTANCE" || prior == active ||
			!prior.HasSymbol || prior.MainSymbol != active.MainSymbol {
			continue
		}
		assignment := geometry.Overrides[missing.String()]
		if len(assignment.ComponentAssignments) != 1 || !assignmentOnly(assignment) {
			continue
		}
		ancestorPath := InstancePathKey(edit.Path[:2])
		oldName := geometry.Overrides[ancestorPath]
		activePath := []ID{active.ID, leafID}
		current := geometry.Overrides[InstancePathKey(activePath)]
		if !historicalNameOverride(oldName, *activeName.Name) || current.OverrideLevel == nil ||
			*current.OverrideLevel != 1 || !sameHistoricalVectorFields(edit, current) {
			continue
		}
		_, _, _, err := r.resolveInstancePath(ctx, routing, []ID{missing}, false, nil)
		if _, unmatched := errors.AsType[missingInstanceSegment](err); !unmatched {
			continue
		}
		_, leaf, _, err := r.resolveInstancePath(ctx, routing, activePath, false, nil)
		if err != nil || leaf.ID != leafID || leaf.Kind != "VECTOR" {
			continue
		}
		source, err := r.confirmHistoricalSwap(ctx, geometry.Owner, routing.root, prior, active, selected, assignment)
		if err != nil {
			return nil, err
		}
		if source != nil {
			if result == nil {
				result = make(map[string]InstancePathDiagnostic)
			}
			proof := InstancePathDiagnostic{
				Owner: geometry.Owner, ActiveComponent: routing.root.ID, MissingSegment: missing,
				SourceComponent: source.ID, SourceTarget: prior.ID, Path: slices.Clone(oldName.Path),
				Record: "property", Reason: "detached-assignment",
			}
			result[ancestorPath] = proof
			proof.Path, proof.SourceTarget = slices.Clone(edit.Path), leafID
			result[key] = proof
		}
	}
	return result, ctx.Err()
}

func historicalNameOverride(edit InstanceEdit, expected string) bool {
	if edit.OverrideLevel == nil || *edit.OverrideLevel != 2 || edit.Name == nil || *edit.Name != expected {
		return false
	}
	edit.Path, edit.OverrideLevel, edit.Name = nil, nil, nil
	return reflect.ValueOf(edit).IsZero()
}

func historicalVectorOverride(edit InstanceEdit) bool {
	if edit.OverrideLevel == nil || *edit.OverrideLevel != 2 || len(edit.FillPaints) == 0 || edit.FillStyle == nil ||
		len(edit.Typography) != 2 || edit.Typography["fontSize"] == nil || edit.Typography["fontVariations"] == nil {
		return false
	}
	edit.Path, edit.OverrideLevel, edit.FillPaints, edit.FillStyle, edit.Typography = nil, nil, nil, nil, nil
	return reflect.ValueOf(edit).IsZero()
}

func sameHistoricalVectorFields(old, current InstanceEdit) bool {
	old.Path, old.OverrideLevel = nil, nil
	current.Path, current.OverrideLevel = nil, nil
	return reflect.DeepEqual(old, current)
}

func (r *instancePathResolver) confirmHistoricalSwap(ctx context.Context, owner ID, root, prior, active, selected *Node, assignment InstanceEdit) (*Node, error) {
	d := r.document
	_, priorDefinition, err := d.historicalSourceInstance(ctx, prior.ID, root.ID)
	if err != nil || priorDefinition == nil || d.nodeRef(prior.MainSymbol) == nil {
		return nil, err
	}
	for _, layer := range []*Node{prior, active} {
		own, err := r.nestedRouting(ctx, layer, ID{})
		if err != nil {
			return nil, err
		}
		if own.root.ID != layer.MainSymbol || len(own.replacements) != 0 || len(own.properties) != 0 {
			return nil, nil
		}
	}
	oldRef, hasOldRef, err := r.definitions.archivedSwapReference(ctx, prior, priorDefinition)
	if err != nil {
		return nil, err
	}
	activeRef, hasActiveRef, err := r.definitions.archivedSwapReference(ctx, active, root)
	if err != nil {
		return nil, err
	}
	if !hasOldRef || !hasActiveRef || oldRef == activeRef {
		return nil, nil
	}
	oldValue := ComponentPropertyAssignments(assignment.ComponentAssignments)[oldRef].Symbol
	if oldValue == nil || *oldValue != selected.ID {
		return nil, nil
	}
	rows, err := d.instanceAssignments(ctx, owner)
	if err != nil {
		return nil, err
	}
	assignments := ComponentPropertyAssignments(rows)
	_, hasOldAssignment := assignments[oldRef]
	activeValue := assignments[activeRef].Symbol
	if hasOldAssignment || activeValue == nil || *activeValue != selected.ID {
		return nil, nil
	}
	return priorDefinition, nil
}

// 以参数映射及已补全的源定义证明赋值属于这个组件，旧 property ID 不跨组件重绑。
func (r *ComponentDefinitionResolver) archivedSwapReference(ctx context.Context, layer, definition *Node) (ID, bool, error) {
	d := r.document
	refs, err := d.componentReferences(ctx, layer.ID)
	if err != nil {
		return ID{}, false, err
	}
	var ref ID
	var found bool
	for _, candidate := range refs {
		if candidate.Field == "OVERRIDDEN_SYMBOL_ID" {
			if found {
				return ID{}, false, nil
			}
			ref, found = candidate.ID, true
		}
	}
	if !found {
		return ID{}, false, nil
	}
	var matches int
	var instanceSwap bool
	err = r.propertyDefinitions(ctx, definition.ID, func(row map[string]any) {
		if id, ok := ComponentPropertyID(row["id"]); ok && id == ref {
			matches++
			instanceSwap = row["isDeleted"] != true && row["type"] == "INSTANCE_SWAP"
		}
	})
	return ref, matches == 1 && instanceSwap && err == nil, err
}
