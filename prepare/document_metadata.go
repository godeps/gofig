package prepare

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"math"

	figcodec "github.com/godeps/gofig/codec"
)

var storedUndefined = map[string]any{"$openPencilType": "openpencil/undefined"}

var preparedJSONOptions = json.JoinOptions(json.Deterministic(true), json.WithMarshalers(json.JoinMarshalers(
	json.MarshalToFunc(marshalPreparedFloat32),
	json.MarshalToFunc(marshalPreparedZero),
)))

// 浏览器读取 JSON 数字为 binary64。按 binary32 取最短小数只保证重新读为 binary32 时的精度。
func marshalPreparedFloat32(enc *jsontext.Encoder, value float32) error {
	number := float64(value)
	if number == 0 || math.IsInf(number, 0) || math.IsNaN(number) {
		return marshalPreparedZero(enc, number)
	}
	return enc.WriteToken(jsontext.Float(number))
}

func marshalPreparedZero(enc *jsontext.Encoder, value float64) error {
	if value == 0 && math.Signbit(value) {
		return enc.WriteValue([]byte(`{"$openPencilType":"openpencil/number","value":"-0"}`))
	}
	return errors.ErrUnsupported
}

var defaultSourceLayout = map[string]any{
	"stackMode": storedUndefined, "stackSpacing": storedUndefined, "stackPadding": storedUndefined,
	"stackPaddingRight": storedUndefined, "stackPaddingBottom": storedUndefined, "stackCounterAlign": storedUndefined,
	"stackJustify": storedUndefined, "stackCounterAlignItems": storedUndefined, "stackPrimaryAlignItems": storedUndefined,
	"stackPrimarySizing": storedUndefined, "stackCounterSizing": storedUndefined, "stackVerticalPadding": storedUndefined,
	"stackHorizontalPadding": storedUndefined, "stackWrap": storedUndefined, "stackPositioning": storedUndefined,
	"stackChildPrimaryGrow": storedUndefined, "stackChildAlignSelf": storedUndefined, "stackCounterSpacing": storedUndefined,
	"bordersTakeSpace": storedUndefined, "stackReverseZIndex": storedUndefined,
}

// 二进制字段保留原有 JSON 结构，避免给每条路径和每个字形分配 map。
type storedBinary struct {
	Bytes []byte `json:"$bytes"`
}

type storedFIGBlob struct {
	Data storedBinary `json:"__openPencilFigmaBlob"`
}

func storedBytes(value []byte) storedBinary {
	return storedBinary{Bytes: value}
}

func storedFields(fields map[string]any, document *figcodec.Document) map[string]any {
	stored := make(map[string]any, len(fields))
	for key, value := range fields {
		if document != nil && (key == "commandsBlob" || key == "vectorNetworkBlob") {
			if index, ok := value.(uint32); ok {
				if blob, found := document.Blob(index); found {
					stored[key] = storedFIGBlob{Data: storedBytes(blob)}
					continue
				}
			}
		}
		stored[key] = storedValue(value, document)
	}
	return stored
}

func storedValue(value any, document *figcodec.Document) any {
	switch value := value.(type) {
	case map[string]any:
		if value["$openPencilType"] == "openpencil/undefined" {
			return value
		}
		return storedFields(value, document)
	case []any:
		stored := make([]any, len(value))
		for i, item := range value {
			stored[i] = storedValue(item, document)
		}
		return stored
	case []byte:
		return storedBytes(value)
	case float32:
		number := float64(value)
		var kind string
		switch {
		case math.IsNaN(number):
			kind = "NaN"
		case math.IsInf(number, 1):
			kind = "Infinity"
		case math.IsInf(number, -1):
			kind = "-Infinity"
		case number == 0 && math.Signbit(number):
			kind = "-0"
		default:
			return number
		}
		return map[string]any{"$openPencilType": "openpencil/number", "value": kind}
	}
	return value
}

