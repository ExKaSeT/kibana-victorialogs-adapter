package query

import "fmt"

type QueryStringHandler struct{}

func (h *QueryStringHandler) QueryType() string { return "query_string" }

func (h *QueryStringHandler) Translate(node ASTNode) (string, error) {
	n, ok := node.(*QueryStringNode)
	if !ok {
		return "", fmt.Errorf("expected QueryStringNode, got %T", node)
	}
	return n.Query, nil
}
