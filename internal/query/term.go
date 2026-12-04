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
	if h.streamLabels[n.Field] != "" || h.keywordAliases[n.Field] != "" {
		return exactValue(h.keywordAliases.source(n.Field), n.Value), nil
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

type keywordAliases map[string]string

func (aliases keywordAliases) source(field string) string {
	if source := aliases[field]; source != "" {
		return source
	}
	return field
}
