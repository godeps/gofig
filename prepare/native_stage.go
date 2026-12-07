package prepare

import "encoding/json/v2"

// Property order changes the bytes but never the size of the compact JSON object.
var nativeSizeOptions = json.JoinOptions(preparedJSONOptions, json.Deterministic(false))

type nativeDefaultSize struct {
	fields map[string]int
	total  int
}

func (s *projectionStage) validateLayer(node map[string]any, template occurrenceTemplate) (stagedJSON, error) {
	size, err := s.nativeLayerSize(node)
	if err != nil {
		return stagedJSON{}, err
	}
	return s.writeRecord(nil, int64(size), template)
}

// Every occurrence is charged for its completed JSON. Default members that are
// identical across instances of this layer kind only need encoding once.
func (s *projectionStage) nativeLayerSize(node map[string]any) (int, error) {
	// A placed text run can lose a redundant inherited style. Use the same completed
	// layer as the writer when this final, placement-dependent step is needed.
	if runs, ok := node["styleRuns"].([]map[string]any); ok && len(runs) != 0 {
		completeNode(s.full, node, s.defaults)
		data, err := json.Marshal(s.full, nativeSizeOptions)
		clear(s.full)
		if err != nil {
			return 0, err
		}
		return len(data), nil
	}
	kind, _ := node["type"].(string)
	defaults, found := s.defaultSizes[kind]
	if !found {
		defaults.fields = make(map[string]int, len(s.defaults[kind]))
		for key, value := range s.defaults[kind] {
			// A member added to a non-empty object needs its leading comma, but
			// neither brace from the single-member encoding.
			member, err := json.Marshal(map[string]any{key: value}, nativeSizeOptions)
			if err != nil {
				return 0, err
			}
			defaults.fields[key] = len(member) - 1
			defaults.total += len(member) - 1
		}
		if s.defaultSizes == nil {
			s.defaultSizes = make(map[string]nativeDefaultSize)
		}
		s.defaultSizes[kind] = defaults
	}
	missingBytes := defaults.total
	for key := range node {
		missingBytes -= defaults.fields[key]
	}
	if len(node) == 0 && missingBytes != 0 {
		missingBytes-- // the first default has no leading comma
	}
	explicit, err := json.Marshal(node, nativeSizeOptions)
	if err != nil {
		return 0, err
	}
	return len(explicit) + missingBytes, nil
}
