package canvas

import (
	"encoding/json/jsontext"
	"errors"
	"strings"

	figcodec "github.com/godeps/gofig/codec"
	"github.com/godeps/gofig/design"
	"github.com/godeps/gofig/operations"
	figpreview "github.com/godeps/gofig/preview"
)

type nodeMutation struct {
	ID                 string          `json:"id"`
	X                  *mutationNumber `json:"x"`
	Y                  *mutationNumber `json:"y"`
	Width              *mutationNumber `json:"width"`
	Height             *mutationNumber `json:"height"`
	Opacity            *mutationNumber `json:"opacity"`
	Radius             *mutationNumber `json:"corner_radius"`
	TopLeftRadius      *float32        `json:"top_left_radius"`
	TopRightRadius     *float32        `json:"top_right_radius"`
	BottomRightRadius  *float32        `json:"bottom_right_radius"`
	BottomLeftRadius   *float32        `json:"bottom_left_radius"`
	IndependentCorners *bool           `json:"independent_corners"`
	PointCount         *uint32         `json:"point_count"`
	StarInnerRadius    *float32        `json:"star_inner_radius"`
	CornerSmoothing    *float32        `json:"corner_smoothing"`
	Visible            *bool           `json:"visible"`
	Name               *string         `json:"name"`
	Text               *string         `json:"text"`
	TextDirection      *string         `json:"text_direction"`
	FlowDirection      *string         `json:"flow_direction"`
	FontSize           *mutationNumber `json:"font_size"`
	FontWeight         *mutationNumber `json:"font_weight"`
	Color              *string         `json:"color"`
}

func (input nodeMutation) geometry() figcodec.GeometryChange {
	return figcodec.GeometryChange{
		X: (*float32)(input.X), Y: (*float32)(input.Y),
		Width: (*float32)(input.Width), Height: (*float32)(input.Height),
		Opacity: (*float32)(input.Opacity), Radius: (*float32)(input.Radius), Visible: input.Visible,
		CornerRadii:        [4]*float32{input.TopLeftRadius, input.TopRightRadius, input.BottomRightRadius, input.BottomLeftRadius},
		IndependentCorners: input.IndependentCorners, CornerSmoothing: input.CornerSmoothing,
		PointCount: input.PointCount, StarInnerRadius: input.StarInnerRadius,
	}
}

func (input nodeMutation) hasTextEdit() bool {
	return input.Text != nil || input.TextDirection != nil || input.FontSize != nil || input.FontWeight != nil
}

func (s *nativeSession) updateNode(arguments jsontext.Value) (Reply, error) {
	var input nodeMutation
	if err := readMutationArgs(arguments, &input); err != nil {
		return Reply{}, err
	}
	geometry := input.geometry()
	if strings.Contains(input.ID, "/") {
		return s.updateOccurrenceNode(input)
	}
	id, err := figcodec.ParseID(input.ID)
	if err != nil || !s.canEdit(id) {
		return Reply{}, errors.New("Changes must stay within the selected layers.")
	}
	if slot, ok := s.generatedSlot(id); ok {
		return s.mutateGeneratedSlot(id, slot, arguments, (*nativeSession).updateNode)
	}
	if input.Width != nil && *input.Width < 1 || input.Height != nil && *input.Height < 1 {
		return Reply{}, errors.New("Width and height must be at least 1.")
	}
	var color *figcodec.Color
	if input.Color != nil {
		parsed, err := parseMutationColor(*input.Color)
		if err != nil {
			return Reply{}, err
		}
		color = &parsed
	}
	before, _ := s.doc.Node(id)
	geometry = s.doc.LocalizeToolPosition(before, geometry)
	parent, _ := s.doc.Node(before.Parent)
	if s.generatedTarget == id {
		if geometry.X != nil || geometry.Y != nil {
			return Reply{}, errors.New("A generated FigJam layer cannot override its position.")
		}
		switch parent.Kind {
		case "SHAPE_WITH_TEXT":
			geometry.Width, geometry.Height = nil, nil
		case "STICKY":
			parent.Stack.Direction = "VERTICAL"
			if fillsChildAxis(parent, before, true) {
				geometry.Width = nil
			}
		case "CONNECTOR":
			if before.Kind != "TEXT" {
				geometry.Width, geometry.Height = nil, nil
			}
		}
	}
	var result Reply
	if err := s.doc.EditWithConnectorRouting(s.ctx, s.canEdit, func(doc *figcodec.Document) error {
		if input.hasTextEdit() {
			if err := s.applyNodeText(doc, before, input); err != nil {
				return err
			}
		}
		if err := s.applyNodeGeometry(doc, id, geometry); err != nil {
			return err
		}
		resized, _ := doc.Node(id)
		if err := s.applyNodeMutation(doc, before, input, color); err != nil {
			return err
		}
		view := *s
		view.doc, view.layout = doc, nil
		budget := 1
		info, err := view.nodeInfo(id, 0, &budget)
		if err != nil {
			return err
		}
		var replyErr error
		result, replyErr = marshalNativeReply(struct {
			nativeNodeInfo
			Updated []string `json:"updated"`
		}{info, nodeMutationFields(input, parent, before, resized)})
		return replyErr
	}); err != nil {
		return Reply{}, err
	}
	if geometry != (figcodec.GeometryChange{}) || input.hasTextEdit() || input.Name != nil || color != nil || input.FlowDirection != nil {
		s.revision++
	}
	return result, nil
}

