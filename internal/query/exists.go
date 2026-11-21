package query

import (
	"fmt"
	"strconv"

	"example.com/kibana-victorialogs-adapter/internal/logfields"
)

type ExistsHandler struct{}

func (h *ExistsHandler) QueryType() string { return "exists" }

func (h *ExistsHandler) Translate(node ASTNode) (string, error) {
	n, ok := node.(*ExistsNode)
	if !ok {
		return "", fmt.Errorf("expected ExistsNode, got %T", node)
	}
	if n.Field == logfields.EmptyFields {
		return "(* AND NOT *)", nil
	}
	nonempty := strconv.Quote(n.Field) + ":*"
	if !logfields.CanBeEmpty(n.Field) {
		return nonempty, nil
	}
	return "(" + nonempty + " OR " + emptyValue(n.Field) + ")", nil
}

func emptyValue(field string) string {
	return logfields.EmptyFields + ":json_array_contains_any(" + strconv.Quote(field) + ")"
}
