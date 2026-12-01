package proxy

import (
	"regexp"
	"strconv"
	"strings"
	"time"

	"example.com/kibana-victorialogs-adapter/internal/query"
)

func esqlDateComparison(field, typ, op string, value esqlTok) (string, error) {
	bound, ok := parseLogSortDate(value.val)
	if value.kind != "str" || !ok {
		return "", esqlUnsupported("where", "ES|QL date comparisons require an ISO date or timestamp")
	}
	if field == "@timestamp" {
		timestamp := bound.Format("2006-01-02T15:04:05.000000000Z")
		switch op {
		case ">", ">=", "<", "<=":
			return "_time:" + op + timestamp, nil
		case "==":
			return "_time:[" + timestamp + "," + timestamp + "]", nil
		case "!=":
			return "NOT _time:[" + timestamp + "," + timestamp + "]", nil
		}
	}
	boundText := bound.Format(time.RFC3339Nano)
	var conditions []query.RangeCondition
	switch op {
	case "==", "!=":
		conditions = []query.RangeCondition{{Op: "gte", Value: boundText}, {Op: "lte", Value: boundText}}
	case ">":
		conditions = []query.RangeCondition{{Op: "gt", Value: boundText}}
	case ">=":
		conditions = []query.RangeCondition{{Op: "gte", Value: boundText}}
	case "<":
		conditions = []query.RangeCondition{{Op: "lt", Value: boundText}}
	case "<=":
		conditions = []query.RangeCondition{{Op: "lte", Value: boundText}}
	default:
		return "", esqlUnsupported("where", "ES|QL WHERE unsupported date operator "+op)
	}
	handler := query.RangeHandler{FieldTypes: map[string]string{field: typ}}
	filter, err := handler.Translate(&query.RangeNode{Field: field, Conditions: conditions})
	if err != nil {
		return "", err
	}
	if op == "!=" {
		filter = "NOT (" + filter + ")"
	}
	return combineESQL(field+":*", filter), nil
}

type esqlDateBucket struct {
	alias, source, step, fieldType string
}

var esqlDateTrunc = regexp.MustCompile(`(?i)^\s*([\w@.]+)\s*=\s*DATE_TRUNC\s*\(\s*([0-9]+)\s+([a-z]+)\s*,\s*([\w@.]+)\s*\)\s*$`)

func parseESQLDateBucket(expr string, types map[string]string) (*esqlDateBucket, error) {
	match := esqlDateTrunc.FindStringSubmatch(expr)
	if match == nil {
		return nil, nil
	}
	alias, n, unit, field := match[1], match[2], strings.ToLower(match[3]), match[4]
	units := map[string]string{
		"nanosecond": "ns", "microsecond": "us", "millisecond": "ms",
		"second": "s", "minute": "m", "hour": "h", "day": "d",
	}
	suffix, ok := units[strings.TrimSuffix(unit, "s")]
	count, err := strconv.ParseUint(n, 10, 32)
	if err != nil || count == 0 || !ok || !bareESQLStatsName(alias) || !bareESQLStatsName(field) {
		return nil, esqlUnsupported("eval", "ES|QL DATE_TRUNC requires a positive fixed duration and field names")
	}
	typ := types[field]
	if typ != "date" && typ != "date_nanos" {
		return nil, esqlUnsupported("eval", "ES|QL DATE_TRUNC expects a date field")
	}
	return &esqlDateBucket{alias: alias, source: esFieldToVL(field), step: n + suffix, fieldType: typ}, nil
}
