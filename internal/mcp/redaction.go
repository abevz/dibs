package mcp

import (
	"bytes"
	"encoding/json"
	"strings"
)

// Decode the JSON shape so credentials in typed or nested payloads are
// redacted before either result channel can serialize them.
func (s *Server) redactToolPayload(payload any) any {
	data, err := json.Marshal(payload)
	if err != nil {
		return nil
	}
	var result any
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	if err := decoder.Decode(&result); err != nil {
		return nil
	}
	redact := s.leases.redactor().Replace
	return redactJSON(result, redact)
}

func redactJSON(value any, redact func(string) string) any {
	switch value := value.(type) {
	case string:
		return redact(value)
	case []any:
		for i, child := range value {
			value[i] = redactJSON(child, redact)
		}
	case map[string]any:
		out := make(map[string]any, len(value))
		for key, child := range value {
			if !strings.EqualFold(key, "lease_token") {
				out[redact(key)] = redactJSON(child, redact)
			}
		}
		return out
	}
	return value
}
