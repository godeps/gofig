package canvas

import (
	"errors"
	"fmt"
	"strings"

	figcodec "github.com/godeps/gofig/codec"
	figpreview "github.com/godeps/gofig/preview"
)

func designLayout(spec *figcodec.LayerSpec, parent figcodec.Node, props map[string]any) error {
	layout := &spec.Layout
	var err error
	for key, axis := range map[string]**float32{
		"minW": &layout.Limits.MinWidth, "minH": &layout.Limits.MinHeight,
		"maxW": &layout.Limits.MaxWidth, "maxH": &layout.Limits.MaxHeight,
	} {
		if *axis, err = designNumberPointer(props, key); err != nil {
			return err
		}
	}
	for _, bounds := range [][2]*float32{{layout.Limits.MinWidth, layout.Limits.MaxWidth}, {layout.Limits.MinHeight, layout.Limits.MaxHeight}} {
		if bounds[0] != nil && bounds[1] != nil && *bounds[0] > *bounds[1] {
			return errors.New("A Design JSX minimum size cannot exceed its maximum.")
		}
	}
	position, err := designEnum(props, "position", "ABSOLUTE", "AUTO")
	if err != nil {
		return err
	}
	parentStack := parent.Stack.Direction == "HORIZONTAL" || parent.Stack.Direction == "VERTICAL"
	layout.Absolute = position == "ABSOLUTE" || parentStack && (props["x"] != nil || props["y"] != nil)
	main, cross := "w", "h"
	if parent.Stack.Direction == "VERTICAL" {
		main, cross = cross, main
	}
	if props[main] == "fill" || !parentStack && props[cross] == "fill" {
		layout.Grow = 1
	}
	if props[cross] == "fill" || !parentStack && props[main] == "fill" {
		layout.Align = "STRETCH"
	}
	if grow, found, err := optionalNumber(props, "grow"); err != nil {
		return err
	} else if found {
		layout.Grow = grow
	}

	if err := designGridChild(layout, parent, props); err != nil {
		return err
	}
	grid, err := designGrid(props)
	if err != nil || grid != nil {
		layout.Grid = grid
		return err
	}
	stack, err := designStack(props)
	if err != nil {
		return err
	}
	layout.Stack = stack
	return nil
}

func designStack(props map[string]any) (*figcodec.StackLayout, error) {
	flex, found, err := optionalString(props, "flex")
	if err != nil {
		return nil, err
	}
	if !found {
		for _, key := range []string{"p", "px", "py", "pt", "pr", "pb", "pl", "items", "justify"} {
			if props[key] != nil {
				flex = "col"
				break
			}
		}
		if flex == "" {
			if props["gap"] != nil || props["rowGap"] != nil || props["columnGap"] != nil || props["wrap"] != nil || props["flow"] != nil {
				return nil, errors.New("Gap, wrapping and flow require an auto-layout Frame.")
			}
			return nil, nil
		}
	}
	stack := &figcodec.StackLayout{}
	main, cross := "w", "h"
	mainGap, crossGap := "columnGap", "rowGap"
	switch strings.ToLower(strings.TrimSpace(flex)) {
	case "row", "horizontal":
		stack.Direction = "HORIZONTAL"
	case "col", "column", "vertical":
		stack.Direction = "VERTICAL"
		main, cross = cross, main
		mainGap = ""
	default:
		return nil, errors.New("Flex direction must be row or column.")
	}
	stack.PrimarySize, stack.CounterSize = designStackSizing(props[main]), designStackSizing(props[cross])
	stack.Gap, _, err = optionalNumber(props, "gap")
	if err != nil {
		return nil, err
	}
	if value, found, err := optionalNumber(props, mainGap); err != nil {
		return nil, err
	} else if found {
		stack.Gap = value
	}
	if wrap, err := designBool(props, "wrap"); err != nil {
		return nil, err
	} else if wrap != nil {
		stack.Wrap = *wrap
	}
	if stack.Direction == "VERTICAL" && props[crossGap] == nil {
		crossGap = "columnGap"
	}
	if stack.CrossGap, _, err = optionalNumber(props, crossGap); err != nil {
		return nil, err
	}
	if err := readPadding(props, &stack.Padding); err != nil {
		return nil, err
	}
	if stack.Align, err = designStackAlign(props, "items"); err != nil {
		return nil, err
	}
	if stack.Justify, err = designStackAlign(props, "justify"); err != nil {
		return nil, err
	}
	flow := "flow"
	if props[flow] == nil {
		flow = "dir"
	}
	if stack.Flow, err = designEnum(props, flow, "AUTO", "LTR", "RTL"); err != nil {
		return nil, err
	}
	return stack, nil
}

func designStackSizing(raw any) string {
	if _, fixed := raw.(float64); fixed {
		return "FIXED"
	}
	return "RESIZE_TO_FIT"
}