func (s *nativeSession) applyNodeGeometry(doc *figcodec.Document, id figcodec.ID, geometry figcodec.GeometryChange) error {
	if geometry.Width != nil || geometry.Height != nil {
		return doc.ResizeWithTextMeasure(s.ctx, id, geometry, s.canEdit, func(node figcodec.Node) (float32, error) {
			view := figpreview.NewLayoutView(doc, s.backend.Renderer)
			effective, err := view.ReflowInput(s.ctx, node)
			if err != nil {
				return 0, err
			}
			size, err := view.MeasureTextSize(s.ctx, effective)
			return size.Height, err
		})
	}
	if geometry != (figcodec.GeometryChange{}) {
		return doc.SetGeometry(s.ctx, id, geometry)
	}
	return nil
}

func (s *nativeSession) applyNodeText(doc *figcodec.Document, before figcodec.Node, input nodeMutation) error {
	id := before.ID
	if err := s.editablePathText(doc, before); err != nil {
		return err
	}
	if before.Kind != "TEXT" && before.Kind != "TEXT_PATH" {
		return errors.New("Text content and typography require a text layer.")
	}
	if input.Text != nil {
		if err := operations.ApplyCodecDraft(s.ctx, doc, operations.Operation{Op: "set-text", ID: id.String(), Text: input.Text}); err != nil {
			return err
		}
	}
	if input.TextDirection != nil {
		node, _ := doc.Node(id)
		effective, err := figcodec.NewStyleResolver(doc).TextNode(s.ctx, node)
		if err != nil {
			return err
		}
		format := effective.TextFormat
		format.Direction = *input.TextDirection
		if err := doc.SetTextFormat(s.ctx, id, format); err != nil {
			return err
		}
	}
	if input.FontSize != nil || input.FontWeight != nil {
		if err := operations.ApplyCodecDraft(s.ctx, doc, operations.Operation{Op: "set-typography", ID: id.String(), FontSize: (*float32)(input.FontSize), FontWeight: (*float32)(input.FontWeight)}); err != nil {
			return err
		}
	}
	return nil
}

