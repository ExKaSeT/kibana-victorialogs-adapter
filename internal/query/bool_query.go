package query

import (
	"errors"
	"fmt"
	"strings"
)

type BoolHandler struct {
	registry *Registry
}

func NewBoolHandler(registry *Registry) *BoolHandler {
	return &BoolHandler{registry: registry}
}

func (h *BoolHandler) QueryType() string { return "bool" }

func (h *BoolHandler) Translate(node ASTNode) (string, error) {
	n, ok := node.(*BoolNode)
	if !ok {
		return "", fmt.Errorf("expected BoolNode, got %T", node)
	}

	// ES `filter` clauses are conjunctive like `must` (they only skip scoring,
	// which LogsQL has no concept of). Kibana Discover puts everything in filter.
	conj := make([]ASTNode, 0, len(n.Must)+len(n.Filter))
	conj = append(conj, n.Must...)
	conj = append(conj, n.Filter...)

	hasSiblings := len(conj) > 1 || len(n.Should) > 0 || len(n.MustNot) > 0
	var parts []string

	for _, child := range conj {
		translated, err := h.registry.Translate(child)
		// A must/filter clause that matches nothing empties the whole result;
		// propagate the short-circuit so the proxy skips the VL call.
		if errors.Is(err, ErrMatchNone) {
			return "", ErrMatchNone
		}
		if err != nil {
			return "", err
		}
		if hasSiblings && isShouldOnlyBool(child) {
			translated = "(" + translated + ")"
		}
		parts = append(parts, translated)
	}

	if len(n.Should) > 0 {
		shouldParts, err := h.translateAll(n.Should)
		if err != nil {
			return "", err
		}
		shouldExpr := strings.Join(shouldParts, " OR ")
		if len(parts) > 0 || len(n.MustNot) > 0 {
			shouldExpr = "(" + shouldExpr + ")"
		}
		parts = append(parts, shouldExpr)
	}

	for _, child := range n.MustNot {
		translated, err := h.registry.Translate(child)
		// must_not of a clause that matches nothing is a no-op; skip it.
		if errors.Is(err, ErrMatchNone) {
			continue
		}
		if err != nil {
			return "", err
		}
		parts = append(parts, "NOT "+translated)
	}

	result := strings.Join(parts, " AND ")
	if result == "" {
		// An all-filter query whose only clause was a stripped @timestamp range
		// (common in Kibana Discover) reduces to "match everything".
		return matchAllLogsQL, nil
	}
	return result, nil
}

func (h *BoolHandler) translateAll(nodes []ASTNode) ([]string, error) {
	out := make([]string, 0, len(nodes))
	for _, child := range nodes {
		translated, err := h.registry.Translate(child)
		// A should clause that matches nothing is simply dropped — it cannot
		// contribute to the disjunction.
		if errors.Is(err, ErrMatchNone) {
			continue
		}
		if err != nil {
			return nil, err
		}
		out = append(out, translated)
	}
	return out, nil
}

func isShouldOnlyBool(node ASTNode) bool {
	b, ok := node.(*BoolNode)
	return ok && len(b.Should) > 1 && len(b.Must) == 0 && len(b.Filter) == 0 && len(b.MustNot) == 0
}
