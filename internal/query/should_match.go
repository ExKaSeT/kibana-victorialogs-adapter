package query

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

var shouldMatchSpace = regexp.MustCompile(`\s*<\s*`)

func parseMinimumShouldMatch(raw json.RawMessage, optional int) (int, error) {
	var spec string
	if json.Unmarshal(raw, &spec) != nil {
		spec = string(raw)
	}
	minimum, err := minimumShouldMatch(spec, optional)
	if err != nil {
		return 0, &FieldValueError{Type: "illegal_argument_exception", Reason: fmt.Sprintf("invalid minimum_should_match %q", spec)}
	}
	return minimum, nil
}

func minimumShouldMatch(spec string, optional int) (int, error) {
	if !strings.Contains(spec, "<") {
		return simpleShouldMatch(strings.TrimSpace(spec), optional)
	}
	minimum := optional
	for _, item := range strings.Fields(shouldMatchSpace.ReplaceAllString(spec, "<")) {
		upper, rule, ok := strings.Cut(item, "<")
		bound, err := strconv.ParseInt(upper, 10, 32)
		if !ok || err != nil {
			return 0, fmt.Errorf("invalid conditional should threshold")
		}
		if optional <= int(bound) {
			break
		}
		minimum, err = simpleShouldMatch(rule, optional)
		if err != nil {
			return 0, err
		}
	}
	return minimum, nil
}

func simpleShouldMatch(spec string, optional int) (int, error) {
	text, percent := strings.CutSuffix(spec, "%")
	count, err := strconv.ParseInt(text, 10, 32)
	if err != nil {
		return 0, err
	}
	negative := count < 0
	if percent {
		count = int64(optional) * count / 100
	}
	if negative {
		count += int64(optional)
	}
	return max(0, int(count)), nil
}

const maxShouldMatchBytes = 256 << 10

func shouldMatchExpression(parts []string, minimum int) (string, error) {
	switch minimum {
	case 0:
		return "", nil
	case 1:
		return strings.Join(parts, " OR "), nil
	case len(parts):
		return joinBoolAnd(parts), nil
	}

	// At least k true clauses is either an OR of matching k-subsets, or
	// an AND requiring a match in every (n-k+1)-subset. Use fewer groups.
	groupSize := minimum
	inner, outer := " AND ", " OR "
	if minimum < len(parts)-minimum+1 {
		groupSize = len(parts) - minimum + 1
		inner, outer = outer, inner
	}
	return renderShouldMatchGroups(parts, groupSize, inner, outer)
}

func renderShouldMatchGroups(parts []string, groupSize int, inner, outer string) (string, error) {
	indexes := make([]int, groupSize)
	for i := range indexes {
		indexes[i] = i
	}
	operands := make([]string, len(parts))
	for i, part := range parts {
		operands[i] = groupBoolExpression(part, inner == " OR ")
	}
	var expr strings.Builder
	for {
		if expr.Len() > 0 {
			expr.WriteString(outer)
		}
		expr.WriteByte('(')
		for i, index := range indexes {
			if i > 0 {
				expr.WriteString(inner)
			}
			if expr.Len()+len(operands[index])+1 > maxShouldMatchBytes {
				return "", &UnsupportedFeatureError{Kind: KindQuery, Feature: "minimum_should_match", Reason: "translated threshold exceeds 256 KiB"}
			}
			expr.WriteString(operands[index])
		}
		expr.WriteByte(')')
		if !advanceShouldMatchGroup(indexes, len(parts)) {
			return expr.String(), nil
		}
	}
}

func advanceShouldMatchGroup(indexes []int, size int) bool {
	i := len(indexes) - 1
	for i >= 0 && indexes[i] == size-len(indexes)+i {
		i--
	}
	if i < 0 {
		return false
	}
	indexes[i]++
	for j := i + 1; j < len(indexes); j++ {
		indexes[j] = indexes[j-1] + 1
	}
	return true
}
