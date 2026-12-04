package query

import "fmt"

type PrefixHandler struct{ keywordAliases keywordAliases }

func (h *PrefixHandler) QueryType() string { return "prefix" }

func (h *PrefixHandler) Translate(node ASTNode) (string, error) {
	n, ok := node.(*PrefixNode)
	if !ok {
		return "", fmt.Errorf("expected PrefixNode, got %T", node)
	}
	return h.keywordAliases.source(n.Field) + ":" + n.Prefix + "*", nil
}
