package runtime

import "encoding/json"

// InspectEnvironmentFromJSON decodes actual JSON-framed environment entries.
// An empty array is known empty; missing/null/malformed data is unknown. Values
// are copied verbatim: embedded newlines cannot create keys or framing markers.
func InspectEnvironmentFromJSON(raw json.RawMessage) ([]string, bool) {
	var values []*string
	if err := json.Unmarshal(raw, &values); err != nil || values == nil {
		return nil, false
	}
	entries := make([]string, 0, len(values))
	for _, value := range values {
		if value == nil {
			return nil, false
		}
		entries = append(entries, *value)
	}
	return entries, true
}
