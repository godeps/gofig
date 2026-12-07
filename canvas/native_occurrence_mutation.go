package canvas

import (
	"errors"

	figcodec "github.com/godeps/gofig/codec"
	figpreview "github.com/godeps/gofig/preview"
)

func (s *nativeSession) updateOccurrenceNode(input nodeMutation) (Reply, error) {
	owner, err := s.occurrenceOwner(input.ID)
	if err != nil {
		return Reply{}, err
	}
	if input.FlowDirection != nil {
		return Reply{}, errors.New("Changing an instance layer’s layout direction requires reflowing its placed children.")
	}
	geometry := input.geometry()
	content := figcodec.OccurrenceContentChange{
		Text: input.Text, Name: input.Name, Visible: geometry.Visible, Opacity: geometry.Opacity,
		FontSize: (*float32)(input.FontSize), FontWeight: (*float32)(input.FontWeight),
	}
	if input.TextDirection != nil {
		content.Format = &figcodec.OccurrenceTextFormatChange{Direction: input.TextDirection}
	}
	geometry.Opacity, geometry.Visible = nil, nil
	if input.Color != nil {
		color, err := parseMutationColor(*input.Color)
		if err != nil {
			return Reply{}, err
		}
		content.Fill = &color
	}
	if geometry == (figcodec.GeometryChange{}) && content == (figcodec.OccurrenceContentChange{}) {
		return Reply{}, errors.New("Supply a supported change for the instance layer.")
	}
	if content == (figcodec.OccurrenceContentChange{}) {
		node, err := s.doc.SetInstanceChildGeometry(s.ctx, input.ID, geometry)
		if err != nil {
			return Reply{}, err
		}
		s.revision++
		position, _, _ := nativeJSXPlacement(node)
		return marshalNativeReply(map[string]any{
			"id": input.ID, "x": position[0], "y": position[1],
			"width": node.Width, "height": node.Height,
		})
	}
	var result Reply
	err = s.doc.Edit(func(doc *figcodec.Document) error {
		if geometry != (figcodec.GeometryChange{}) {
			if _, err := doc.SetInstanceChildGeometry(s.ctx, input.ID, geometry); err != nil {
				return err
			}
		}
		if err := doc.SetOccurrenceContent(s.ctx, input.ID, content); err != nil {
			return err
		}
		view := *s
		view.doc, view.layout = doc, nil
		if input.TextDirection != nil {
			if err := view.resizeOccurrenceText(owner, input.ID); err != nil {
				return err
			}
		}
		if input.hasTextEdit() || input.Visible != nil && *input.Visible {
			view := figpreview.NewLayoutView(doc, s.backend.Renderer)
			if err := view.CheckInstanceDrawing(s.ctx, owner); err != nil {
				return err
			}
		}
		info, err := view.inspectOccurrence(owner, input.ID, 0, figcodec.NewStyleResolver(doc), new(1))
		if err != nil {
			return err
		}
		result, err = marshalNativeReply(info)
		return err
	})
	if err != nil {
		return Reply{}, err
	}
	s.revision++
	return result, nil
}

func (s *nativeSession) setOccurrenceText(path, text string) (Reply, error) {
	if _, err := s.updateOccurrenceNode(nodeMutation{ID: path, Text: &text}); err != nil {
		return Reply{}, err
	}
	return marshalNativeReply(map[string]string{"id": path, "text": text})
}
