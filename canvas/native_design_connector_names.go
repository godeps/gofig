package canvas

import (
	"fmt"
	"slices"

	figcodec "github.com/godeps/gofig/codec"
)

func (s *nativeSession) resolveAuthoredConnectors(doc *figcodec.Document, roots []designElement, ids []figcodec.ID) ([]string, error) {
	var containsConnector func(designElement) bool
	containsConnector = func(n designElement) bool {
		return n.tag == "Connector" || slices.ContainsFunc(n.children, containsConnector)
	}
	if !slices.ContainsFunc(roots, containsConnector) {
		return nil, nil
	}
	byName := map[string][]figcodec.ID{}
	type pending struct {
		id    figcodec.ID
		props map[string]any
	}
	var connectors []pending
	var collect func(designElement, figcodec.ID) error
	collect = func(element designElement, id figcodec.ID) error {
		n, ok := doc.Node(id)
		if !ok {
			return fmt.Errorf("Missing rendered layer %s.", id)
		}
		if element.tag == "Connector" {
			connectors = append(connectors, pending{id, element.props})
			return nil
		}
		byName[n.Name] = append(byName[n.Name], id)
		switch element.tag {
		case "Text", "Sticky", "Shape", "Instance":
			// 内联段落、白板文字以及实例的继承层不属于本次创建的独立 JSX 子图层。
		default:
			if len(n.Children) != len(element.children) {
				return fmt.Errorf("Cannot match rendered children of %s.", n.Name)
			}
			for j, child := range element.children {
				if err := collect(child, n.Children[j]); err != nil {
					return err
				}
			}
		}
		return nil
	}
	for i, root := range roots {
		if err := collect(root, ids[i]); err != nil {
			return nil, err
		}
	}
	var warnings []string
	for _, c := range connectors {
		var targets [2]*figcodec.ID
		var magnets [2]string
		for i, side := range []string{"from", "to"} {
			name, ok := c.props[side].(string)
			if !ok {
				continue
			}
			candidates := byName[name]
			if len(candidates) == 0 {
				warnings = append(warnings, fmt.Sprintf("<Connector> %s=%q names no layer.", side, name))
				continue
			}
			if len(candidates) > 1 {
				warnings = append(warnings, fmt.Sprintf("<Connector> %s=%q names %d layers and joins the first.", side, name, len(candidates)))
			}
			targets[i] = &candidates[0]
			var err error
			magnets[i], err = designEnum(c.props, side+"Side", "AUTO", "TOP", "RIGHT", "BOTTOM", "LEFT", "CENTER")
			if err != nil {
				return nil, err
			}
		}
		if err := doc.ResolveAuthoredConnector(s.ctx, c.id, targets, magnets); err != nil {
			return nil, err
		}
	}
	return warnings, nil
}