func designStackAlign(props map[string]any, name string) (string, error) {
	keyword, present, err := optionalString(props, name)
	if err != nil {
		return "", err
	}
	if !present {
		return "MIN", nil
	}
	switch strings.ToLower(strings.TrimSpace(keyword)) {
	case "start", "flex-start":
		return "MIN", nil
	case "center":
		return "CENTER", nil
	case "end", "flex-end":
		return "MAX", nil
	case "between", "space-between":
		if name == "justify" {
			return "SPACE_BETWEEN", nil
		}
	case "stretch":
		if name == "items" {
			return "STRETCH", nil
		}
	case "baseline":
		if name == "items" {
			return "BASELINE", nil
		}
	}
	return "", fmt.Errorf("Invalid Design JSX %s alignment.", name)
}

func (s *nativeSession) finishDesignStack(doc *figcodec.Document, id figcodec.ID, stretch bool) error {
	if stretch {
		frame, _ := doc.Node(id)
		for _, childID := range frame.Children {
			child, _ := doc.Node(childID)
			if !child.LayoutAbsolute && (child.LayoutAlign == "" || child.LayoutAlign == "AUTO") {
				if err := doc.SetStackChildAlign(s.ctx, child.ID, "STRETCH"); err != nil {
					return err
				}
			}
		}
	}
	return s.placeDesignStack(doc, id, [2]bool{})
}

func (s *nativeSession) placeDesignStack(doc *figcodec.Document, id figcodec.ID, held [2]bool) error {
	for range 4 {
		node, _ := doc.Node(id)
		children := make([]figcodec.Node, 0, len(node.Children))
		for _, childID := range node.Children {
			child, _ := doc.Node(childID)
			children = append(children, child)
		}
		size, placements, err := doc.MeasureStack(s.ctx, node, children, held)
		if err != nil {
			return err
		}
		if err := s.placeDesignLayer(doc, node, size.Width, size.Height, nil, nil); err != nil {
			return err
		}
		remeasure := false
		for _, child := range children {
			placed, found := placements[child.ID]
			if !found {
				continue
			}
			changed, err := s.placeDesignChild(doc, child, placed)
			if err != nil {
				return err
			}
			remeasure = remeasure || changed
		}
		if !remeasure {
			return nil
		}
	}
	return fmt.Errorf("Design JSX layout did not converge for %s.", id)
}

func (s *nativeSession) placeDesignChild(doc *figcodec.Document, child figcodec.Node, placed figcodec.StackPlacement) (bool, error) {
	widthChanged := placed.Width != child.Width
	heightChanged := placed.Height != child.Height
	height := placed.Height
	if widthChanged && !placed.Held[1] && child.Kind == "TEXT" &&
		(child.TextFormat.AutoResize == "HEIGHT" || child.TextFormat.AutoResize == "WIDTH_AND_HEIGHT") {
		measure := child
		measure.Width, measure.TextFormat.AutoResize = placed.Width, "HEIGHT"
		source, derived, err := doc.TextData(s.ctx, child.ID)
		if err != nil {
			return false, err
		}
		var measured figcodec.Node
		if (child.HangingList && figcodec.LiveList(source, derived)) ||
			figcodec.HasTextRuns(source) && doc.CheckNativeTextRuns(s.ctx, measure, source, derived) == nil {
			view := figpreview.NewLayoutView(doc, s.backend.Renderer)
			measured, err = view.MeasureTextSize(s.ctx, measure)
		} else {
			// 列表等尚需归档字形的样式沿用整层度量。
			measured, err = figpreview.MeasureTextSize(s.ctx, s.backend.Renderer, measure)
		}
		if err != nil {
			return false, err
		}
		height = measured.Height
	}
	if err := s.placeDesignLayer(doc, child, placed.Width, height, &placed.X, &placed.Y); err != nil {
		return false, err
	}
	if (widthChanged || heightChanged) && child.Stack.Direction != "" {
		if err := s.placeDesignStack(doc, child.ID, placed.Held); err != nil {
			return false, err
		}
	}
	after, _ := doc.Node(child.ID)
	return after.Width != placed.Width || after.Height != placed.Height, nil
}

func (s *nativeSession) placeDesignLayer(doc *figcodec.Document, node figcodec.Node, width, height float32, x, y *float32) error {
	// 栈布局保存的是未旋转的坐标。FIG 保存的是旋转和翻转后的矩阵平移。
	offset := func(w, h float32) (float32, float32) {
		if node.Kind == "LINE" {
			return 0, 0
		}
		m := node.Transform
		return ((1-m[0])*w - m[1]*h) / 2, ((1-m[4])*h - m[3]*w) / 2
	}
	oldX, oldY := offset(node.Width, node.Height)
	newX, newY := offset(width, height)
	targetX, targetY := node.Transform[2]-oldX+newX, node.Transform[5]-oldY+newY
	if x != nil {
		targetX = *x + newX
	}
	if y != nil {
		targetY = *y + newY
	}
	if width == node.Width && height == node.Height && targetX == node.Transform[2] && targetY == node.Transform[5] {
		return nil
	}
	return doc.SetDerivedGeometry(s.ctx, node.ID, figcodec.GeometryChange{
		X: &targetX, Y: &targetY, Width: &width, Height: &height,
	})
}
