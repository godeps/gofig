package canvas

import (
	"container/heap"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	figcodec "github.com/godeps/gofig/codec"
)

// 区域和组件共用 Frame 的尺寸、样式及排版。写回原生类型后，实例仍引用独立主组件。
func (s *nativeSession) addDefinition(doc *figcodec.Document, parent figcodec.ID, node designElement) (figcodec.ID, error) {
	role := map[string]string{"Section": "SECTION", "Component": "SYMBOL", "ComponentSet": "COMPONENT_SET", "Instance": "INSTANCE"}[node.tag]
	frame := node
	frame.tag = "Frame"
	frame.props = maps.Clone(node.props)
	if frame.props == nil {
		frame.props = make(map[string]any)
	}
	var definition *figcodec.ID
	var exposed bool
	var overrides map[string]any
	var assignments []authorAssignment
	if role == "INSTANCE" {
		if len(node.children) != 0 {
			return figcodec.ID{}, errors.New("An Instance refers to its component's children.")
		}
		var reference string
		for _, key := range []string{"component", "componentId", "of"} {
			if v, ok := frame.props[key]; ok && reference == "" {
				reference, _ = v.(string)
			}
			delete(frame.props, key)
		}
		master, err := lookupRenderedComponent(doc, reference, frame.props)
		if err != nil {
			return figcodec.ID{}, err
		}
		definition = &master.ID
		if raw, ok := frame.props["overrides"]; ok {
			if raw != nil {
				var valid bool
				overrides, valid = raw.(map[string]any)
				if !valid {
					return figcodec.ID{}, errors.New("Instance overrides requires a literal object.")
				}
			}
			delete(frame.props, "overrides")
		}
		assignments, err = s.designInstanceAssignments(doc, master, frame.props)
		if err != nil {
			return figcodec.ID{}, err
		}
		if v, ok := frame.props["exposed"]; ok {
			var valid bool
			exposed, valid = v.(bool)
			if !valid {
				return figcodec.ID{}, errors.New("Instance exposed requires a boolean.")
			}
			delete(frame.props, "exposed")
		}
		if frame.props["w"] == nil && frame.props["width"] == nil {
			frame.props["w"] = float64(master.Width)
		}
		if frame.props["h"] == nil && frame.props["height"] == nil {
			frame.props["h"] = float64(master.Height)
		}
		if frame.props["name"] == nil {
			frame.props["name"] = master.Name
		}
	}
	if frame.props["name"] == nil {
		frame.props["name"] = node.tag
	}
	id, err := s.addDesign(doc, parent, frame)
	if err != nil {
		return figcodec.ID{}, err
	}
	if err := doc.DeclareDesignContainer(s.ctx, id, role, definition, exposed); err != nil {
		return id, err
	}
	if err := s.applyNamedOverrides(doc, id, overrides); err != nil {
		return id, err
	}
	for _, assignment := range assignments {
		if target, ok := assignment.value.(figcodec.ID); ok {
			err = doc.AssignInstanceSwap(s.ctx, id, assignment.property, target)
		} else {
			err = doc.SetComponentProperty(s.ctx, id, assignment.property, assignment.value)
		}
		if err != nil {
			return id, err
		}
	}
	return id, nil
}

func lookupRenderedComponent(doc *figcodec.Document, reference string, props map[string]any) (figcodec.Node, error) {
	var found figcodec.Node
	if id, err := figcodec.ParseID(reference); err == nil {
		v, ok := doc.Node(id)
		if ok && (v.Kind == "SYMBOL" || v.ComponentSet) {
			found = v
		}
	}
	if found.Kind == "" {
		for _, id := range doc.Nodes() {
			n, _ := doc.Node(id)
			if reference != "" && n.Name == reference && (n.Kind == "SYMBOL" || n.ComponentSet) {
				if found.Kind == "" || n.Kind == "SYMBOL" {
					found = n
				}
				if n.Kind == "SYMBOL" {
					break
				}
			}
		}
	}
	if found.Kind == "" {
		return found, fmt.Errorf("Instance component not found: %s", reference)
	}
	if !found.ComponentSet {
		return found, nil
	}
	var variants []figcodec.Node
	axes := make(map[string]bool)
	for _, id := range found.Children {
		n, _ := doc.Node(id)
		if n.Kind != "SYMBOL" {
			continue
		}
		variants = append(variants, n)
		for k := range componentVariantValues(n.Name) {
			axes[k] = true
		}
	}
	requested := make(map[string]string)
	for k := range axes {
		if v, ok := props[k]; ok && !designPropSupported("Frame", k) {
			switch x := v.(type) {
			case string:
				requested[k] = x
			case float64, bool:
				requested[k] = fmt.Sprint(x)
			default:
				return found, fmt.Errorf("Variant %s requires a string, number or boolean.", k)
			}
			delete(props, k)
		}
	}
	for _, variant := range variants {
		good := true
		values := componentVariantValues(variant.Name)
		for k, v := range requested {
			if values[k] != v {
				good = false
				break
			}
		}
		if good {
			return variant, nil
		}
	}
	return found, fmt.Errorf("No matching component variant in %s.", found.Name)
}

