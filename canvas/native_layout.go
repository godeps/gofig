package canvas

import (
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"slices"
	"strings"

	figcodec "github.com/godeps/gofig/codec"
	figpreview "github.com/godeps/gofig/preview"
)

func (s *nativeSession) layoutDesign(doc *figcodec.Document, id figcodec.ID, element designElement) error {
	direction, supplied, err := optionalString(element.props, "flex")
	if err != nil || !supplied {
		return err
	}
	layout := figcodec.StackLayout{PrimarySize: "FIXED", CounterSize: "FIXED"}
	switch direction {
	case "row":
		layout.Direction = "HORIZONTAL"
	case "col":
		layout.Direction = "VERTICAL"
	default:
		return errors.New("Flex direction must be row or col.")
	}
	layout.Gap, _, err = optionalNumber(element.props, "gap")
	if err != nil {
		return err
	}
	if err := readPadding(element.props, &layout.Padding); err != nil {
		return err
	}
	if layout.Align, err = layoutAlignment(element.props, "items", "stretch", "STRETCH"); err != nil {
		return err
	}
	if layout.Justify, err = layoutAlignment(element.props, "justify", "between", "SPACE_BETWEEN"); err != nil {
		return err
	}
	frame, _ := doc.Node(id)
	for i, child := range frame.Children {
		props := element.children[i].props
		value, supplied, err := optionalNumber(props, "grow")
		if err != nil {
			return err
		}
		axis := "w"
		if direction == "col" {
			axis = "h"
		}
		if !supplied && props[axis] == "fill" {
			value, supplied = 1, true
		}
		if supplied {
			if err := doc.SetStackChild(s.ctx, child, &value, nil); err != nil {
				return err
			}
		}
		cross := "h"
		if direction == "col" {
			cross = "w"
		}
		if props[cross] == "fill" {
			if err := doc.SetStackChildAlign(s.ctx, child, "STRETCH"); err != nil {
				return err
			}
		}
	}
	if err := doc.SetStackLayout(s.ctx, id, layout); err != nil {
		return err
	}
	return doc.Reflow(s.ctx, id)
}

func readPadding(props map[string]any, padding *[4]float32) error {
	for _, prop := range []struct {
		name  string
		sides []int
	}{
		{"p", []int{0, 1, 2, 3}}, {"px", []int{1, 3}}, {"py", []int{0, 2}},
		{"pt", []int{0}}, {"pr", []int{1}}, {"pb", []int{2}}, {"pl", []int{3}},
	} {
		value, exists, err := optionalNumber(props, prop.name)
		if err != nil {
			return err
		}
		if exists {
			for _, side := range prop.sides {
				padding[side] = value
			}
		}
	}
	return nil
}

func layoutAlignment(props map[string]any, name, extra, value string) (string, error) {
	key, found, err := optionalString(props, name)
	if err != nil {
		return "", err
	}
	if !found {
		return "MIN", nil
	}
	switch key {
	case "start":
		return "MIN", nil
	case "center":
		return "CENTER", nil
	case "end":
		return "MAX", nil
	case extra:
		return value, nil
	default:
		return "", fmt.Errorf("Invalid Design JSX %s alignment.", name)
	}
}

type stackMutation struct {
	ID         string          `json:"id"`
	Direction  *string         `json:"direction"`
	Spacing    *mutationNumber `json:"spacing"`
	Padding    *mutationNumber `json:"padding"`
	Horizontal *mutationNumber `json:"padding_horizontal"`
	Vertical   *mutationNumber `json:"padding_vertical"`
	Align      *string         `json:"align"`
	Counter    *string         `json:"counter_align"`
	Flow       *string         `json:"flow_direction"`
}

func (s *nativeSession) setLayout(arguments jsontext.Value) (Reply, error) {
	var input stackMutation
	if err := readMutationArgs(arguments, &input); err != nil {
		return Reply{}, err
	}
	if strings.Contains(input.ID, "/") {
		return s.setOccurrenceLayout(input)
	}
	id, err := figcodec.ParseID(input.ID)
	if err != nil || !s.canEdit(id) {
		return Reply{}, errors.New("Auto-layout changes must stay within the selected layers.")
	}
	current, _ := s.doc.Node(id)
	layout, err := input.apply(current)
	if err != nil {
		return Reply{}, err
	}
	literalFields := input.literalFields()
	if layout.Equal(current.Stack) && len(literalFields) == 0 {
		return s.layoutSpacingReply(s.doc, id)
	}
	var reply Reply
	if err := s.doc.EditWithConnectorRouting(s.ctx, s.canEdit, func(doc *figcodec.Document) error {
		if err := doc.SetStackLayout(s.ctx, id, layout, literalFields...); err != nil {
			return err
		}
		if err := s.reflowLayout(doc, id); err != nil {
			return err
		}
		var err error
		reply, err = s.layoutSpacingReply(doc, id)
		return err
	}); err != nil {
		return Reply{}, err
	}
	s.revision++
	return reply, nil
}

