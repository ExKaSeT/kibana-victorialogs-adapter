package query

import "fmt"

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
	return fmt.Sprintf(`%s:~"%s"`, h.keywordAliases.source(n.Field), n.Pattern), nil
}
