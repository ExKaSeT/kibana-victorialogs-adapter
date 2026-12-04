package config

import (
	"fmt"
	"strings"
	"unicode"
)

func parseStreamFieldsEnv(raw string) ([]string, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	var fields []string
	seen := make(map[string]bool)
	for _, entry := range strings.Split(raw, ",") {
		field := strings.TrimSpace(entry)
		if err := validateStreamField(field); err != nil {
			return nil, err
		}
		if !seen[field] {
			fields = append(fields, field)
			seen[field] = true
		}
	}
	return fields, nil
}

func validateStreamField(field string) error {
	switch {
	case field == "", field != strings.TrimSpace(field), strings.ContainsAny(field, ",*?[]"), strings.IndexFunc(field, unicode.IsControl) >= 0:
		return fmt.Errorf("invalid PROXY_STREAM_FIELDS name %q", field)
	case field == "_msg", field == "_time", field == "@timestamp", field == "_stream", field == "_stream_id", field == "_id", field == "_doc", field == "_index", field == "_score", field == "_source", strings.HasPrefix(field, "_kvl_"):
		return fmt.Errorf("reserved PROXY_STREAM_FIELDS name %q", field)
	default:
		return nil
	}
}
