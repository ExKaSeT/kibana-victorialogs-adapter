package query

import (
	"fmt"
	"regexp"
	"strings"
)

type QueryStringHandler struct{ fieldTypes map[string]string }

var simpleQueryStringTerm = regexp.MustCompile(`^[\pL\pN_*?]+$`)

func (h *QueryStringHandler) QueryType() string { return "query_string" }

func (h *QueryStringHandler) Translate(node ASTNode) (string, error) {
	n, ok := node.(*QueryStringNode)
	if !ok {
		return "", fmt.Errorf("expected QueryStringNode, got %T", node)
	}
	if len(n.Fields) == 0 {
		return n.Query, nil
	}
	if !simpleQueryStringTerm.MatchString(n.Query) {
		return "", &UnsupportedFeatureError{Kind: KindQuery, Feature: "query_string", Reason: "field-scoped queries require a single term or wildcard"}
	}
	parts := make([]string, 0, len(n.Fields))
	for _, field := range n.Fields {
		pattern := "^(?:" + wildcardPattern(n.Query, ".", ".*") + ")$"
		if h.fieldTypes[field] == "text" {
			word := `[\pL\pN_]`
			pattern = `(?i)(?:^|[^\pL\pN_])` + wildcardPattern(n.Query, word, word+"*") + `(?:$|[^\pL\pN_])`
		}
		parts = append(parts, regexpFilter(field, pattern))
	}
	return "(" + strings.Join(parts, " OR ") + ")", nil
}
