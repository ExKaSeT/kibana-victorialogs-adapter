package response

import (
	"cmp"
	"encoding/json"
	"fmt"
	"math/big"
	"slices"
	"strconv"
	"strings"
)

// This discriminator matches the separate unfiltered terms query in query.BuildAggPlan.
const termsUniverseDisc = "$terms-zero"

type termOrder struct {
	name       string
	descending bool
}

func (f *aggFormatter) selectTerms(results map[string][]AggRow, spec AggSpecInfo, groups map[string]*aggBucketGroup, order []string, out *ESAggBuckets) []string {
	minimum := int64(1)
	if value, ok := spec.Raw["min_doc_count"]; ok {
		minimum = int64(toInt(value))
	}
	if minimum == 0 {
		order = f.appendEmptyTerms(results, spec, groups, order)
	}
	if f.stoppedNow() {
		return nil
	}
	kept := order[:0]
	for _, key := range order {
		if f.stopped() {
			return nil
		}
		if groups[key].count >= minimum {
			kept = append(kept, key)
		}
	}
	clear(order[len(kept):])
	order = kept

	rules := termsOrders(spec.Raw["order"])
	metrics := termsOrderMetrics(spec.SubAggs)
	if f.stoppedNow() {
		return nil
	}
	slices.SortFunc(order, func(a, b string) int {
		return compareTermBuckets(groups[a], groups[b], rules, metrics)
	})
	if f.stoppedNow() {
		return nil
	}

	var other, errorBound int64
	if spec.Size > 0 && len(order) > spec.Size {
		for _, key := range order[spec.Size:] {
			if f.stopped() {
				return nil
			}
			other += groups[key].count
		}
		order = order[:spec.Size]
	}
	out.DocCountErrorUpperBound = &errorBound
	out.SumOtherDocCount = &other
	return order
}

func (f *aggFormatter) appendEmptyTerms(results map[string][]AggRow, spec AggSpecInfo, groups map[string]*aggBucketGroup, order []string) []string {
	rows := results[discKey([]string{spec.GroupPart}, termsUniverseDisc)]
	for _, row := range rows {
		if f.stopped() {
			return nil
		}
		value, exists := row.Fields[spec.Field]
		if !exists || value == nil || value == "" {
			continue
		}
		key := fmt.Sprint(value)
		if _, present := groups[key]; !present {
			groups[key] = newBucketGroup(spec, key, value)
			order = append(order, key)
		}
	}
	return order
}

func termsOrders(raw any) []termOrder {
	var rules []termOrder
	switch order := raw.(type) {
	case map[string]any:
		rules = appendTermOrders(rules, order)
	case []any:
		for _, entry := range order {
			if order, ok := entry.(map[string]any); ok {
				rules = appendTermOrders(rules, order)
			}
		}
	}
	if len(rules) == 0 {
		rules = append(rules, termOrder{name: "_count", descending: true})
	}
	return rules
}

func appendTermOrders(rules []termOrder, order map[string]any) []termOrder {
	keys := make([]string, 0, len(order))
	for name := range order {
		keys = append(keys, name)
	}
	slices.Sort(keys)
	for _, name := range keys {
		if direction, ok := order[name].(string); ok && (direction == "asc" || direction == "desc") {
			rules = append(rules, termOrder{name: name, descending: direction == "desc"})
		}
	}
	return rules
}

func termsOrderMetrics(specs []AggSpecInfo) map[string]string {
	metrics := make(map[string]string)
	for _, spec := range specs {
		if !metricAggKinds[spec.Kind] {
			continue
		}
		switch spec.Kind {
		case aggKindStats, aggKindExtended:
			metrics[spec.Name+".count"] = spec.Alias + "_c"
			for _, name := range []string{"min", "max", "sum", "avg"} {
				metrics[spec.Name+"."+name] = spec.Alias + "_" + name
			}
		default:
			metrics[spec.Name] = spec.Alias
		}
	}
	return metrics
}

func compareTermBuckets(left, right *aggBucketGroup, rules []termOrder, metrics map[string]string) int {
	for _, rule := range rules {
		var order int
		switch rule.name {
		case "_key":
			order = compareTermKeys(left, right)
		case "_count":
			order = cmp.Compare(left.count, right.count)
		default:
			alias, exists := metrics[rule.name]
			if !exists {
				continue
			}
			a, b := floatOrNil(left.first, alias), floatOrNil(right.first, alias)
			if a == nil || b == nil {
				if a == b {
					continue
				}
				if a == nil {
					return 1
				}
				return -1
			}
			order = cmp.Compare(toFloat(a), toFloat(b))
		}
		if order != 0 {
			if rule.descending {
				return -order
			}
			return order
		}
	}
	return compareTermKeys(left, right)
}

func compareTermKeys(left, right *aggBucketGroup) int {
	switch {
	case left.numberKey != nil && right.numberKey != nil:
		if order := left.numberKey.Cmp(right.numberKey); order != 0 {
			return order
		}
	case left.numberKey != nil:
		return -1
	case right.numberKey != nil:
		return 1
	}
	return strings.Compare(left.raw, right.raw)
}

func termKey(raw string, value any, fieldType string) (any, *big.Rat) {
	var number *big.Rat
	switch fieldType {
	case "byte", "short", "integer", "long":
		if n, err := strconv.ParseInt(raw, 10, 64); err == nil {
			number = new(big.Rat).SetInt64(n)
		}
	case "unsigned_long":
		if n, err := strconv.ParseUint(raw, 10, 64); err == nil {
			number = new(big.Rat).SetUint64(n)
		}
	case "half_float", "float", "double", "scaled_float":
		if n, err := strconv.ParseFloat(raw, 64); err == nil {
			number = new(big.Rat).SetFloat64(n)
		}
	}
	if number != nil && json.Valid([]byte(raw)) {
		// Keep large integers exact in both the comparison and the wire key.
		return json.Number(raw), number
	}
	return value, nil
}
