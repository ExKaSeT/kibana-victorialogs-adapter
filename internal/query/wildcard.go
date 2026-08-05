package query

import "fmt"

type WildcardHandler struct{}

func (h *WildcardHandler) QueryType() string { return "wildcard" }

func (h *WildcardHandler) Translate(node ASTNode) (string, error) {
	n, ok := node.(*WildcardNode)
	if !ok {
		return "", fmt.Errorf("expected WildcardNode, got %T", node)
	}
	return n.Field + ":" + n.Pattern, nil
}
