package query

import (
	"cmp"
	"slices"
)

type filterPlan struct {
	fieldTypes         map[string]string
	aliases            keywordAliases
	labels             map[string]string
	unknownMatchAsText bool
}

type andClause struct {
	expr string
	rank int
}

const (
	fixedOrder = iota
	exactFilter
	simpleFilter
	wordFilter
	textFilter
)

// Keep nested groups, unscoped query strings (which may contain pipes)
// and unknown expressions in place. Only sort contiguous runs of AND terms.
func orderedFilters(clauses []andClause) []string {
	start := 0
	for i := 0; i <= len(clauses); i++ {
		if i < len(clauses) && clauses[i].rank != fixedOrder {
			continue
		}
		if i-start > 1 {
			slices.SortStableFunc(clauses[start:i], func(a, b andClause) int {
				return cmp.Compare(a.rank, b.rank)
			})
		}
		start = i + 1
	}
	parts := make([]string, len(clauses))
	for i, clause := range clauses {
		parts[i] = clause.expr
	}
	return parts
}

func (p filterPlan) priority(node ASTNode, negative bool) int {
	switch n := node.(type) {
	case *ExistsNode:
		return simpleFilter
	case *RangeNode, *TermsNode:
	case *TermNode:
		if !n.exactComparison(p.aliases, p.labels) {
			return wordFilter
		}
	case *MatchNode:
		return p.matchPriority(n.Field, false, negative)
	case *MatchPhraseNode:
		return p.matchPriority(n.Field, true, negative)
	case *PrefixNode, *WildcardNode, *RegexpNode, *FuzzyNode, *MatchPhrasePrefixNode, *MatchBoolPrefixNode:
		return textFilter
	default:
		return fixedOrder
	}
	if negative {
		return simpleFilter
	}
	return exactFilter
}

func (p filterPlan) matchPriority(field string, phrase, negative bool) int {
	switch matchOperation(p.aliases.source(field), p.fieldTypes[field], phrase, p.unknownMatchAsText) {
	case nativeMatch:
		return wordFilter
	case regexpMatch:
		return textFilter
	default:
		if negative {
			return simpleFilter
		}
		return exactFilter
	}
}

func (p filterPlan) keyword(field string) bool {
	switch p.fieldTypes[field] {
	case "keyword", "constant_keyword", "wildcard":
		return true
	}
	return p.labels[field] != ""
}

// Only accept unambiguous keyword values. Numeric conversions, text analysis,
// unknown options, and empty values must pass through the original handler.
func (p filterPlan) exclusion(node ASTNode) (string, []string, bool) {
	var field string
	var values []string
	var exact bool
	switch n := node.(type) {
	case *TermNode:
		field, values, exact = n.Field, []string{n.Value}, n.streamExact && n.exactComparison(p.aliases, p.labels)
	case *MatchNode:
		field, values, exact = n.Field, []string{n.Query}, n.streamExact
	case *MatchPhraseNode:
		field, values, exact = n.Field, []string{n.Query}, n.streamExact
	case *TermsNode:
		field, values, exact = n.Field, n.Values, n.streamExact
	}
	return field, values, exact && p.keyword(field) && len(values) > 0 && !slices.Contains(values, "")
}

type exclusionKey struct {
	source, typ, label string
}

type exclusionGroup struct {
	terms *TermsNode
	seen  map[string]bool
	index int
}

// Each parsed bool owns its clauses. Merge only siblings, preserving first
// occurrence and keeping the threshold and polarity of all other groups.
func (p filterPlan) mergeExclusions(node ASTNode) {
	b, ok := node.(*BoolNode)
	if !ok {
		return
	}
	for _, list := range [][]ASTNode{b.Must, b.Filter, b.Should, b.MustNot} {
		for _, child := range list {
			p.mergeExclusions(child)
		}
	}
	if len(b.MustNot) == 0 {
		return
	}
	groups := make(map[exclusionKey]*exclusionGroup)
	out := b.MustNot[:0]
	for _, child := range b.MustNot {
		field, values, ok := p.exclusion(child)
		if !ok {
			if p.priority(child, true) == fixedOrder {
				clear(groups)
			}
			out = append(out, child)
			continue
		}
		key := exclusionKey{p.aliases.source(field), p.fieldTypes[field], p.labels[field]}
		group := groups[key]
		if group == nil {
			group = &exclusionGroup{
				terms: &TermsNode{Field: field, streamExact: true},
				seen:  make(map[string]bool),
				index: len(out),
			}
			groups[key] = group
			out = append(out, child)
		}
		for _, v := range values {
			if !group.seen[v] {
				group.seen[v] = true
				group.terms.Values = append(group.terms.Values, v)
			}
		}
		if len(group.terms.Values) > 1 || len(values) > 1 {
			out[group.index] = group.terms
		}
	}
	b.MustNot = out
}
