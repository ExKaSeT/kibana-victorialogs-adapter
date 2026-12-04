package query

import (
	"fmt"
	"strconv"
	"strings"
)

type multiMatchNode struct {
	fields   []string
	text     string
	phrase   bool
	operator string
}

func (n *multiMatchNode) NodeType() string { return "multi_match" }

type multiMatchHandler struct {
	defaultFields  []string
	keywordAliases keywordAliases
}

func (h multiMatchHandler) QueryType() string { return "multi_match" }

func (h multiMatchHandler) Translate(node ASTNode) (string, error) {
	n, ok := node.(*multiMatchNode)
	if !ok {
		return "", fmt.Errorf("expected multiMatchNode, got %T", node)
	}
	fields := n.fields
	if len(fields) == 0 {
		fields = h.defaultFields
	}
	if len(fields) == 0 {
		fields = []string{"*"}
	}
	terms := splitTerms(n.text)
	if len(terms) == 0 {
		return "", ErrMatchNone
	}
	filter := strconv.Quote(n.text)
	if !n.phrase {
		for i, term := range terms {
			terms[i] = strconv.Quote(term)
		}
		filter = terms[0]
		if len(terms) > 1 {
			fn := "contains_any"
			if strings.EqualFold(n.operator, "and") {
				fn = "contains_all"
			}
			filter = fn + "(" + strings.Join(terms, ", ") + ")"
		}
	}
	parts := make([]string, 0, len(fields))
	for _, field := range fields {
		if source := h.keywordAliases[field]; source != "" {
			parts = append(parts, exactValue(source, n.text))
			continue
		}
		prefix := strconv.Quote(field)
		if name, wildcard := strings.CutSuffix(field, "*"); wildcard {
			prefix = "*"
			if name != "" {
				prefix = strconv.Quote(name) + "*"
			}
		}
		parts = append(parts, prefix+":"+filter)
	}
	return "(" + strings.Join(parts, " OR ") + ")", nil
}
