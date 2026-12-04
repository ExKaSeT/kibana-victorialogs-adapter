package query

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

var rangeOpSymbols = map[string]string{
	"gte": ">=",
	"gt":  ">",
	"lte": "<=",
	"lt":  "<",
}

type RangeHandler struct {
	FieldTypes     map[string]string
	keywordAliases keywordAliases
}

func (h *RangeHandler) QueryType() string { return "range" }

func (h *RangeHandler) Translate(node ASTNode) (string, error) {
	n, ok := node.(*RangeNode)
	if !ok {
		return "", fmt.Errorf("expected RangeNode, got %T", node)
	}

	field, typ := h.keywordAliases.source(n.Field), h.FieldTypes[n.Field]
	if n.Field == timestampField {
		field, typ = "_time", "date"
	}
	if typ == "" && (n.Format != "" || n.TimeZone != "") {
		typ = "date"
	}
	loc := time.UTC
	if isDateFieldType(typ) {
		var err error
		loc, err = timestampLocation(n.TimeZone)
		if err != nil {
			return "", err
		}
	}
	if !bareTerm.MatchString(field) {
		field = strconv.Quote(field)
	}
	parts := make([]string, 0, len(n.Conditions))
	for _, c := range n.Conditions {
		op, ok := rangeOpSymbols[c.Op]
		if !ok {
			return "", fmt.Errorf("unsupported range operator: %s", c.Op)
		}
		value, err := translateRangeBound(c, typ, n.Format, loc, n.Field == timestampField)
		if err != nil {
			return "", err
		}
		parts = append(parts, field+":"+op+value)
	}

	expr := strings.Join(parts, " AND ")
	if n.Field == timestampField && len(parts) > 1 {
		expr = "(" + expr + ")"
	}
	return expr, nil
}

func translateRangeBound(c RangeCondition, typ, format string, loc *time.Location, nativeTimestamp bool) (string, error) {
	switch {
	case isDateFieldType(typ):
		bound, err := parseDateBound(c.Value, format, c.Op, loc)
		if err != nil {
			return "", err
		}
		if nativeTimestamp {
			return bound.Format(time.RFC3339Nano), nil
		}
		return strconv.Quote(bound.Format("2006-01-02T15:04:05.999999999")), nil
	case isNumericFieldType(typ):
		return c.Value, validateNumber(typ, c.Value)
	case typ != "", !bareTerm.MatchString(c.Value):
		return strconv.Quote(c.Value), nil
	default:
		return c.Value, nil
	}
}
