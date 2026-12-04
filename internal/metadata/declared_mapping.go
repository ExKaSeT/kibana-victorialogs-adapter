package metadata

import (
	"encoding/json"
	"fmt"
	"path"
	"strings"
)

// MappingField describes a field declared on a logical log index.
type MappingField struct {
	Type        string                  `json:"type"`
	Format      string                  `json:"format,omitempty"`
	Index       *bool                   `json:"index,omitempty"`
	DocValues   *bool                   `json:"doc_values,omitempty"`
	Fielddata   bool                    `json:"fielddata,omitempty"`
	Properties  map[string]MappingField `json:"properties,omitempty"`
	Fields      map[string]MappingField `json:"fields,omitempty"`
	SourceField string                  `json:"-"`
	// StreamField identifies a stream label from the automatic schema.
	StreamField string `json:"-"`
}

// ParseMappingFields returns declarations keyed by their full field paths.
func ParseMappingFields(raw json.RawMessage) map[string]MappingField {
	var mapping MappingField
	if len(raw) == 0 || json.Unmarshal(raw, &mapping) != nil {
		return nil
	}
	result := make(map[string]MappingField)
	flattenMappingFields(result, "", "", mapping.Properties)
	return result
}

func flattenMappingFields(out map[string]MappingField, prefix, source string, fields map[string]MappingField) {
	for name, field := range fields {
		key := prefix + name
		field.SourceField = source
		if current := out[key]; field.Type != "" && (current.Type == "" || source == "" || current.SourceField != "") {
			out[key] = field
		}
		flattenMappingFields(out, key+".", "", field.Properties)
		flattenMappingFields(out, key+".", key, field.Fields)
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

// ValidateLogMapping applies to new declarations only. Stored JSON is read
// as-is, and ParseMappingFields ignores deprecated field parameters.
func ValidateLogMapping(raw json.RawMessage) error {
	if len(raw) == 0 {
		return nil
	}
	var mapping map[string]any
	if err := json.Unmarshal(raw, &mapping); err != nil {
		return fmt.Errorf("invalid log mappings: %w", err)
	}
	return validateMappingNode(mapping, "")
}

func validateMappingNode(node map[string]any, path string) error {
	if _, exists := node["ignore_above"]; exists {
		if path == "" {
			path = "mappings"
		}
		return fmt.Errorf("ignore_above is not supported for log field %q", strings.TrimSuffix(path, "."))
	}
	for _, key := range []string{"properties", "fields"} {
		children, _ := node[key].(map[string]any)
		for name, child := range children {
			if err := validateMappingNode(asMappingObject(child), path+name+"."); err != nil {
				return err
			}
		}
	}
	templates, _ := node["dynamic_templates"].([]any)
	for _, entry := range templates {
		for name, spec := range asMappingObject(entry) {
			if err := validateMappingNode(asMappingObject(asMappingObject(spec)["mapping"]), "dynamic_templates."+name+"."); err != nil {
				return err
			}
		}
	}
	return nil
}

func asMappingObject(value any) map[string]any {
	object, _ := value.(map[string]any)
	return object
}