func componentVariantValues(name string) map[string]string {
	values := make(map[string]string)
	for entry := range strings.SplitSeq(name, ",") {
		key, value, ok := strings.Cut(entry, "=")
		if ok {
			values[strings.TrimSpace(key)] = strings.TrimSpace(value)
		}
	}
	return values
}

// 为同一次静态 JSX 的前向组件引用先建依赖，返回时按原有 JSX 顺序写回 sibling 位置。
func (s *nativeSession) addDesignChildren(doc *figcodec.Document, parent figcodec.ID, children []designElement) ([]figcodec.ID, error) {
	ids := make([]figcodec.ID, len(children))
	if len(children) == 0 {
		return ids, nil
	}
	order := componentCreationOrder(children)
	if order == nil {
		for i, child := range children {
			id, err := s.addDesignChild(doc, parent, child)
			if err != nil {
				return nil, err
			}
			ids[i] = id
		}
		return ids, nil
	}
	n, _ := doc.Node(parent)
	before := len(n.Children)
	for _, i := range order {
		id, err := s.addDesignChild(doc, parent, children[i])
		if err != nil {
			return nil, err
		}
		ids[i] = id
	}
	return ids, doc.InsertLayersAt(s.ctx, parent, ids, before)
}

// 静态 JSX 中不能创建带内部标记的 ref()。普通字面量既不保存到 FIG，也不参与连线。
func (s *nativeSession) addDesignChild(doc *figcodec.Document, parent figcodec.ID, child designElement) (figcodec.ID, error) {
	id, err := s.addDesign(doc, parent, child)
	if err == nil {
		if _, declared := child.props["ref"]; declared {
			n, _ := doc.Node(id)
			s.designWarnings = append(s.designWarnings, fmt.Sprintf("ref on %q is not a ref() and is ignored.", n.Name))
		}
	}
	return id, err
}

type designIndices []int

func (q designIndices) Len() int           { return len(q) }
func (q designIndices) Less(i, j int) bool { return q[i] < q[j] }
func (q designIndices) Swap(i, j int)      { q[i], q[j] = q[j], q[i] }
func (q *designIndices) Push(v any)        { *q = append(*q, v.(int)) }
func (q *designIndices) Pop() any          { old := *q; i := len(old) - 1; v := old[i]; *q = old[:i]; return v }

// 静态 JSX 只允许字符串来源（脚本 ref()/componentProp() 不能通过当前 Agent 入口）。
func componentCreationOrder(children []designElement) []int {
	if len(children) < 2 {
		return nil
	}
	owners := map[string][]int{}
	references := map[int][]string{}
	var collect func(int, designElement)
	collect = func(i int, n designElement) {
		switch n.tag {
		case "Component", "ComponentSet":
			if name, ok := n.props["name"].(string); ok && name != "" {
				owners[name] = append(owners[name], i)
			}
		case "Instance":
			for _, key := range []string{"component", "componentId", "of"} {
				if name, ok := n.props[key].(string); ok {
					references[i] = append(references[i], name)
					break
				}
			}
		}
		for _, c := range n.children {
			collect(i, c)
		}
	}
	for i, c := range children {
		collect(i, c)
	}
	if len(owners) == 0 || len(references) == 0 {
		return nil
	}
	count := make([]int, len(children))
	outgoing := make([][]int, len(children))
	forward := false
	for i, refs := range references {
		seen := map[int]bool{}
		for _, r := range refs {
			for _, owner := range owners[r] {
				if owner == i || seen[owner] {
					continue
				}
				seen[owner] = true
				count[i]++
				outgoing[owner] = append(outgoing[owner], i)
				forward = forward || owner > i
			}
		}
	}
	if !forward {
		return nil
	}
	ready := designIndices{}
	for i, n := range count {
		if n == 0 {
			ready = append(ready, i)
		}
	}
	heap.Init(&ready)
	order := make([]int, 0, len(children))
	for ready.Len() > 0 {
		i := heap.Pop(&ready).(int)
		order = append(order, i)
		for _, j := range outgoing[i] {
			count[j]--
			if count[j] == 0 {
				heap.Push(&ready, j)
			}
		}
	}
	// 闭环通常会在首次解析引用时失败；保留输入顺序同样允许使用原文件中同名的早期定义。
	for i, n := range count {
		if n > 0 {
			order = append(order, i)
		}
	}
	return order
}

type authorAssignment struct {
	property figcodec.ID
	value    any
}

