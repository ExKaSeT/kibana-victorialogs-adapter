package query

import "fmt"

type PrefixHandler struct{}

func (h *PrefixHandler) QueryType() string { return "prefix" }

func (h *PrefixHandler) Translate(node ASTNode) (string, error) {
	n, ok := node.(*PrefixNode)
	if !ok {
		return "", fmt.Errorf("expected PrefixNode, got %T", node)
	}
	return n.Field + ":" + n.Prefix + "*", nil
}
