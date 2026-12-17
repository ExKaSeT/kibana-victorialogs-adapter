package query

import (
	"errors"
	"fmt"
	"strings"
)

type BoolHandler struct {
	registry *Registry
	plan     filterPlan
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

	if len(conj)+len(n.Should)+len(n.MustNot) == 0 {
		return matchAllLogsQL, nil
	}
	minimum := n.MinimumShouldMatch
	if len(conj) == 0 {
		if len(n.Should) > 0 {
			minimum = max(1, minimum)
		} else {
			// Elasticsearch rebuilds a pure-negative query around match_all
			// unless the caller disables the adjustment.
			if n.DisablePureNegative {
				return "", ErrMatchNone
			}
			minimum = 0
		}
	}
	if minimum > len(n.Should) {
		return "", ErrMatchNone
	}
	var parts []andClause

	for _, child := range conj {
		translated, err := h.registry.Translate(child)
		if err != nil {
			return "", err
		}
		if translated != matchAllLogsQL {
			parts = append(parts, andClause{translated, h.plan.priority(child, false)})
		}
	}

	if minimum > 0 {
		shouldExpr, err := h.translateShould(n.Should, minimum)
		if err != nil {
			return "", err
		}
		if shouldExpr != "" {
			if minimum == 1 && (len(parts) > 0 || len(n.MustNot) > 0) {
				shouldExpr = "(" + shouldExpr + ")"
			}
			parts = append(parts, andClause{shouldExpr, fixedOrder})
		}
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
		if translated == matchAllLogsQL {
			return "", ErrMatchNone
		}
		parts = append(parts, andClause{"NOT " + groupBoolExpression(translated, true), h.plan.priority(child, true)})
	}

	if len(parts) == 0 {
		return matchAllLogsQL, nil
	}
	return joinBoolAnd(orderedFilters(parts)), nil
}

func (h *BoolHandler) translateShould(nodes []ASTNode, minimum int) (string, error) {
	out := make([]string, 0, len(nodes))
	for _, child := range nodes {
		translated, err := h.registry.Translate(child)
		// A should clause that matches nothing is simply dropped — it cannot
		// contribute to the disjunction.
		if errors.Is(err, ErrMatchNone) {
			continue
		}
		if err != nil {
			return "", err
		}
		if translated == matchAllLogsQL {
			minimum--
		} else {
			out = append(out, translated)
		}
	}
	if minimum > len(out) {
		return "", ErrMatchNone
	}
	return shouldMatchExpression(out, max(minimum, 0))
}

func joinBoolAnd(parts []string) string {
	if len(parts) == 1 {
		return parts[0]
	}
	for i, part := range parts {
		parts[i] = groupBoolExpression(part, false)
	}
	return strings.Join(parts, " AND ")
}

// Group binary operators at the current expression level. Operators inside
// quoted terms and existing groups do not affect the parent query.
func groupBoolExpression(expr string, includeAnd bool) string {
	depth := 0
	var quote byte
	for i := 0; i < len(expr); i++ {
		c := expr[i]
		if quote != 0 {
			switch {
			case c == '\\' && quote != '`':
				i++
			case c == quote:
				quote = 0
			}
			continue
		}
		switch c {
		case '"', '\'', '`':
			quote = c
		case '(':
			depth++
		case ')':
			depth--
		case ' ':
			if depth != 0 || i == 0 || i == len(expr)-1 {
				continue
			}
			if includeAnd || len(expr)-i >= 4 && strings.EqualFold(expr[i:i+4], " OR ") {
				return "(" + expr + ")"
			}
		}
	}
	return expr
}
