package query

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

type QueryStringHandler struct {
	fieldTypes     map[string]string
	keywordAliases keywordAliases
}

var simpleQueryStringTerm = regexp.MustCompile(`^[\pL\pN_*?]+$`)

func (h *QueryStringHandler) QueryType() string { return "query_string" }

func (h *QueryStringHandler) Translate(node ASTNode) (string, error) {
	n, ok := node.(*QueryStringNode)
	if !ok {
		return "", fmt.Errorf("expected QueryStringNode, got %T", node)
	}
	if len(n.Fields) == 0 {
		return h.keywordAliases.rewriteFilter(n.Query), nil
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
		parts = append(parts, regexpFilter(h.keywordAliases.source(field), pattern))
	}
	return "(" + strings.Join(parts, " OR ") + ")", nil
}

func quotedLogTokenEnd(text string, start int) int {
	quote := text[start]
	for i := start + 1; i < len(text); i++ {
		switch {
		case text[i] == quote:
			return i + 1
		case text[i] == '\\' && quote != '`':
			i++
		}
	}
	return len(text)
}

// rewriteFilter handles the field qualifiers in the unscoped query_string
// passthrough. Quoted values can contain field names and LogsQL syntax.
func (aliases keywordAliases) rewriteFilter(filter string) string {
	if len(aliases) == 0 {
		return filter
	}
	var result strings.Builder
	for i := 0; i < len(filter); {
		start := i
		var field string
		switch filter[i] {
		case '"', '\'', '`':
			i = quotedLogTokenEnd(filter, i)
			field, _ = strconv.Unquote(filter[start:i])
		default:
			for i < len(filter) && !strings.ContainsRune(" \t\r\n():|,\"'`", rune(filter[i])) {
				i++
			}
			field = filter[start:i]
		}
		if i == start {
			i++
		}
		if source := aliases[field]; source != "" && i < len(filter) && filter[i] == ':' {
			result.WriteString(strconv.Quote(source))
		} else {
			result.WriteString(filter[start:i])
		}
	}
	return result.String()
}

// HasPipeline reports whether a LogsQL stage separator appears outside a
// quoted token, ignoring escaped pipes and the Lucene || operator.
func HasPipeline(logsQL string) bool {
	for i := 0; i < len(logsQL); i++ {
		switch logsQL[i] {
		case '"', '\'', '`':
			i = quotedLogTokenEnd(logsQL, i) - 1
		case '\\':
			i++
		case '|':
			if i+1 < len(logsQL) && logsQL[i+1] == '|' {
				i++
				continue
			}
			return true
		}
	}
	return false
}

// hasQueryPipeline checks participating fieldless query strings before the
// translator extracts stream selectors. Optional should clauses are ignored
// under the same conditions as BoolHandler.
func hasQueryPipeline(node ASTNode) bool {
	switch n := node.(type) {
	case *QueryStringNode:
		return len(n.Fields) == 0 && HasPipeline(n.Query)
	case *BoolNode:
		if slices.ContainsFunc(n.Must, hasQueryPipeline) ||
			slices.ContainsFunc(n.Filter, hasQueryPipeline) ||
			slices.ContainsFunc(n.MustNot, hasQueryPipeline) {
			return true
		}
		return (n.MinimumShouldMatch > 0 || len(n.Must)+len(n.Filter) == 0) &&
			slices.ContainsFunc(n.Should, hasQueryPipeline)
	case *ConstantScoreNode:
		return hasQueryPipeline(n.Inner)
	case *FunctionScoreNode:
		return hasQueryPipeline(n.Inner)
	case *BoostingNode:
		return hasQueryPipeline(n.Positive)
	case *DisMaxNode:
		return slices.ContainsFunc(n.Queries, hasQueryPipeline)
	default:
		return false
	}
}