func (s *nativeSession) applyNodeMutation(doc *figcodec.Document, before figcodec.Node, input nodeMutation, color *figcodec.Color) error {
	id := before.ID
	if input.Name != nil {
		if err := operations.ApplyCodecDraft(s.ctx, doc, operations.Operation{Op: "rename", ID: id.String(), Name: input.Name}); err != nil {
			return err
		}
	}
	if color != nil {
		if err := operations.ApplyCodecDraft(s.ctx, doc, operations.Operation{Op: "set-fill", ID: id.String(), Color: &design.Color{R: color.R, G: color.G, B: color.B, A: color.A}}); err != nil {
			return err
		}
	}
	if input.hasTextEdit() {
		if err := s.resizeText(doc, id); err != nil {
			return err
		}
	}
	if input.FlowDirection != nil {
		if err := doc.SetStackFlow(s.ctx, id, *input.FlowDirection); err != nil {
			return err
		}
		if err := s.reflowLayout(doc, id); err != nil {
			return err
		}
	}
	parent, _ := doc.Node(before.Parent)
	boundsChanged := input.X != nil || input.Y != nil || input.Width != nil || input.Height != nil
	visibilityChanged := input.Visible != nil && (before.Visible != *input.Visible || before.HasPropertyVariables())
	// 选区边界上的实例可以独立隐藏，父级与相邻实例的原始布局仍由其拥有者维护。
	reflowVisibility := visibilityChanged && (before.Kind != "INSTANCE" || s.canEdit(parent.ID))
	if (reflowVisibility || boundsChanged && s.canEdit(parent.ID)) && (parent.IsFittedGroup() || parent.Kind == "BOOLEAN_OPERATION") {
		return s.reflowStructure(doc, []figcodec.Node{before})
	}
	// 单独选中的实例仍可保存局部坐标。只有父容器也可编辑时才按其流布局重新放置。
	if reflowVisibility || (input.X != nil || input.Y != nil) && s.canEdit(parent.ID) {
		return s.reflowMutationParent(doc, before, "Changing layer placement")
	}
	return nil
}

func nodeMutationFields(input nodeMutation, parent, before, after figcodec.Node) []string {
	updated := make([]string, 0, 12)
	if input.X != nil {
		updated = append(updated, "x")
	}
	if input.Y != nil {
		updated = append(updated, "y")
	}
	if input.Width != nil || input.Height != nil {
		if before.Width != after.Width || before.Height != after.Height {
			updated = append(updated, "size")
		}
		if nodeAxisSizing(parent, before, true) != nodeAxisSizing(parent, after, true) {
			updated = append(updated, "layoutSizingHorizontal")
		}
		if nodeAxisSizing(parent, before, false) != nodeAxisSizing(parent, after, false) {
			updated = append(updated, "layoutSizingVertical")
		}
		if before.TextFormat.AutoResize != after.TextFormat.AutoResize {
			updated = append(updated, "textAutoResize")
		}
	}
	for _, field := range []struct {
		name     string
		supplied bool
	}{
		{"opacity", input.Opacity != nil}, {"cornerRadius", input.Radius != nil},
		{"visible", input.Visible != nil}, {"name", input.Name != nil}, {"text", input.Text != nil},
		{"textDirection", input.TextDirection != nil}, {"layoutDirection", input.FlowDirection != nil},
		{"fontSize", input.FontSize != nil}, {"fontWeight", input.FontWeight != nil}, {"color", input.Color != nil},
		{"topLeftRadius", input.TopLeftRadius != nil}, {"topRightRadius", input.TopRightRadius != nil},
		{"bottomRightRadius", input.BottomRightRadius != nil}, {"bottomLeftRadius", input.BottomLeftRadius != nil},
		{"independentCorners", input.IndependentCorners != nil}, {"cornerSmoothing", input.CornerSmoothing != nil},
		{"pointCount", input.PointCount != nil}, {"starInnerRadius", input.StarInnerRadius != nil},
	} {
		if field.supplied {
			updated = append(updated, field.name)
		}
	}
	return updated
}

func nodeAxisSizing(parent, node figcodec.Node, width bool) string {
	if fillsChildAxis(parent, node, width) {
		return "FILL"
	}
	if node.Kind == "TEXT" && hasNativeStack(parent) && !node.LayoutAbsolute {
		hugWidth, hugHeight := textHugAxes(node.TextFormat)
		if width && hugWidth || !width && hugHeight {
			return "HUG"
		}
	} else if hasNativeStack(node) {
		primary, counter := node.Stack.HugAxes()
		if width == (node.Stack.Direction != "VERTICAL") && primary ||
			width == (node.Stack.Direction == "VERTICAL") && counter {
			return "HUG"
		}
	}
	return "FIXED"
}

func textHugAxes(format figcodec.TextFormat) (width, height bool) {
	return format.AutoResize == "WIDTH_AND_HEIGHT", autoSizedText(format)
}
