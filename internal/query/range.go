package query

import (
	"fmt"
	"strings"
)

var rangeOpSymbols = map[string]string{
	"gte": ">=",
	"gt":  ">",
	"lte": "<=",
	"lt":  "<",
}

type RangeHandler struct{}

func (h *RangeHandler) QueryType() string { return "range" }

func (h *RangeHandler) Translate(node ASTNode) (string, error) {
	n, ok := node.(*RangeNode)
	if !ok {
		return "", fmt.Errorf("expected RangeNode, got %T", node)
	}

	parts := make([]string, 0, len(n.Conditions))
	for _, c := range n.Conditions {
		op, ok := rangeOpSymbols[c.Op]
		if !ok {
			return "", fmt.Errorf("unsupported range operator: %s", c.Op)
		}
		parts = append(parts, n.Field+":"+op+c.Value)
	}

	return strings.Join(parts, " AND "), nil
}
