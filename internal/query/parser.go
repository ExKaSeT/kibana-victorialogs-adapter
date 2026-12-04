package query

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
)

func Parse(data []byte) (ASTNode, error) {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("parse query: %w", err)
	}

	queryRaw, ok := raw["query"]
	if !ok {
		// ES treats a search with no "query" as match_all — e.g. an aggs-only
		// request from a Lens visualization, or a bare {"size": N}. Default to
		// matching everything instead of rejecting the request.
		return &MatchAllNode{}, nil
	}

	return parseQuery(queryRaw)
}

func parseQuery(data json.RawMessage) (ASTNode, error) {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(data, &obj); err != nil {
		return nil, fmt.Errorf("parse query object: %w", err)
	}

	if len(obj) == 0 {
		// An empty query object means "match everything" (e.g. a Kibana Discover
		// clause whose only content was a @timestamp range that got stripped).
		return &MatchAllNode{}, nil
	}

	for queryType, queryData := range obj {
		switch queryType {
		case "match_all":
			return &MatchAllNode{}, nil
		case "term":
			return parseTerm(queryData)
		case "range":
			return parseRange(queryData)
		case "bool":
			return parseBool(queryData)
		case "query_string":
			return parseQueryString(queryData)
		case "wildcard":
			return parseWildcard(queryData)
		case "exists":
			return parseExists(queryData)
		case "prefix":
			return parsePrefix(queryData)
		case "regexp":
			return parseRegexp(queryData)
		case "fuzzy":
			return parseFuzzy(queryData)
		case "match":
			return parseMatch(queryData)
		case "match_phrase":
			return parseMatchPhrase(queryData)
		case "match_phrase_prefix":
			return parseMatchPhrasePrefix(queryData)
		case "match_bool_prefix":
			return parseMatchBoolPrefix(queryData)
		case "multi_match":
			return parseMultiMatch(queryData)
		case "combined_fields":
			return parseCombinedFields(queryData)
		case "simple_query_string":
			return parseSimpleQueryString(queryData)
		case "terms":
			return parseTerms(queryData)
		case "constant_score":
			return parseConstantScore(queryData)
		case "function_score":
			return parseFunctionScore(queryData)
		case "boosting":
			return parseBoosting(queryData)
		case "dis_max":
			return parseDisMax(queryData)
		case "match_none":
			return parseMatchNone(queryData)
		default:
			return nil, &UnsupportedFeatureError{Kind: KindQuery, Feature: queryType, Reason: "no LogsQL translation"}
		}
	}

	return nil, fmt.Errorf("empty query object")
}

func parseTerm(data json.RawMessage) (ASTNode, error) {
	var fields map[string]any
	if err := json.Unmarshal(data, &fields); err != nil {
		return nil, fmt.Errorf("parse term query: %w", err)
	}

	for field, value := range fields {
		return &TermNode{Field: field, Value: formatValue(value), streamExact: len(fields) == 1 && exactStreamOptions(value, "value")}, nil
	}

	return nil, fmt.Errorf("empty term query")
}

func formatValue(v any) string {
	switch val := v.(type) {
	case string:
		return val
	case float64:
		if val == float64(int64(val)) {
			return fmt.Sprintf("%d", int64(val))
		}
		return fmt.Sprintf("%g", val)
	case bool:
		return fmt.Sprintf("%t", val)
	case map[string]any:
		if inner, ok := val["value"]; ok {
			return formatValue(inner)
		}
		return fmt.Sprintf("%v", val)
	default:
		return fmt.Sprintf("%v", val)
	}
}

var rangeOpOrder = map[string]int{"gte": 0, "gt": 1, "lte": 2, "lt": 3}

