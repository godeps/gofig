package canvas

import (
	"encoding/base64"
	"encoding/json/v2"

	"github.com/godeps/gofig/canvas/wire"
)

func toWireImage(image Image) (*wire.Image, error) {
	data, err := base64.StdEncoding.DecodeString(image.Base64)
	if err != nil || len(data) > maxImage {
		return nil, ErrProtocol
	}
	return &wire.Image{Mime: image.MIME, Data: data}, nil
}

func encodeResult(reply Reply) (*wire.Result, error) {
	result := &wire.Result{
		Text: reply.Text, Error: reply.Error, Instructions: reply.Instructions,
		DesignName: reply.DesignName, Revision: int32(reply.Revision), TextLayoutChecked: reply.TextLayoutChecked,
	}
	if reply.Baseline != nil {
		result.Baseline = &wire.Blob{Size: reply.Baseline.Size, Sha256: reply.Baseline.SHA256}
	}
	if reply.Output.Size > 0 {
		result.Output = &wire.Blob{Size: reply.Output.Size, Sha256: reply.Output.SHA256}
	}
	if reply.Preview.Size > 0 {
		result.Preview = &wire.Blob{Size: reply.Preview.Size, Sha256: reply.Preview.SHA256}
	}
	for _, tool := range reply.Tools {
		parameters, err := json.Marshal(tool.Parameters)
		if err != nil {
			return nil, err
		}
		result.Tools = append(result.Tools, &wire.Tool{Name: tool.Name, Description: tool.Description, ParametersJson: parameters})
	}
	for _, image := range reply.Images {
		encoded, err := toWireImage(image)
		if err != nil {
			return nil, err
		}
		result.Images = append(result.Images, encoded)
	}
	if reply.Image != nil {
		encoded, err := toWireImage(*reply.Image)
		if err != nil {
			return nil, err
		}
		result.Image = encoded
	}
	return result, nil
}

func decodeResult(result *wire.Result) (Reply, error) {
	reply := Reply{
		Text: result.Text, Error: result.Error, Instructions: result.Instructions,
		DesignName: result.DesignName, Revision: int(result.Revision), TextLayoutChecked: result.TextLayoutChecked,
	}
	for _, tool := range result.Tools {
		var parameters map[string]any
		if err := json.Unmarshal(tool.ParametersJson, &parameters); err != nil {
			return Reply{}, ErrProtocol
		}
		reply.Tools = append(reply.Tools, Tool{Name: tool.Name, Description: tool.Description, Parameters: parameters})
	}
	for _, image := range result.Images {
		reply.Images = append(reply.Images, Image{MIME: image.Mime, Base64: base64.StdEncoding.EncodeToString(image.Data)})
	}
	if result.Image != nil {
		reply.Image = &Image{MIME: result.Image.Mime, Base64: base64.StdEncoding.EncodeToString(result.Image.Data)}
	}
	return reply, nil
}
