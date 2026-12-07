package prepare

import (
	"maps"
	"slices"
	"strings"

	figcodec "github.com/godeps/gofig/codec"
)

// 组件模板可能多次换件。这里记录外层放置实际声明过的布局字段及组件属性，
// 让下一次换件仅从先前放置继承这些声明，其余字段仍取新主组件。
type placedLayoutClaims struct {
	Fields      []string
	Assignments []any
}

func (c placedLayoutClaims) with(edit figcodec.InstanceEdit, fields []preparedEntry) placedLayoutClaims {
	var added []string
	for _, entry := range fields {
		key, _ := entry[0].(string)
		switch key {
		case "itemSpacing", "counterAxisSpacing", "paddingTop", "paddingRight", "paddingBottom", "paddingLeft",
			"primaryAxisSizing", "counterAxisSizing", "primaryAxisAlign", "counterAxisAlign", "layoutGrow", "layoutAlignSelf", "layoutPositioning":
		default:
			field, found := strings.CutPrefix(key, "boundVariables/")
			if !found || strings.Contains(field, "/") {
				continue
			}
		}
		if !slices.Contains(c.Fields, key) && !slices.Contains(added, key) {
			added = append(added, key)
		}
	}
	if len(added) != 0 {
		c.Fields = slices.Concat(c.Fields, added)
	}
	if len(edit.ComponentAssignments) != 0 {
		c.Assignments = slices.Concat(c.Assignments, edit.ComponentAssignments)
	}
	return c
}

func (c placedLayoutClaims) restore(layer, prior map[string]any) {
	if len(c.Fields) > 0 {
		bound, _ := layer["boundVariables"].(map[string]string)
		scales, _ := layer["variableBindingScales"].(map[string]float64)
		oldBound, _ := prior["boundVariables"].(map[string]string)
		oldScales, _ := prior["variableBindingScales"].(map[string]float64)
		nextBound, nextScales := make(map[string]string), make(map[string]float64)
		maps.Copy(nextBound, bound)
		maps.Copy(nextScales, scales)
		for _, key := range c.Fields {
			if name, binding := strings.CutPrefix(key, "boundVariables/"); binding {
				delete(nextBound, name)
				delete(nextScales, name)
				if id, exists := oldBound[name]; exists {
					nextBound[name] = id
				}
				if scale, exists := oldScales[name]; exists {
					nextScales[name] = scale
				}
			} else if value, exists := prior[key]; exists {
				layer[key] = value
			} else {
				delete(layer, key)
			}
		}
		if len(nextBound) != 0 || bound != nil {
			layer["boundVariables"] = nextBound
		}
		if len(nextScales) != 0 || scales != nil {
			layer["variableBindingScales"] = nextScales
		}
	}
	if len(c.Assignments) != 0 {
		old, _ := layer["componentPropertyAssignments"].(map[string]string)
		result := make(map[string]string, len(old)+len(c.Assignments))
		maps.Copy(result, old)
		maps.Copy(result, componentAssignments(c.Assignments))
		layer["componentPropertyAssignments"] = result
	}
}
