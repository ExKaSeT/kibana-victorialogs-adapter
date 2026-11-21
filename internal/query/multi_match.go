package query

import (
	"encoding/json"
	"fmt"
	"strings"
)

// parseMultiMatch builds a disjunction (should) of MatchNodes, one per field.
// Field boosts (^N) are parsed and dropped — VL has no scoring. A single field
// collapses to a bare MatchNode so it renders without grouping.
func parseMultiMatch(data json.RawMessage) (ASTNode, error) {
	var obj struct {
		Query    string   `json:"query"`
		Fields   []string `json:"fields"`
		Type     string   `json:"type"`
		Operator string   `json:"operator"`
	}
	if err := json.Unmarshal(data, &obj); err != nil {
		return nil, fmt.Errorf("parse multi_match: %w", err)
	}
	fields := unboostedFields(obj.Fields)
	if len(fields) > 0 && obj.Type != "phrase" {
		return matchAcrossFields(fields, obj.Query, obj.Operator), nil
	}
	return &multiMatchNode{fields: fields, text: obj.Query, phrase: obj.Type == "phrase", operator: obj.Operator}, nil
}

// parseCombinedFields builds match-and nodes across fields: every term must
// match (AND within a field); fields are OR'd. A single field collapses to a
// bare MatchNode.
func parseCombinedFields(data json.RawMessage) (ASTNode, error) {
	q, fields, err := parseFieldsQuery(data, "combined_fields")
	if err != nil {
		return nil, err
	}
	return matchAcrossFields(fields, q, "and"), nil
}

// matchAcrossFields returns a bare MatchNode when there is one field, else a
// should-joined BoolNode across fields (operator applied within each field).
func matchAcrossFields(fields []string, q, operator string) ASTNode {
	if len(fields) == 1 {
		return &MatchNode{Field: fields[0], Query: q, Operator: operator}
	}
	node := &BoolNode{}
	for _, f := range fields {
		node.Should = append(node.Should, &MatchNode{Field: f, Query: q, Operator: operator})
	}
	return node
}

// parseFieldsQuery extracts the "query" string and "fields" array (boosts
// stripped) from a multi-field text query. queryType labels errors only.
func parseFieldsQuery(data json.RawMessage, queryType string) (string, []string, error) {
	var obj struct {
		Query  string   `json:"query"`
		Fields []string `json:"fields"`
	}
	if err := json.Unmarshal(data, &obj); err != nil {
		return "", nil, fmt.Errorf("parse %s query: %w", queryType, err)
	}
	fields := unboostedFields(obj.Fields)
	if len(fields) == 0 {
		return "", nil, fmt.Errorf("%s requires at least one field", queryType)
	}
	return obj.Query, fields, nil
}

func unboostedFields(input []string) []string {
	fields := make([]string, 0, len(input))
	for _, f := range input {
		if v := stripBoost(f); v != "" {
			fields = append(fields, v)
		}
	}
	return fields
}

func stripBoost(field string) string {
	if i := strings.IndexByte(field, '^'); i >= 0 {
		return field[:i]
	}
	return field
}

// parseSimpleQueryString tokenizes the query into must/should/must_not clauses
// against the first field. With no fields it degrades to a raw query_string
// (VL's LogsQL is close enough to Lucene for a pass-through approximation).
func parseSimpleQueryString(data json.RawMessage) (ASTNode, error) {
	var obj struct {
		Query  string   `json:"query"`
		Fields []string `json:"fields"`
	}
	if err := json.Unmarshal(data, &obj); err != nil {
		return nil, fmt.Errorf("parse simple_query_string: %w", err)
	}
	if len(obj.Fields) == 0 {
		return &QueryStringNode{Query: obj.Query}, nil
	}
	field := stripBoost(obj.Fields[0])
	node := &BoolNode{}
	for _, tok := range tokenizeSQS(obj.Query) {
		node.apply(tok, field)
	}
	if len(node.Must) > 0 && len(node.Should) > 0 {
		node.MinimumShouldMatch = 1
	}
	return node, nil
}

// apply routes a token to its bool clause as a match, phrase, or prefix node.
func (n *BoolNode) apply(t sqsToken, field string) {
	var child ASTNode
	switch {
	case t.phrase:
		child = &MatchNode{Field: field, Query: t.text, phrase: true}
	case t.prefix:
		child = &PrefixNode{Field: field, Prefix: t.text}
	default:
		child = &MatchNode{Field: field, Query: t.text}
	}
	switch t.mod {
	case '+':
		n.Must = append(n.Must, child)
	case '-':
		n.MustNot = append(n.MustNot, child)
	default:
		n.Should = append(n.Should, child)
	}
}

// sqsToken is one parsed simple_query_string term.
type sqsToken struct {
	mod    byte // '+', '-', or 0 (should)
	text   string
	phrase bool
	prefix bool
}

// tokenizeSQS splits a simple_query_string into terms honoring +, -, and quotes.
func tokenizeSQS(q string) []sqsToken {
	var toks []sqsToken
	for i := 0; i < len(q); {
		if q[i] == ' ' {
			i++
			continue
		}
		var mod byte
		if q[i] == '+' || q[i] == '-' {
			mod, i = q[i], i+1
		}
		if i < len(q) && q[i] == '"' {
			end := strings.IndexByte(q[i+1:], '"')
			if end < 0 {
				toks = append(toks, sqsToken{mod: mod, text: q[i+1:], phrase: true})
				return toks
			}
			toks = append(toks, sqsToken{mod: mod, text: q[i+1 : i+1+end], phrase: true})
			i += end + 2
			continue
		}
		start := i
		for i < len(q) && q[i] != ' ' {
			i++
		}
		raw := q[start:i]
		prefix := strings.HasSuffix(raw, "*")
		if prefix {
			raw = strings.TrimSuffix(raw, "*")
		}
		toks = append(toks, sqsToken{mod: mod, text: raw, prefix: prefix})
	}
	return toks
}
