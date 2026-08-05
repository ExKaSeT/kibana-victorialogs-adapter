package query

import "fmt"

type TermHandler struct{}

func (h *TermHandler) QueryType() string { return "term" }

func (h *TermHandler) Translate(node ASTNode) (string, error) {
	n, ok := node.(*TermNode)
	if !ok {
		return "", fmt.Errorf("expected TermNode, got %T", node)
	}
	return n.Field + ":" + n.Value, nil
}
