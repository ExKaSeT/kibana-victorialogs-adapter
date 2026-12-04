package query

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

type WildcardHandler struct {
	fieldTypes     map[string]string
	keywordAliases keywordAliases
}

func (h *WildcardHandler) QueryType() string { return "wildcard" }

func (h *WildcardHandler) Translate(node ASTNode) (string, error) {
	n, ok := node.(*WildcardNode)
	if !ok {
		return "", fmt.Errorf("expected WildcardNode, got %T", node)
	}
	switch h.fieldTypes[n.Field] {
	case "keyword", "constant_keyword", "wildcard":
		return regexpFilter(h.keywordAliases.source(n.Field), "^(?:"+wildcardPattern(n.Pattern, ".", ".*")+")$"), nil
	}
	return n.Field + ":" + n.Pattern, nil
}

func wildcardPattern(pattern, char, chars string) string {
	var result strings.Builder
	escaped := false
	for _, r := range pattern {
		switch {
		case escaped:
			result.WriteString(regexp.QuoteMeta(string(r)))
			escaped = false
		case r == '\\':
			escaped = true
		case r == '*':
			result.WriteString(chars)
		case r == '?':
			result.WriteString(char)
		default:
			result.WriteString(regexp.QuoteMeta(string(r)))
		}
	}
	if escaped {
		result.WriteString(`\\`)
	}
	return result.String()
}

func regexpFilter(field, pattern string) string {
	return strconv.Quote(field) + ":~" + strconv.Quote(pattern)
}
