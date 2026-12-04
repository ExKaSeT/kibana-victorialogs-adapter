package query

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// TermsNode is the ES "terms" query: a field matching any of a value set.
type TermsNode struct {
	Field       string
	Values      []string
	streamExact bool
}

func (n *TermsNode) NodeType() string { return "terms" }

type TermsHandler struct{ keywordAliases keywordAliases }

func (h *TermsHandler) QueryType() string { return "terms" }

func (h *TermsHandler) Translate(node ASTNode) (string, error) {
	n, ok := node.(*TermsNode)
	if !ok {
		return "", fmt.Errorf("terms handler: wrong node type")
	}
	if len(n.Values) == 0 {
		return matchAllLogsQL, nil
	}
	quoted := make([]string, 0, len(n.Values))
	includesEmpty := false
	for _, v := range n.Values {
		if v == "" {
			includesEmpty = true
			continue
		}
		quoted = append(quoted, strconv.Quote(v))
	}
	source := h.keywordAliases.source(n.Field)
	if len(quoted) == 0 {
		return emptyValue(source), nil
	}
	field := source
	if !bareTerm.MatchString(field) {
		field = strconv.Quote(field)
	}
	in := fmt.Sprintf("%s:in(%s)", field, strings.Join(quoted, ","))
	if includesEmpty {
		return "(" + in + " OR " + emptyValue(source) + ")", nil
	}
	return in, nil
}

// MatchNoneNode is the ES "match_none" query: matches no documents. The proxy
// short-circuits it (answers an empty result without calling VL).
type MatchNoneNode struct{}

func (n *MatchNoneNode) NodeType() string { return "match_none" }

type MatchNoneHandler struct{}

func (h *MatchNoneHandler) QueryType() string { return "match_none" }

func (h *MatchNoneHandler) Translate(_ ASTNode) (string, error) {
	return "", ErrMatchNone
}

// ConstantScoreNode holds the score-stripped inner filter; VL has no scoring so
// the inner clause translates unchanged.
type ConstantScoreNode struct {
	Inner ASTNode
}

func (n *ConstantScoreNode) NodeType() string { return "constant_score" }

// FunctionScoreNode holds the scored query; falls back to match-all when absent.
type FunctionScoreNode struct {
	Inner ASTNode
}

func (n *FunctionScoreNode) NodeType() string { return "function_score" }

// BoostingNode keeps only the positive clause (the negative clause only lowers
// scores, which VL does not compute).
type BoostingNode struct {
	Positive ASTNode
}

func (n *BoostingNode) NodeType() string { return "boosting" }

// DisMaxNode holds the dis_max queries, OR-joined.
type DisMaxNode struct {
	Queries []ASTNode
}

func (n *DisMaxNode) NodeType() string { return "dis_max" }

// wrapperHandler recurses into one inner clause via the registry. Wrappers exist
// because ES nests scoring decorators around real filters; VL ignores scoring.
type wrapperHandler struct {
	queryType string
	registry  *Registry
}

func (h *wrapperHandler) QueryType() string { return h.queryType }

func (h *wrapperHandler) Translate(node ASTNode) (string, error) {
	switch n := node.(type) {
	case *ConstantScoreNode:
		return h.translateInner(n.Inner)
	case *BoostingNode:
		return h.translateInner(n.Positive)
	case *FunctionScoreNode:
		if n.Inner == nil {
			return matchAllLogsQL, nil
		}
		return h.translateInner(n.Inner)
	}
	return "", fmt.Errorf("%s handler: wrong node type %T", h.queryType, node)
}

func (h *wrapperHandler) translateInner(inner ASTNode) (string, error) {
	if inner == nil {
		return matchAllLogsQL, nil
	}
	return h.registry.Translate(inner)
}

// DisMaxHandler OR-joins the inner queries, always parenthesized so the group
// keeps correct precedence when nested under another query.
type DisMaxHandler struct {
	registry *Registry
}

func (h *DisMaxHandler) QueryType() string { return "dis_max" }

func (h *DisMaxHandler) Translate(node ASTNode) (string, error) {
	n, ok := node.(*DisMaxNode)
	if !ok {
		return "", fmt.Errorf("dis_max handler: wrong node type")
	}
	parts := make([]string, 0, len(n.Queries))
	for _, q := range n.Queries {
		translated, err := h.registry.Translate(q)
		if errors.Is(err, ErrMatchNone) {
			continue
		}
		if err != nil {
			return "", err
		}
		parts = append(parts, translated)
	}
	if len(parts) == 0 {
		if len(n.Queries) > 0 {
			return "", ErrMatchNone
		}
		return matchAllLogsQL, nil
	}
	return "(" + strings.Join(parts, " OR ") + ")", nil
}

func parseTerms(data json.RawMessage) (ASTNode, error) {
	var fields map[string][]any
	if err := json.Unmarshal(data, &fields); err != nil {
		return nil, fmt.Errorf("parse terms query: %w", err)
	}
	for field, raw := range fields {
		values := make([]string, 0, len(raw))
		exact := len(fields) == 1
		for _, v := range raw {
			exact = exact && exactStreamScalar(v)
			values = append(values, formatValue(v))
		}
		return &TermsNode{Field: field, Values: values, streamExact: exact}, nil
	}
	return nil, fmt.Errorf("empty terms query")
}

func parseConstantScore(data json.RawMessage) (ASTNode, error) {
	inner, err := parseWrapperClause(data, "constant_score", []string{"filter", "query"})
	if err != nil {
		return nil, err
	}
	return &ConstantScoreNode{Inner: inner}, nil
}

func parseFunctionScore(data json.RawMessage) (ASTNode, error) {
	inner, err := parseWrapperClause(data, "function_score", []string{"query"})
	if err != nil {
		return nil, err
	}
	return &FunctionScoreNode{Inner: inner}, nil
}

func parseBoosting(data json.RawMessage) (ASTNode, error) {
	inner, err := parseWrapperClause(data, "boosting", []string{"positive"})
	if err != nil {
		return nil, err
	}
	return &BoostingNode{Positive: inner}, nil
}

// parseWrapperClause extracts the first listed inner clause key from a wrapper
// query and parses it. A missing clause yields a nil inner (match-all).
func parseWrapperClause(data json.RawMessage, qtype string, keys []string) (ASTNode, error) {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(data, &obj); err != nil {
		return nil, fmt.Errorf("parse %s query: %w", qtype, err)
	}
	for _, k := range keys {
		if raw, ok := obj[k]; ok {
			return parseQuery(raw)
		}
	}
	return nil, nil
}

func parseDisMax(data json.RawMessage) (ASTNode, error) {
	var obj struct {
		Queries []json.RawMessage `json:"queries"`
	}
	if err := json.Unmarshal(data, &obj); err != nil {
		return nil, fmt.Errorf("parse dis_max query: %w", err)
	}
	queries := make([]ASTNode, 0, len(obj.Queries))
	for _, raw := range obj.Queries {
		node, err := parseQuery(raw)
		if err != nil {
			return nil, err
		}
		queries = append(queries, node)
	}
	return &DisMaxNode{Queries: queries}, nil
}

func parseMatchNone(json.RawMessage) (ASTNode, error) { return &MatchNoneNode{}, nil }
