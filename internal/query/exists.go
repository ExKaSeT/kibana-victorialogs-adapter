package query

import (
	"fmt"
	"strconv"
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
	return strconv.Quote(field) + ":*"
}
