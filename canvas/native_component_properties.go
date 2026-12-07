package canvas

import (
	"encoding/json/jsontext"
	"errors"

	figcodec "github.com/godeps/gofig/codec"
)

func (s *nativeSession) setComponentProperty(arguments jsontext.Value) (Reply, error) {
	var input struct {
		ID       string `json:"id"`
		Property string `json:"property_id"`
		Value    any    `json:"value"`
	}
	if err := readNativeArgs(arguments, &input); err != nil {
		return Reply{}, err
	}
	id, err := figcodec.ParseID(input.ID)
	if err != nil || !s.canEdit(id) {
		return Reply{}, errors.New("Changes must stay within the selected layers.")
	}
	property, err := figcodec.ParseID(input.Property)
	if err != nil {
		return Reply{}, err
	}
	if err := s.doc.SetComponentProperty(s.ctx, id, property, input.Value); err != nil {
		return Reply{}, err
	}
	s.revision++
	return marshalNativeReply(input)
}
