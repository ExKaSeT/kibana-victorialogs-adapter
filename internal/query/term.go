package query

import (
	"fmt"
	"regexp"
	"strconv"
)

var bareTerm = regexp.MustCompile(`^[[:alnum:]_./@-]+$`)

type TermHandler struct {
	keywordAliases keywordAliases
	streamLabels   map[string]string
}

func (h *TermHandler) QueryType() string { return "term" }

func (h *TermHandler) Translate(node ASTNode) (string, error) {
	n, ok := node.(*TermNode)
	if !ok {
		return "", fmt.Errorf("expected TermNode, got %T", node)
	}
	if n.Value == "" {
		return "", ErrMatchNone
	}
	if n.exactComparison(h.keywordAliases, h.streamLabels) {
		return exactValue(h.keywordAliases.source(n.Field), n.Value), nil
	}
	return FormatField(n.Field) + ":" + n.Value, nil
}

// Bare terms on ordinary fields search tokens, including values inside
// JSON-encoded arrays. The planner must never fold these into exact lists.
func (n *TermNode) exactComparison(aliases keywordAliases, labels map[string]string) bool {
	return labels[n.Field] != "" || aliases[n.Field] != "" ||
		!bareTerm.MatchString(n.Field) || !bareTerm.MatchString(n.Value) || n.Value[0] == '-'
}

func exactValue(field, value string) string {
	return strconv.Quote(field) + ":=" + strconv.Quote(value)
}

type keywordAliases map[string]string

func (aliases keywordAliases) source(field string) string {
	if source := aliases[field]; source != "" {
		return source
	}
	return field
}