func (input stackMutation) apply(current figcodec.Node) (figcodec.StackLayout, error) {
	layout := current.Stack
	for _, value := range []*mutationNumber{input.Spacing, input.Padding, input.Horizontal, input.Vertical} {
		if value != nil && *value < 0 {
			return layout, errors.New("Spacing and padding must be nonnegative.")
		}
	}
	if input.Direction == nil && !hasNativeStack(current) {
		return layout, errors.New("The frame has no auto-layout. Supply HORIZONTAL or VERTICAL to enable it.")
	}
	if input.Direction != nil && !slices.Contains([]string{"HORIZONTAL", "VERTICAL"}, *input.Direction) {
		return layout, errors.New("Auto-layout direction must be HORIZONTAL or VERTICAL.")
	}
	if input.Direction != nil {
		if layout.Direction == "" || layout.Direction == "NONE" {
			layout.PrimarySize, layout.CounterSize = "RESIZE_TO_FIT", "RESIZE_TO_FIT"
		}
		layout.Direction = *input.Direction
	}
	if input.Spacing != nil {
		layout.Gap = float32(*input.Spacing)
	}
	if input.Padding != nil {
		for i := range layout.Padding {
			layout.Padding[i] = float32(*input.Padding)
		}
	}
	if input.Horizontal != nil {
		layout.Padding[1], layout.Padding[3] = float32(*input.Horizontal), float32(*input.Horizontal)
	}
	if input.Vertical != nil {
		layout.Padding[0], layout.Padding[2] = float32(*input.Vertical), float32(*input.Vertical)
	}
	if input.Align != nil {
		if !slices.Contains([]string{"MIN", "CENTER", "MAX", "SPACE_BETWEEN", "SPACE_EVENLY"}, *input.Align) {
			return layout, errors.New("Invalid primary axis alignment.")
		}
		layout.Justify = *input.Align
	}
	if input.Counter != nil {
		if !slices.Contains([]string{"MIN", "CENTER", "MAX", "STRETCH", "BASELINE"}, *input.Counter) {
			return layout, errors.New("Invalid cross axis alignment.")
		}
		layout.Align = *input.Counter
	}
	if input.Flow != nil {
		if *input.Flow != "AUTO" && *input.Flow != "LTR" && *input.Flow != "RTL" {
			return layout, errors.New("Auto-layout flow must be AUTO, LTR or RTL.")
		}
		layout.Flow = *input.Flow
	}
	return layout, nil
}

func (input stackMutation) literalFields() []string {
	var literalFields []string
	if input.Spacing != nil {
		literalFields = append(literalFields, "STACK_SPACING")
	}
	if input.Padding != nil || input.Horizontal != nil {
		literalFields = append(literalFields, "STACK_PADDING_LEFT", "STACK_PADDING_RIGHT")
	}
	if input.Padding != nil || input.Vertical != nil {
		literalFields = append(literalFields, "STACK_PADDING_TOP", "STACK_PADDING_BOTTOM")
	}
	return literalFields
}

func (s *nativeSession) setOccurrenceLayout(input stackMutation) (Reply, error) {
	if input.Align != nil && *input.Align == "SPACE_EVENLY" ||
		input.Counter != nil && *input.Counter == "BASELINE" {
		return Reply{}, errors.New("Invalid alignment for an instance container.")
	}
	if slot := s.claimedSlot(input.ID); slot != "" {
		return s.setClaimedSlotLayout(slot, input)
	}
	node, err := s.editOccurrenceLayout(input.ID, func(node, _ figcodec.Node) (figcodec.Node, error) {
		if node.Kind != "FRAME" && node.Kind != "INSTANCE" {
			return node, errors.New("Auto-layout requires an instance container.")
		}
		layout, err := input.apply(node)
		node.Stack = layout
		return node, err
	})
	if err != nil {
		return Reply{}, err
	}
	return marshalNativeReply(map[string]any{"id": input.ID, "spacing": node.Stack.Gap})
}

func (s *nativeSession) editOccurrenceLayout(
	path string,
	change func(node, parent figcodec.Node) (figcodec.Node, error),
) (figcodec.Node, error) {
	owner, err := s.occurrenceOwner(path)
	if err != nil {
		return figcodec.Node{}, err
	}
	var result figcodec.Node
	var changed bool
	err = s.doc.EditWithConnectorRouting(s.ctx, s.canEdit, func(draft *figcodec.Document) error {
		var err error
		result, err = draft.EditOccurrenceLayout(s.ctx, path, func(node, parent figcodec.Node) (figcodec.Node, error) {
			next, err := change(node, parent)
			changed = !node.Stack.Equal(next.Stack) || node.LayoutGrow != next.LayoutGrow || node.LayoutAlign != next.LayoutAlign
			return next, err
		})
		if err != nil || !changed {
			return err
		}
		return figpreview.NewLayoutView(draft, s.backend.Renderer).CheckInstanceDrawing(s.ctx, owner)
	})
	if err == nil && changed {
		s.revision++
	}
	return result, err
}

func (s *nativeSession) layoutSpacingReply(doc *figcodec.Document, id figcodec.ID) (Reply, error) {
	node, _ := doc.Node(id)
	view := figpreview.NewLayoutView(doc, s.backend.Renderer)
	effective, err := view.ReflowInput(s.ctx, node)
	if err != nil {
		return Reply{}, err
	}
	return marshalNativeReply(map[string]any{"id": id.String(), "spacing": effective.Stack.Gap})
}

func (s *nativeSession) reflowLayout(doc *figcodec.Document, id figcodec.ID) error {
	for {
		before, _ := doc.Node(id)
		view := figpreview.NewLayoutView(doc, s.backend.Renderer)
		if err := doc.ReflowInEdit(s.ctx, id, func(node figcodec.Node) (figcodec.Node, error) {
			return view.ReflowInput(s.ctx, node)
		}); err != nil {
			return err
		}
		after, _ := doc.Node(id)
		if !after.HasParent || after.LayoutAbsolute || after.Width == before.Width && after.Height == before.Height {
			return nil
		}
		parent, found := doc.Node(after.Parent)
		if !found || !hasNativeStack(parent) {
			return nil
		}
		if !s.canEdit(parent.ID) {
			return errors.New("The layout edit would reflow outside the selected layers. Select its container.")
		}
		id = parent.ID
	}
}
