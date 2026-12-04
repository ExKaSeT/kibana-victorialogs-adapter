package query

import (
	"fmt"
	"strconv"

	"example.com/kibana-victorialogs-adapter/internal/logfields"
)

type ExistsHandler struct{ keywordAliases keywordAliases }

func (h *ExistsHandler) QueryType() string { return "exists" }

func (h *ExistsHandler) Translate(node ASTNode) (string, error) {
	n, ok := node.(*ExistsNode)
	if !ok {
		return "", fmt.Errorf("expected ExistsNode, got %T", node)
	}
	return fieldExists(h.keywordAliases.source(n.Field)), nil
}

func fieldExists(field string) string {
	if field == logfields.EmptyFields {
		return "(* AND NOT *)"
	}
	nonempty := strconv.Quote(field) + ":*"
	if !logfields.CanBeEmpty(field) {
		return nonempty
	}
	return "(" + nonempty + " OR " + emptyValue(field) + ")"
}

func emptyValue(field string) string {
	return logfields.EmptyFields + ":json_array_contains_any(" + strconv.Quote(field) + ")"
}
