package canvas

import (
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"slices"
	"strings"

	figcodec "github.com/godeps/gofig/codec"
)

func hasNativeStack(node figcodec.Node) bool {
	return node.Stack.Direction != "" && node.Stack.Direction != "NONE"
}

func (s *nativeSession) reflowMutationParent(doc *figcodec.Document, child figcodec.Node, operation string) error {
	parent, exists := doc.Node(child.Parent)
	if !child.HasParent || child.LayoutAbsolute || !exists || !hasNativeStack(parent) {
		return nil
	}
	if !s.canEdit(parent.ID) {
		return fmt.Errorf("%s would reflow outside the selected layers. Select the container.", operation)
	}
	return s.reflowLayout(doc, parent.ID)
}

type stackChildMutation struct {
	ID          string          `json:"id"`
	Horizontal  *string         `json:"sizing_horizontal"`
	Vertical    *string         `json:"sizing_vertical"`
	Grow        *mutationNumber `json:"grow"`
	Align       *string         `json:"align_self"`
	Positioning *string         `json:"positioning"`
}

func (s *nativeSession) setLayoutChild(arguments jsontext.Value) (Reply, error) {
	var input stackChildMutation
	if err := readMutationArgs(arguments, &input); err != nil {
		return Reply{}, err
	}
	if strings.Contains(input.ID, "/") {
		return s.setOccurrenceLayoutChild(input)
	}
	id, err := figcodec.ParseID(input.ID)
	if err != nil || !s.canEdit(id) {
		return Reply{}, errors.New("Auto-layout changes must stay within the selected layers.")
	}
	if slot, ok := s.generatedSlot(id); ok {
		return s.mutateGeneratedSlot(id, slot, arguments, (*nativeSession).setLayoutChild)
	}
	child, _ := s.doc.Node(id)
	parent, _ := s.doc.Node(child.Parent)
	// 便签和文本形状的模板排版只用于计算子层属性，不能重新排布到物理宿主。
	if s.generatedTarget == id && (parent.Kind == "STICKY" || parent.Kind == "SHAPE_WITH_TEXT") {
		parent.Stack.Direction = "VERTICAL"
	}
	changes, updated, err := input.apply(parent, child)
	if err != nil {
		return Reply{}, err
	}
	var reply Reply
	apply := func(doc *figcodec.Document) error {
		if err := s.applyStackChild(doc, child, changes); err != nil {
			return err
		}
		view := *s
		view.doc, view.layout = doc, nil
		budget := 1
		info, err := view.nodeInfo(id, 0, &budget)
		if err != nil {
			return err
		}
		reply, err = marshalNativeReply(struct {
			nativeNodeInfo
			Updated []string `json:"updated"`
		}{info, updated})
		return err
	}
	if len(updated) == 0 {
		err = apply(s.doc)
	} else {
		err = s.doc.EditWithConnectorRouting(s.ctx, s.canEdit, apply)
		if err == nil {
			s.revision++
		}
	}
	return reply, err
}

func (input stackChildMutation) apply(parent, child figcodec.Node) (figcodec.Node, []string, error) {
	changes := child
	updated := make([]string, 0, 5)
	for axis, value := range []*string{input.Horizontal, input.Vertical} {
		if value == nil {
			continue
		}
		width := axis == 0
		if err := setChildAxisSizing(parent, &changes, width, *value); err != nil {
			return child, nil, err
		}
		updated = append(updated, []string{"layoutSizingHorizontal", "layoutSizingVertical"}[axis])
	}
	if input.Grow != nil {
		if *input.Grow < 0 {
			return child, nil, errors.New("Child growth must be nonnegative.")
		}
		changes.LayoutGrow = float32(*input.Grow)
		updated = append(updated, "layoutGrow")
	}
	if input.Align != nil {
		if !slices.Contains([]string{"AUTO", "INHERIT", "MIN", "CENTER", "MAX", "STRETCH", "BASELINE"}, *input.Align) {
			return child, nil, errors.New("Invalid child self alignment.")
		}
		changes.LayoutAlign = *input.Align
		updated = append(updated, "layoutAlign")
	}
	if input.Positioning != nil {
		if *input.Positioning != "AUTO" && *input.Positioning != "ABSOLUTE" {
			return child, nil, errors.New("Child layout positioning must be AUTO or ABSOLUTE.")
		}
		changes.LayoutAbsolute = *input.Positioning == "ABSOLUTE"
		updated = append(updated, "layoutPositioning")
	}
	return changes, updated, nil
}

func (s *nativeSession) setOccurrenceLayoutChild(input stackChildMutation) (Reply, error) {
	if input.Align != nil && *input.Align == "AUTO" {
		return Reply{}, errors.New("Use INHERIT for inherited instance child alignment.")
	}
	if slot := s.claimedSlot(input.ID); slot != "" && input.ID != slot {
		return s.setClaimedSlotChildLayout(slot, input)
	}
	var updated []string
	_, err := s.editOccurrenceLayout(input.ID, func(node, parent figcodec.Node) (figcodec.Node, error) {
		next, fields, err := input.apply(parent, node)
		if input.Align != nil && next.LayoutAlign == "INHERIT" {
			next.LayoutAlign = "AUTO"
		}
		updated = fields
		return next, err
	})
	if err != nil {
		return Reply{}, err
	}
	return marshalNativeReply(map[string]any{"id": input.ID, "updated": updated})
}

