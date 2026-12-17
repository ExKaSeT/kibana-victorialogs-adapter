package query

import (
	"fmt"
	"regexp"
)

type RegexpNode struct {
	Field   string
	Pattern string
}

func (n *RegexpNode) NodeType() string { return "regexp" }

type RegexpHandler struct{ keywordAliases keywordAliases }

func (h *RegexpHandler) QueryType() string { return "regexp" }

func (h *RegexpHandler) Translate(node ASTNode) (string, error) {
	n, ok := node.(*RegexpNode)
	if !ok {
		return "", fmt.Errorf("regexp handler: wrong node type")
	}
	if _, err := regexp.Compile(n.Pattern); err != nil {
		return "", &UnsupportedFeatureError{Kind: KindQuery, Feature: "regexp", Reason: "pattern is not supported by the backend regular expression syntax"}
	}
	return vlPhrase(h.keywordAliases.source(n.Field), n.Pattern), nil
}
