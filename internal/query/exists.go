package query

import "fmt"

type ExistsHandler struct{}

func (h *ExistsHandler) QueryType() string { return "exists" }

func (h *ExistsHandler) Translate(node ASTNode) (string, error) {
	n, ok := node.(*ExistsNode)
	if !ok {
		return "", fmt.Errorf("expected ExistsNode, got %T", node)
	}
	return n.Field + ":*", nil
}