func parseRange(data json.RawMessage) (ASTNode, error) {
	var fields map[string]map[string]any
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	if err := decoder.Decode(&fields); err != nil {
		return nil, fmt.Errorf("parse range query: %w", err)
	}

	for field, conditions := range fields {
		node := &RangeNode{Field: field}

		ops := make([]string, 0, len(conditions))
		for op := range conditions {
			ops = append(ops, op)
		}
		sort.Slice(ops, func(i, j int) bool {
			return rangeOpOrder[ops[i]] < rangeOpOrder[ops[j]]
		})

		for _, op := range ops {
			switch op {
			case "time_zone":
				node.TimeZone = formatValue(conditions[op])
				continue
			case "format":
				node.Format = formatValue(conditions[op])
				continue
			case "boost":
				continue
			}
			node.Conditions = append(node.Conditions, RangeCondition{
				Op:    op,
				Value: formatValue(conditions[op]),
			})
		}

		return node, nil
	}

	return nil, fmt.Errorf("empty range query")
}

func parseBool(data json.RawMessage) (ASTNode, error) {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(data, &obj); err != nil {
		return nil, fmt.Errorf("parse bool query: %w", err)
	}

	node := &BoolNode{}
	for _, clause := range []struct {
		key string
		dst *[]ASTNode
	}{
		{"must", &node.Must},
		{"filter", &node.Filter},
		{"should", &node.Should},
		{"must_not", &node.MustNot},
	} {
		raw, ok := obj[clause.key]
		if !ok {
			continue
		}
		nodes, err := parseClauseArray(raw)
		if err != nil {
			return nil, err
		}
		*clause.dst = nodes
	}
	if raw := obj["minimum_should_match"]; len(raw) > 0 && string(raw) != "null" {
		minimum, err := parseMinimumShouldMatch(raw, len(node.Should))
		if err != nil {
			return nil, err
		}
		node.MinimumShouldMatch = minimum
	}
	if raw := obj["adjust_pure_negative"]; len(raw) > 0 {
		var adjust *bool
		if err := json.Unmarshal(raw, &adjust); err != nil {
			return nil, fmt.Errorf("parse bool adjust_pure_negative: %w", err)
		}
		node.DisablePureNegative = adjust != nil && !*adjust
	}
	return node, nil
}

func parseClauseArray(data json.RawMessage) ([]ASTNode, error) {
	var arr []json.RawMessage
	if err := json.Unmarshal(data, &arr); err != nil {
		node, singleErr := parseQuery(data)
		if singleErr != nil {
			return nil, fmt.Errorf("parse clause array: %w", err)
		}
		return []ASTNode{node}, nil
	}

	nodes := make([]ASTNode, 0, len(arr))
	for _, item := range arr {
		node, err := parseQuery(item)
		if err != nil {
			return nil, err
		}
		nodes = append(nodes, node)
	}

	return nodes, nil
}

func parseQueryString(data json.RawMessage) (ASTNode, error) {
	var obj struct {
		Query  *string  `json:"query"`
		Fields []string `json:"fields"`
	}
	if err := json.Unmarshal(data, &obj); err != nil {
		return nil, fmt.Errorf("parse query_string: %w", err)
	}

	if obj.Query == nil {
		return nil, fmt.Errorf("missing 'query' field in query_string")
	}

	return &QueryStringNode{Query: *obj.Query, Fields: obj.Fields}, nil
}

func parseWildcard(data json.RawMessage) (ASTNode, error) {
	field, value, err := parseFieldValueQuery(data, "wildcard")
	if err != nil {
		return nil, err
	}
	return &WildcardNode{Field: field, Pattern: value}, nil
}

func parseExists(data json.RawMessage) (ASTNode, error) {
	var obj map[string]string
	if err := json.Unmarshal(data, &obj); err != nil {
		return nil, fmt.Errorf("parse exists query: %w", err)
	}
	field, ok := obj["field"]
	if !ok || field == "" {
		return nil, fmt.Errorf("missing 'field' in exists query")
	}
	return &ExistsNode{Field: field}, nil
}

func parsePrefix(data json.RawMessage) (ASTNode, error) {
	field, value, err := parseFieldValueQuery(data, "prefix")
	if err != nil {
		return nil, err
	}
	return &PrefixNode{Field: field, Prefix: value}, nil
}