func (s *nativeSession) designInstanceAssignments(doc *figcodec.Document, master figcodec.Node, props map[string]any) ([]authorAssignment, error) {
	defs, err := doc.ComponentPropertiesForAuthoring(s.ctx, master.ID)
	if err != nil {
		return nil, err
	}
	byName := map[string][]map[string]any{}
	byID := map[string]map[string]any{}
	for _, def := range defs {
		id, ok := figcodec.ComponentPropertyID(def["id"])
		if !ok {
			continue
		}
		name, _ := def["name"].(string)
		byName[name] = append(byName[name], def)
		byID[id.String()] = def
	}
	input := map[string]any{}
	for k, v := range props {
		if len(byName[k]) > 0 && !designPropSupported("Frame", k) {
			input[k] = v
			delete(props, k)
		}
	}
	if v, ok := props["properties"]; ok {
		m, valid := v.(map[string]any)
		if !valid {
			return nil, errors.New("Instance properties requires a literal object.")
		}
		maps.Copy(input, m)
		delete(props, "properties")
	}
	var applied []authorAssignment
	for _, k := range slices.Sorted(maps.Keys(input)) {
		def := byID[k]
		if def == nil {
			if len(byName[k]) != 1 {
				return nil, fmt.Errorf("Component property %q must name one property. Use its ID if ambiguous.", k)
			}
			def = byName[k][0]
		}
		id, _ := figcodec.ComponentPropertyID(def["id"])
		var literal string
		switch v := input[k].(type) {
		case string:
			literal = v
		case float64:
			literal = strconv.FormatFloat(v, 'f', -1, 64)
		case bool:
			literal = strconv.FormatBool(v)
		default:
			return nil, fmt.Errorf("Unsupported component assignment for %q.", k)
		}
		var value any = literal
		switch def["type"] {
		case "TEXT":
		case "BOOL", "BOOLEAN":
			if literal != "true" && literal != "false" {
				return nil, fmt.Errorf("Component property %q requires true or false.", k)
			}
			value = literal == "true"
		case "INSTANCE_SWAP":
			source, err := lookupRenderedComponent(doc, literal, nil)
			if err != nil {
				return nil, err
			}
			value = source.ID
		default:
			return nil, fmt.Errorf("Component property %q of type %v cannot be assigned to an instance.", k, def["type"])
		}
		applied = append(applied, authorAssignment{id, value})
	}
	return applied, nil
}

// 先解析全部放置路径，再写入覆盖：名称修改不能把后续覆盖误投到其他图层。
func (s *nativeSession) applyNamedOverrides(doc *figcodec.Document, id figcodec.ID, input map[string]any) error {
	if len(input) == 0 {
		return nil
	}
	byName := map[string][]string{}
	if err := doc.WalkInstance(s.ctx, id, func(o figcodec.InstanceOccurrence, children func() error) error {
		if o.Path != id.String() {
			byName[o.Layer.Name] = append(byName[o.Layer.Name], o.Path)
		}
		return children()
	}); err != nil {
		return err
	}
	changes := map[string]figcodec.OccurrenceContentChange{}
	for _, key := range slices.Sorted(maps.Keys(input)) {
		i := strings.LastIndexByte(key, ':')
		if i < 1 || i == len(key)-1 {
			return fmt.Errorf("Instance override %q requires layer:field.", key)
		}
		paths := byName[key[:i]]
		if len(paths) != 1 {
			return fmt.Errorf("Instance override %q must name exactly one layer.", key)
		}
		path := paths[0]
		change := changes[path]
		field := key[i+1:]
		raw := input[key]
		switch field {
		case "name", "text":
			v, ok := raw.(string)
			if !ok {
				return fmt.Errorf("Instance override %q requires a string.", key)
			}
			if field == "name" {
				change.Name = &v
			} else {
				change.Text = &v
			}
		case "visible":
			v, ok := raw.(bool)
			if !ok {
				return fmt.Errorf("Instance override %q requires a boolean.", key)
			}
			change.Visible = &v
		case "opacity", "fontSize", "fontWeight":
			v, _, err := optionalNumber(map[string]any{field: raw}, field)
			if err != nil {
				return err
			}
			switch field {
			case "opacity":
				change.Opacity = &v
			case "fontSize":
				change.FontSize = &v
			case "fontWeight":
				change.FontWeight = &v
			}
		case "fills":
			paints, err := s.designFills("RECTANGLE", map[string]any{"fills": raw})
			if err != nil {
				return err
			}
			if len(paints) != 1 || paints[0].Kind != "SOLID" || !paints[0].Visible || paints[0].BlendMode != "" && paints[0].BlendMode != "NORMAL" {
				return fmt.Errorf("Instance override %q currently requires one visible solid fill.", key)
			}
			c := paints[0].Color
			c.A *= paints[0].Opacity
			change.Fill = &c
		default:
			return fmt.Errorf("Unsupported instance override field %q.", field)
		}
		changes[path] = change
	}
	for _, path := range slices.Sorted(maps.Keys(changes)) {
		if err := doc.SetOccurrenceContent(s.ctx, path, changes[path]); err != nil {
			return err
		}
	}
	return nil
}