func projectDocumentMetadata(layer, fields map[string]any) {
	if grids, ok := fields["layoutGrids"].([]any); ok {
		layer["layoutGrids"] = grids
	}
	if status, ok := fields["sectionStatusInfo"].(map[string]any); ok {
		switch status["status"] {
		case "BUILD":
			layer["status"] = "ready-for-dev"
		case "COMPLETED":
			layer["status"] = "completed"
		}
	}
	if values, ok := fields["guides"].([]any); ok {
		guides := make([]map[string]any, 0, len(values))
		for i, item := range values {
			raw, _ := item.(map[string]any)
			position, ok := raw["offset"].(float32)
			if !ok {
				continue
			}
			var axis string
			switch raw["axis"] {
			case "X":
				axis = "x"
			case "Y":
				axis = "y"
			default:
				continue
			}
			guide := map[string]any{"id": fmt.Sprintf("guide:%d", i), "axis": axis, "position": position}
			if guid, ok := raw["guid"].(map[string]any); ok {
				session, validSession := guid["sessionID"].(uint32)
				local, validLocal := guid["localID"].(uint32)
				if validSession && validLocal {
					guide["id"], guide["figGuid"] = fmt.Sprintf("fig-guide:%d:%d", session, local), guid
				}
			}
			guides = append(guides, guide)
		}
		layer["guides"] = guides
	}
	if values, ok := fields["exportSettings"].([]any); ok {
		settings := make([]map[string]any, 0, len(values))
		for _, item := range values {
			raw, _ := item.(map[string]any)
			var format string
			switch raw["imageType"] {
			case "PNG":
				format = "png"
			case "JPEG":
				format = "jpg"
			case "SVG":
				format = "svg"
			case "PDF":
				format = "pdf"
			default:
				continue
			}
			scale := float32(1)
			if constraint, ok := raw["constraint"].(map[string]any); ok && constraint["type"] == "CONTENT_SCALE" {
				if value, ok := constraint["value"].(float32); ok {
					scale = min(max(value, 0.01), 1024)
				}
			}
			settings = append(settings, map[string]any{"format": format, "scale": scale})
		}
		layer["exportSettings"] = settings
	}
}

func projectedSize(value any) map[string]float32 {
	optional, _ := value.(map[string]any)
	size, _ := optional["value"].(map[string]any)
	x, xOK := size["x"].(float32)
	y, yOK := size["y"].(float32)
	if !xOK || !yOK || math.IsNaN(float64(x)) || math.IsNaN(float64(y)) || math.IsInf(float64(x), 0) || math.IsInf(float64(y), 0) {
		return nil
	}
	return map[string]float32{"x": x, "y": y}
}

func projectedEffects(value any) []map[string]any {
	effects, _ := value.([]any)
	result := make([]map[string]any, 0, len(effects))
	for _, item := range effects {
		effect, _ := item.(map[string]any)
		color := map[string]any{"r": 0, "g": 0, "b": 0, "a": 1}
		if fields, ok := effect["color"].(map[string]any); ok {
			for key := range color {
				if value, exists := fields[key]; exists {
					color[key] = value
				}
			}
		}
		entry := map[string]any{
			"type": effect["type"], "color": color, "offset": map[string]int{"x": 0, "y": 0},
			"radius": 0, "spread": 0, "visible": true, "blendMode": "NORMAL", "showShadowBehindNode": true,
		}
		for _, key := range []string{"offset", "radius", "spread", "visible", "blendMode", "showShadowBehindNode"} {
			if value, exists := effect[key]; exists {
				entry[key] = value
			}
		}
		result = append(result, entry)
	}
	return result
}

func projectedRelaunchData(items []any) []map[string]any {
	result := make([]map[string]any, 0, len(items))
	for _, item := range items {
		raw, _ := item.(map[string]any)
		entry := map[string]any{}
		if id, exists := raw["pluginID"]; exists {
			entry["pluginId"] = id
		}
		for _, key := range []string{"command", "message", "isDeleted"} {
			if value, exists := raw[key]; exists {
				entry[key] = value
			}
		}
		result = append(result, entry)
	}
	return result
}