func parseRegexp(data json.RawMessage) (ASTNode, error) {
	field, value, err := parseFieldValueQuery(data, "regexp")
	if err != nil {
		return nil, err
	}
	return &RegexpNode{Field: field, Pattern: value}, nil
}

func parseFuzzy(data json.RawMessage) (ASTNode, error) {
	field, value, err := parseFieldValueQuery(data, "fuzzy")
	if err != nil {
		return nil, err
	}
	return &FuzzyNode{Field: field, Value: value}, nil
}

func parseMatch(data json.RawMessage) (ASTNode, error) {
	field, text, op, err := parseFieldTextQuery(data, "match")
	if err != nil {
		return nil, err
	}
	return &MatchNode{Field: field, Query: text, Operator: op, streamExact: exactStreamMatch(data, field)}, nil
}

func parseMatchPhrase(data json.RawMessage) (ASTNode, error) {
	field, text, _, err := parseFieldTextQuery(data, "match_phrase")
	if err != nil {
		return nil, err
	}
	return &MatchPhraseNode{Field: field, Query: text, streamExact: exactStreamMatch(data, field)}, nil
}

func parseMatchPhrasePrefix(data json.RawMessage) (ASTNode, error) {
	field, text, _, err := parseFieldTextQuery(data, "match_phrase_prefix")
	if err != nil {
		return nil, err
	}
	return &MatchPhrasePrefixNode{Field: field, Query: text}, nil
}

func parseMatchBoolPrefix(data json.RawMessage) (ASTNode, error) {
	field, text, op, err := parseFieldTextQuery(data, "match_bool_prefix")
	if err != nil {
		return nil, err
	}
	return &MatchBoolPrefixNode{Field: field, Query: text, Operator: op}, nil
}

// parseFieldTextQuery handles the match-family shape {field: "text"} or
// {field: {"query": "text", "operator": "and"}}, returning field, text, and
// operator ("" when absent). queryType labels errors only.
func parseFieldTextQuery(data json.RawMessage, queryType string) (field, text, operator string, err error) {
	var fields map[string]json.RawMessage
	if e := json.Unmarshal(data, &fields); e != nil {
		return "", "", "", fmt.Errorf("parse %s query: %w", queryType, e)
	}
	for f, raw := range fields {
		if s, ok := queryScalar(raw); ok {
			return f, s, "", nil
		}
		var obj struct {
			Query    json.RawMessage `json:"query"`
			Operator string          `json:"operator"`
		}
		if e := json.Unmarshal(raw, &obj); e == nil {
			if s, ok := queryScalar(obj.Query); ok {
				return f, s, obj.Operator, nil
			}
		}
		return "", "", "", fmt.Errorf("empty %s query", queryType)
	}
	return "", "", "", fmt.Errorf("empty %s query", queryType)
}

func queryScalar(raw json.RawMessage) (string, bool) {
	if len(raw) == 0 || string(raw) == "null" {
		return "", false
	}
	var str string
	if json.Unmarshal(raw, &str) == nil {
		return str, true
	}
	var num json.Number
	if json.Unmarshal(raw, &num) == nil {
		return string(num), true
	}
	var boolean bool
	if json.Unmarshal(raw, &boolean) == nil {
		return fmt.Sprint(boolean), true
	}
	return "", false
}

// parseFieldValueQuery handles the ES shape {field: {"value": "..."}} or {field: "..."},
// shared by wildcard, prefix, regexp, and fuzzy queries. queryType is used only for error messages.
func parseFieldValueQuery(data json.RawMessage, queryType string) (string, string, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return "", "", fmt.Errorf("parse %s query: %w", queryType, err)
	}
	for field, raw := range fields {
		var obj map[string]string
		if err := json.Unmarshal(raw, &obj); err == nil {
			if v, ok := obj["value"]; ok {
				return field, v, nil
			}
		}
		var value string
		if err := json.Unmarshal(raw, &value); err == nil {
			return field, value, nil
		}
	}
	return "", "", fmt.Errorf("empty %s query", queryType)
}
