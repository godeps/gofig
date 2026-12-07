package prepare

import figcodec "github.com/godeps/gofig/codec"

func projectOccurrenceStack(layer map[string]any, stack figcodec.StackLayout) {
	if stack.Direction == "" || stack.Direction == "NONE" || stack.Direction == "GRID" {
		return
	}
	layer["layoutMode"] = stack.Direction
	layer["itemSpacing"], layer["counterAxisSpacing"] = storedValue(stack.Gap, nil), storedValue(stack.CrossGap, nil)
	for i, key := range [...]string{"paddingTop", "paddingRight", "paddingBottom", "paddingLeft"} {
		layer[key] = storedValue(stack.Padding[i], nil)
	}
	primary, counter := stack.HugAxes()
	for i, key := range [...]string{"primaryAxisSizing", "counterAxisSizing"} {
		value := "FIXED"
		if [2]bool{primary, counter}[i] {
			value = "HUG"
		}
		layer[key] = value
	}
	if stack.Justify != "" {
		layer["primaryAxisAlign"] = primaryLayoutAlignment(stack.Justify)
	}
	if stack.Align != "" && stack.Align != "AUTO" {
		layer["counterAxisAlign"] = counterLayoutAlignment(stack.Align)
	}
	layer["itemReverseZIndex"] = stack.ReverseZIndex
	if stack.AlignContent != "" {
		layer["counterAxisAlignContent"] = stack.AlignContent
	}
	if stack.Wrap {
		layer["layoutWrap"] = "WRAP"
	}
}

func syncOccurrenceLayoutBounds(layer map[string]any) {
	if !isAutomaticLayout(layer) {
		return
	}
	if _, found := layer["derivedLayout"]; !found {
		if layer["primaryAxisSizing"] != "HUG" && layer["counterAxisSizing"] != "HUG" {
			return
		}
		if !occurrenceHasPaint(layer["fills"]) && !occurrenceHasPaint(layer["strokes"]) {
			return
		}
	}
	layer["derivedLayout"] = map[string]any{
		"x": layer["x"], "y": layer["y"], "width": layer["width"], "height": layer["height"],
	}
}

func occurrenceHasPaint(value any) bool {
	paints, _ := value.([]map[string]any)
	for _, paint := range paints {
		if paint["visible"] == true {
			return true
		}
	}
	return false
}
