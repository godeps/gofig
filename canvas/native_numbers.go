package canvas

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"math"
	"math/big"
	"strconv"
	"strings"
)

// 模型工具的数值参数也接受数值字符串；图层 ID、颜色和文字仍按字符串解码。
var toolNumbers = json.WithUnmarshalers(json.JoinUnmarshalers(
	json.UnmarshalFromFunc(readToolNumber[float32]),
	json.UnmarshalFromFunc(readToolNumber[float64]),
	json.UnmarshalFromFunc(readToolNumber[int]),
	json.UnmarshalFromFunc(readToolNumber[uint32]),
))

func readToolNumber[T ~float32 | ~float64 | ~int | ~uint32](dec *jsontext.Decoder, dest *T) error {
	if dec.PeekKind() != '"' {
		return errors.ErrUnsupported
	}
	var raw string
	if err := json.UnmarshalDecode(dec, &raw); err != nil {
		return err
	}
	value, err := toolNumberValue(raw)
	if err != nil {
		return err
	}
	// 保留目的字段的位宽、整数限制，以及 json/v2 对数值越界的检查。
	return json.Unmarshal([]byte(strconv.FormatFloat(value, 'f', -1, 64)), dest)
}

func toolNumberValue(raw string) (float64, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0, errors.New("empty numeric argument")
	}
	var value float64
	if len(raw) > 2 && raw[0] == '0' && strings.ContainsRune("xXbBoO", rune(raw[1])) {
		base := 16
		switch raw[1] {
		case 'b', 'B':
			base = 2
		case 'o', 'O':
			base = 8
		}
		digits := raw[2:]
		if digits[0] == '-' || digits[0] == '+' {
			return 0, errors.New("invalid numeric argument")
		}
		integer, ok := new(big.Int).SetString(digits, base)
		if !ok {
			return 0, errors.New("invalid numeric argument")
		}
		value, _ = integer.Float64()
	} else {
		if strings.ContainsAny(raw, "xX_pP") {
			return 0, errors.New("invalid numeric argument")
		}
		var err error
		value, err = strconv.ParseFloat(raw, 64)
		if err != nil {
			return 0, err
		}
	}
	if math.IsInf(value, 0) || math.IsNaN(value) {
		return 0, errors.New("nonfinite numeric argument")
	}
	return value, nil
}

func toolNumberSchema(value any) any {
	var kind string
	switch prop := value.(type) {
	case map[string]string:
		kind = prop["type"]
	case map[string]any:
		kind, _ = prop["type"].(string)
		if kind == "array" {
			prop["items"] = toolNumberSchema(prop["items"])
		} else if kind == "object" {
			children, _ := prop["properties"].(map[string]any)
			for name, child := range children {
				children[name] = toolNumberSchema(child)
			}
		}
	}
	if kind != "number" && kind != "integer" {
		return value
	}
	return map[string]any{"anyOf": []any{value, map[string]string{"type": "string", "pattern": `\S`}}}
}
