package query

import (
	"fmt"
	"regexp"
)

type FuzzyNode struct {
	Field string
	Value string
}

func (n *FuzzyNode) NodeType() string { return "fuzzy" }

type FuzzyHandler struct{ keywordAliases keywordAliases }

func (h *FuzzyHandler) QueryType() string { return "fuzzy" }

func (h *FuzzyHandler) Translate(node ASTNode) (string, error) {
	n, ok := node.(*FuzzyNode)
	if !ok {
		return "", fmt.Errorf("fuzzy handler: wrong node type")
	}
	// LogsQL has no native fuzzy; approximate with regex contains.
	return vlPhrase(h.keywordAliases.source(n.Field), regexp.QuoteMeta(n.Value)), nil
}
