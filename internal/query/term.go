package query

import (
	"fmt"
	"regexp"
	"strconv"
)

var bareTerm = regexp.MustCompile(`^[[:alnum:]_./@-]+$`)

type TermHandler struct{ keywordSubfields []string }

func (h *TermHandler) QueryType() string { return "term" }

func (h *TermHandler) Translate(node ASTNode) (string, error) {
	n, ok := node.(*TermNode)
	if !ok {
		return "", fmt.Errorf("expected TermNode, got %T", node)
	}
	for _, field := range h.keywordSubfields {
		if n.Field == field {
			return exactValue(n.Field, n.Value), nil
		}
	}
	// Keep existing token searches for bare values, including values stored
	// inside JSON-encoded arrays. Quote composite literals as a single value.
	if bareTerm.MatchString(n.Field) && bareTerm.MatchString(n.Value) && n.Value[0] != '-' {
		return n.Field + ":" + n.Value, nil
	}
	return exactValue(n.Field, n.Value), nil
}

func exactValue(field, value string) string {
	if value == "" {
		return emptyValue(field)
	}
	return strconv.Quote(field) + ":=" + strconv.Quote(value)
}