func setChildAxisSizing(parent figcodec.Node, child *figcodec.Node, width bool, value string) error {
	inStack, ownStack := hasNativeStack(parent), hasNativeStack(*child)
	if !inStack && !ownStack {
		return errors.New("Sizing requires an auto-layout frame or a child of one.")
	}
	switch value {
	case "FILL":
		if !inStack || child.LayoutAbsolute {
			return errors.New("FILL requires a child in auto-layout flow.")
		}
	case "HUG":
		if !ownStack && child.Kind != "TEXT" {
			return errors.New("HUG requires text or an auto-layout container.")
		}
	case "FIXED":
	default:
		return errors.New("Child sizing must be FIXED, HUG or FILL.")
	}
	hugWidth, hugHeight := textHugAxes(child.TextFormat)
	if width && fillsChildAxis(parent, *child, false) || !width && fillsChildAxis(parent, *child, true) {
		// 另一轴从父容器获得尺寸时，文字不沿该轴自适应。
		if width {
			hugHeight = false
		} else {
			hugWidth = false
		}
	}
	if inStack && !child.LayoutAbsolute {
		primary := width == (parent.Stack.Direction != "VERTICAL")
		fill := value == "FILL"
		if primary {
			if fill && child.LayoutGrow == 0 {
				child.LayoutGrow = 1
			} else if !fill {
				child.LayoutGrow = 0
			}
		} else if fill {
			child.LayoutAlign = "STRETCH"
		} else if fillsChildAxis(parent, *child, width) {
			child.LayoutAlign = "AUTO"
			if parent.Stack.Direction != "GRID" && parent.Stack.Align == "STRETCH" {
				child.LayoutAlign = "MIN"
			}
		}
	}
	if ownStack {
		mode := "FIXED"
		if value == "HUG" {
			mode = "RESIZE_TO_FIT"
		}
		if width == (child.Stack.Direction != "VERTICAL") {
			child.Stack.PrimarySize = mode
		} else {
			child.Stack.CounterSize = mode
		}
	}
	if child.Kind == "TEXT" {
		if width {
			hugWidth = value == "HUG"
		} else {
			hugHeight = value == "HUG"
		}
		switch {
		case hugWidth && hugHeight:
			child.TextFormat.AutoResize, child.TextFormat.Truncate = "WIDTH_AND_HEIGHT", false
		case hugHeight:
			child.TextFormat.AutoResize, child.TextFormat.Truncate = "HEIGHT", false
		default:
			child.TextFormat.AutoResize = "NONE"
		}
	}
	return nil
}

func fillsChildAxis(parent, child figcodec.Node, width bool) bool {
	if !hasNativeStack(parent) || child.LayoutAbsolute {
		return false
	}
	if width == (parent.Stack.Direction != "VERTICAL") {
		return child.LayoutGrow > 0
	}
	return child.LayoutAlign == "STRETCH" || parent.Stack.Direction != "GRID" && parent.Stack.Align == "STRETCH" &&
		(child.LayoutAlign == "" || child.LayoutAlign == "AUTO" || child.LayoutAlign == "INHERIT")
}

func (s *nativeSession) applyStackChild(doc *figcodec.Document, child, changes figcodec.Node) error {
	var grow *float32
	var absolute *bool
	if child.LayoutGrow != changes.LayoutGrow {
		grow = &changes.LayoutGrow
	}
	if child.LayoutAbsolute != changes.LayoutAbsolute {
		absolute = &changes.LayoutAbsolute
	}
	if grow != nil || absolute != nil {
		if err := doc.SetStackChild(s.ctx, child.ID, grow, absolute); err != nil {
			return err
		}
	}
	alignChanged := child.LayoutAlign != changes.LayoutAlign
	if alignChanged {
		if err := doc.SetStackChildAlign(s.ctx, child.ID, changes.LayoutAlign); err != nil {
			return err
		}
	}
	if !child.Stack.Equal(changes.Stack) {
		if err := doc.SetStackSizing(s.ctx, child.ID, changes.Stack.PrimarySize, changes.Stack.CounterSize); err != nil {
			return err
		}
		if err := s.reflowLayout(doc, child.ID); err != nil {
			return err
		}
	}
	if child.TextFormat != changes.TextFormat {
		effective, err := figcodec.NewStyleResolver(doc).TextNode(s.ctx, child)
		if err != nil {
			return err
		}
		effective.TextFormat.AutoResize, effective.TextFormat.Truncate = changes.TextFormat.AutoResize, changes.TextFormat.Truncate
		if err := doc.SetTextFormat(s.ctx, child.ID, effective.TextFormat); err != nil {
			return err
		}
		if err := s.resizeText(doc, child.ID); err != nil {
			return err
		}
	}
	if grow != nil || absolute != nil || alignChanged {
		child.LayoutAbsolute = child.LayoutAbsolute && changes.LayoutAbsolute
		return s.reflowMutationParent(doc, child, "Changing child layout")
	}
	return nil
}
