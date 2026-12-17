package query

import (
	"fmt"
	"strconv"
	"strings"
)

type PrefixHandler struct{ keywordAliases keywordAliases }

func (h *PrefixHandler) QueryType() string { return "prefix" }

func (h *PrefixHandler) Translate(node ASTNode) (string, error) {
	n, ok := node.(*PrefixNode)
	if !ok {
		return "", fmt.Errorf("expected PrefixNode, got %T", node)
	}
	prefix := n.Prefix
	if prefix != "" && (!bareTerm.MatchString(prefix) || strings.HasPrefix(prefix, "-")) {
		prefix = strconv.Quote(prefix)
	}
	return FormatField(h.keywordAliases.source(n.Field)) + ":" + prefix + "*", nil
}
