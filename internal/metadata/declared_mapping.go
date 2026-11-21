package metadata

import (
	"encoding/json"
	"path"
	"strings"
)

// MappingField describes a field declared on a logical log index.
type MappingField struct {
	Type       string                  `json:"type"`
	Format     string                  `json:"format"`
	Index      *bool                   `json:"index"`
	DocValues  *bool                   `json:"doc_values"`
	Fielddata  bool                    `json:"fielddata"`
	Properties map[string]MappingField `json:"properties"`
	Fields     map[string]MappingField `json:"fields"`
}

// ParseMappingFields returns declarations keyed by their full field paths.
func ParseMappingFields(raw json.RawMessage) map[string]MappingField {
	var mapping MappingField
	if len(raw) == 0 || json.Unmarshal(raw, &mapping) != nil {
		return nil
	}
	result := make(map[string]MappingField)
	flattenMappingFields(result, "", mapping.Properties)
	return result
}

func flattenMappingFields(out map[string]MappingField, prefix string, fields map[string]MappingField) {
	for name, field := range fields {
		key := prefix + name
		if field.Type != "" {
			out[key] = field
		}
		flattenMappingFields(out, key+".", field.Properties)
		flattenMappingFields(out, key+".", field.Fields)
	}
}

// MatchMappings selects declared log indices from a comma-separated expression.
func MatchMappings(mappings map[string]json.RawMessage, selector string) map[string]json.RawMessage {
	result := make(map[string]json.RawMessage)
	for index, mapping := range mappings {
		if !strings.HasPrefix(index, ".kibana") && matchesPattern(index, selector) {
			result[index] = mapping
		}
	}
	return result
}

func matchesPattern(value, expression string) bool {
	if expression == "" {
		return true
	}
	for _, candidate := range strings.Split(expression, ",") {
		pattern := strings.TrimSpace(candidate)
		if pattern == "_all" || pattern == value {
			return true
		}
		if matched, _ := path.Match(pattern, value); matched {
			return true
		}
	}
	return false
}

func metadataIndexSelector(uri, endpoint string) string {
	return strings.TrimPrefix(strings.TrimSuffix(uri, endpoint), "/")
}

func (r *Registry) declaredMappings(selector string) map[string]json.RawMessage {
	if r.indexMappings == nil {
		return nil
	}
	return MatchMappings(r.indexMappings(), selector)
}
