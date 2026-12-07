package canvas

import (
	"encoding/json/jsontext"
	"errors"
)

// mutationNumber 与其余工具共享相同的 FIG 数值解码。
type mutationNumber = float32

func readMutationArgs(arguments jsontext.Value, target any) error {
	var fields map[string]jsontext.Value
	if err := readNativeArgs(arguments, &fields); err != nil {
		return err
	}
	for _, value := range fields {
		if value.Kind() == 'n' {
			return errors.New("Omit optional arguments instead of passing null.")
		}
	}
	return readNativeArgs(arguments, target)
}

func mutationNumberSchema(minimum, maximum *float64) map[string]any {
	numeric := map[string]any{"type": "number"}
	if minimum != nil {
		numeric["minimum"] = *minimum
	}
	if maximum != nil {
		numeric["maximum"] = *maximum
	}
	return map[string]any{"anyOf": []any{numeric, map[string]any{"type": "string", "pattern": `\S`}}}
}

func mutationEnum(values ...string) map[string]any {
	return map[string]any{"type": "string", "enum": values}
}
