package canvas

import (
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"strings"

	figcodec "github.com/godeps/gofig/codec"
)

func (s *nativeSession) composePoster(arguments jsontext.Value) (Reply, error) {
	var input struct {
		Name       string  `json:"name"`
		ImageHash  string  `json:"imageHash"`
		Width      float64 `json:"width"`
		Height     float64 `json:"height"`
		TextLayers []struct {
			Text   string  `json:"text"`
			X      float64 `json:"x"`
			Y      float64 `json:"y"`
			Width  float64 `json:"width"`
			Size   float64 `json:"size"`
			Color  string  `json:"color"`
			Weight string  `json:"weight"`
		} `json:"textLayers"`
	}
	if err := readNativeArgs(arguments, &input); err != nil {
		return Reply{}, err
	}
	if !s.canEdit(s.page) {
		return Reply{}, errors.New("The current selection does not include the page for a new poster.")
	}
	if input.Width < 32 || input.Width > 4096 || input.Height < 32 || input.Height > 4096 ||
		len(input.TextLayers) < 1 || len(input.TextLayers) > 12 || strings.TrimSpace(input.Name) == "" {
		return Reply{}, errors.New("A poster requires a name, dimensions from 32 to 4096, and 1 to 12 text layers.")
	}
	children := []designElement{{tag: "Rectangle", props: map[string]any{
		"name": "Photo", "w": input.Width, "h": input.Height,
		"fill": map[string]any{"type": "IMAGE", "imageHash": input.ImageHash},
	}}}
	for i, layer := range input.TextLayers {
		height := layer.Size * 1.35
		if strings.TrimSpace(layer.Text) == "" || len(layer.Text) > 2048 ||
			layer.X < 0 || layer.Y < 0 || layer.Width <= 0 || layer.Size < 6 || layer.Size > 512 ||
			layer.X+layer.Width > input.Width || layer.Y+height > input.Height {
			return Reply{}, errors.New("Place every text layer inside the poster with nonempty text and a positive width.")
		}
		props := map[string]any{
			"name": fmt.Sprintf("Poster text %d", i+1), "x": layer.X, "y": layer.Y, "w": layer.Width, "h": height,
			"size": layer.Size, "color": layer.Color,
		}
		if layer.Weight != "" {
			props["weight"] = layer.Weight
		}
		children = append(children, designElement{tag: "Text", text: layer.Text, props: props})
	}
	poster := designElement{tag: "Frame", children: children, props: map[string]any{
		"name": input.Name, "w": input.Width, "h": input.Height,
	}}
	var id figcodec.ID
	if err := s.doc.Edit(func(doc *figcodec.Document) error {
		var err error
		id, err = s.addDesign(doc, s.page, poster)
		return err
	}); err != nil {
		return Reply{}, err
	}
	s.revision++
	return marshalNativeReply(map[string]any{"id": id.String(), "textLayers": len(input.TextLayers)})
}
