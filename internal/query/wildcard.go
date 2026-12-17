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
	field := h.keywordAliases.source(n.Field)
	if n.Pattern == "*" {
		return FormatField(field) + ":*", nil
	}
	if bareTerm.MatchString(n.Pattern) && !strings.HasPrefix(n.Pattern, "-") {
		return FormatField(field) + ":" + n.Pattern, nil
	}
	if prefix, ok := strings.CutSuffix(n.Pattern, "*"); ok && bareTerm.MatchString(prefix) && !strings.HasPrefix(prefix, "-") {
		return FormatField(field) + ":" + prefix + "*", nil
	}
	if simpleQueryStringTerm.MatchString(n.Pattern) {
		word := `[\pL\pN_]`
		return vlPhrase(field, `(?:^|[^\pL\pN_])`+wildcardPattern(n.Pattern, word, word+"*")+`(?:$|[^\pL\pN_])`), nil
	}
	return vlPhrase(field, wildcardPattern(n.Pattern, ".", ".*")), nil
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
