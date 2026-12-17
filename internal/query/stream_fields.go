package query

import (
	"encoding/json"
	"strconv"
	"strings"
)

type streamCondition struct {
	label  string
	values []string
	useIn  bool
	negate bool
}

func exactStreamScalar(value any) bool {
	switch value.(type) {
	case string, float64, bool:
		return true
	default:
		return false
	}
}

func exactStreamOptions(value any, key string) bool {
	if options, ok := value.(map[string]any); ok {
		for option := range options {
			switch option {
			case key, "boost", "_name":
			default:
				return false
			}
		}
		value = options[key]
	}
	return exactStreamScalar(value)
}

func exactStreamMatch(data json.RawMessage, field string) bool {
	var fields map[string]any
	return json.Unmarshal(data, &fields) == nil && len(fields) == 1 && exactStreamOptions(fields[field], "query")
}

// takeStreamConditions lifts matches only through required Boolean clauses.
// A match_all placeholder keeps the default should threshold intact.
func takeStreamConditions(node ASTNode, labels map[string]string, out *[]streamCondition) ASTNode {
	if condition, ok := exactStreamCondition(node, labels); ok {
		*out = append(*out, condition)
		return &MatchAllNode{}
	}
	n, ok := node.(*BoolNode)
	if !ok {
		return node
	}
	for i, child := range n.Must {
		n.Must[i] = takeStreamConditions(child, labels, out)
	}
	for i, child := range n.Filter {
		n.Filter[i] = takeStreamConditions(child, labels, out)
	}
	minimum := n.MinimumShouldMatch
	if len(n.Must)+len(n.Filter) == 0 && len(n.Should) > 0 {
		minimum = max(1, minimum)
	}
	if minimum == 1 {
		if condition, ok := streamDisjunction(n.Should, labels); ok {
			*out = append(*out, condition)
			n.Should = []ASTNode{&MatchAllNode{}}
		}
	}
	if n.DisablePureNegative && len(n.Must)+len(n.Filter)+len(n.Should) == 0 {
		return n
	}
	remaining := n.MustNot[:0]
	for _, child := range n.MustNot {
		condition, ok := exactStreamCondition(child, labels)
		if !ok || len(condition.values) < 2 {
			remaining = append(remaining, child)
			continue
		}
		// All operands are nonempty. Like NOT exact, not_in retains a
		// missing label. Never lift a negation through an optional branch.
		condition.negate = true
		*out = append(*out, condition)
	}
	n.MustNot = remaining
	return n
}

func exactStreamCondition(node ASTNode, labels map[string]string) (streamCondition, bool) {
	var field string
	var values []string
	var exact, useIn bool
	switch n := node.(type) {
	case *TermNode:
		field, values, exact = n.Field, []string{n.Value}, n.streamExact
	case *MatchNode:
		field, values, exact = n.Field, []string{n.Query}, n.streamExact
	case *MatchPhraseNode:
		field, values, exact = n.Field, []string{n.Query}, n.streamExact
	case *TermsNode:
		field, values, exact, useIn = n.Field, n.Values, n.streamExact, true
	case *BoolNode:
		return singleStreamBool(n, labels)
	}
	label := labels[field]
	if !exact || label == "" || len(values) == 0 {
		return streamCondition{}, false
	}
	for _, value := range values {
		if value == "" {
			return streamCondition{}, false
		}
	}
	return streamCondition{label: label, values: values, useIn: useIn}, true
}

func singleStreamBool(n *BoolNode, labels map[string]string) (streamCondition, bool) {
	if len(n.MustNot) == 0 {
		if len(n.Must)+len(n.Filter) == 0 && n.MinimumShouldMatch <= 1 {
			return streamDisjunction(n.Should, labels)
		}
		if len(n.Must)+len(n.Filter) == 1 && n.MinimumShouldMatch == 0 {
			if len(n.Must) == 1 {
				return exactStreamCondition(n.Must[0], labels)
			}
			return exactStreamCondition(n.Filter[0], labels)
		}
	}
	return streamCondition{}, false
}

func streamDisjunction(nodes []ASTNode, labels map[string]string) (streamCondition, bool) {
	if len(nodes) == 1 {
		return exactStreamCondition(nodes[0], labels)
	}
	result := streamCondition{useIn: true}
	for _, node := range nodes {
		condition, ok := exactStreamCondition(node, labels)
		if !ok || (result.label != "" && result.label != condition.label) {
			return streamCondition{}, false
		}
		result.label = condition.label
		result.values = append(result.values, condition.values...)
	}
	return result, result.label != ""
}

func renderStreamConditions(conditions []streamCondition) string {
	var parts []string
	for _, condition := range conditions {
		label := condition.label
		if !bareTerm.MatchString(label) {
			label = strconv.Quote(label)
		}
		var values []string
		for _, value := range condition.values {
			values = append(values, strconv.Quote(value))
		}
		if condition.negate {
			parts = append(parts, label+" not_in ("+strings.Join(values, ",")+")")
		} else if condition.useIn {
			parts = append(parts, label+" in ("+strings.Join(values, ",")+")")
		} else {
			parts = append(parts, label+"="+values[0])
		}
	}
	return strings.Join(parts, ",")
}

func prependStreamSelector(selector, filter string) string {
	if selector == "" {
		return filter
	}
	prefix := "{" + selector + "}"
	if filter == matchAllLogsQL {
		return prefix
	}
	return prefix + " AND " + groupBoolExpression(filter, false)
}

// SplitStreamSelector separates the initial generated selector before a
// pipeline needs to materialize fields for the remaining filter.
func SplitStreamSelector(filter string) (selector, remainder string) {
	if !strings.HasPrefix(filter, "{") {
		return "", filter
	}
	quoted := false
	for i := 1; i < len(filter); i++ {
		switch ch := filter[i]; {
		case quoted && ch == '\\':
			i++
		case ch == '"':
			quoted = !quoted
		case !quoted && ch == '}':
			rest := filter[i+1:]
			if rest == "" {
				return filter[1:i], matchAllLogsQL
			}
			if after, ok := strings.CutPrefix(rest, " AND "); ok {
				return filter[1:i], after
			}
			return "", filter
		}
	}
	return "", filter
}

// mergeStreamFilters retains selectors from required clauses at the head of
// the query. The original filter composition remains available to callers
// that do not use stream selectors.
func mergeStreamFilters(filters ...string) (string, bool) {
	var selectors, remaining []string
	for _, filter := range filters {
		selector, rest := SplitStreamSelector(filter)
		if selector != "" {
			selectors = append(selectors, selector)
		}
		if rest != "" && rest != matchAllLogsQL {
			remaining = append(remaining, rest)
		}
	}
	if len(selectors) == 0 {
		return "", false
	}
	filter := matchAllLogsQL
	if len(remaining) > 0 {
		filter = joinBoolAnd(remaining)
	}
	return prependStreamSelector(strings.Join(selectors, ","), filter), true
}

func joinAggFilters(filters ...string) string {
	if combined, ok := mergeStreamFilters(filters...); ok {
		return combined
	}
	return strings.Join(filters, " AND ")
}

// ConjoinFilters combines two required LogsQL filters while retaining any
// leading stream selectors in the initial filter.
func ConjoinFilters(left, right string) string {
	if combined, ok := mergeStreamFilters(left, right); ok {
		return combined
	}
	return "(" + left + ") AND (" + right + ")"
}
