package savedobjects

import (
	"strconv"
	"strings"
)

// Kibana's import conflict check looks for exact values in the document ID
// and originId fields. Both fields use whole-value matching.
func compileIdentitySearch(raw any) (matcherFn, error) {
	params, _ := raw.(map[string]any)
	fields, _ := params["fields"].([]any)
	var matchID, matchOrigin bool
	for _, field := range fields {
		switch field {
		case "_id":
			matchID = true
		case "originId":
			matchOrigin = true
		default:
			return nil, &unsupportedQueryError{kind: "simple_query_string"}
		}
	}
	if !matchID && !matchOrigin {
		return nil, &unsupportedQueryError{kind: "simple_query_string"}
	}
	query, _ := params["query"].(string)
	values := quotedAlternatives(query)
	return func(rec Record) bool {
		if matchID && values[rec.ID] {
			return true
		}
		if matchOrigin && len(values) > 0 {
			for _, origin := range docFieldValues(rec.Source, "originId") {
				if values[origin] {
					return true
				}
			}
		}
		return false
	}, nil
}

// Unsupported syntax yields no identity matches. Dropping the clause would
// turn the import lookup into a search for every object of the requested type.
func quotedAlternatives(query string) map[string]bool {
	values := make(map[string]bool)
	for {
		query = strings.TrimSpace(query)
		if !strings.HasPrefix(query, `"`) {
			return nil
		}
		literal, err := strconv.QuotedPrefix(query)
		if err != nil {
			return nil
		}
		value, _ := strconv.Unquote(literal)
		values[value] = true
		query = strings.TrimSpace(query[len(literal):])
		if query == "" {
			return values
		}
		var ok bool
		if query, ok = strings.CutPrefix(query, "|"); !ok {
			return nil
		}
	}
}
