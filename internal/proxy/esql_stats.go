package proxy

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

type esqlStatMetric struct {
	Name     string
	Function string
	Field    string
}

// parseESQLStats parses an ES|QL STATS clause into VictoriaLogs stats metric
// columns and group-by fields. Supported functions: count (incl. count(*)),
// avg, sum, min, max. Groups are field names (@timestamp → _time).
func parseESQLStats(rest string) (metrics []esqlStatMetric, groups []string, err error) {
	metricsPart, byPart := rest, ""
	if i := strings.Index(strings.ToUpper(rest), " BY "); i >= 0 {
		metricsPart = strings.TrimSpace(rest[:i])
		byPart = strings.TrimSpace(rest[i+4:])
	}
	for _, g := range splitTopLevel(byPart, ',') {
		if g = strings.TrimSpace(g); g != "" {
			if !bareESQLStatsName(g) {
				return nil, nil, esqlUnsupported("stats", "ES|QL STATS BY expects field names")
			}
			groups = append(groups, esFieldToVL(g))
		}
	}
	for _, m := range splitTopLevel(metricsPart, ',') {
		if m = strings.TrimSpace(m); m == "" {
			continue
		}
		metric, err := parseESQLMetric(m)
		if err != nil {
			return nil, nil, err
		}
		metrics = append(metrics, metric)
	}
	if len(metrics) == 0 {
		return nil, nil, esqlUnsupported("stats", "ES|QL STATS needs at least one metric expression")
	}
	return metrics, groups, nil
}

// buildStatsQuery renders the VictoriaLogs stats pipeline for an ES|QL STATS.
func buildStatsQuery(base string, groups []string, metrics []esqlStatMetric) string {
	q := base + " | stats "
	if len(groups) > 0 {
		q += "by (" + strings.Join(groups, ", ") + ") "
	}
	cols := make([]string, len(metrics))
	for i, metric := range metrics {
		field := ""
		if metric.Field != "" {
			field = esqlStatsVLName(esFieldToVL(metric.Field))
		}
		cols[i] = fmt.Sprintf("%s(%s) as %s", metric.Function, field, esqlStatsVLName(metric.Name))
	}
	return q + strings.Join(cols, ", ")
}

func parseESQLMetric(expr string) (esqlStatMetric, error) {
	var metric esqlStatMetric
	alias, call, aliased := strings.Cut(expr, "=")
	if aliased {
		metric.Name = strings.TrimSpace(alias)
		if metric.Name == "" {
			return metric, esqlUnsupported("stats", "ES|QL STATS metric requires a name before '='")
		}
	} else {
		metric.Name, call = expr, expr
	}
	call = strings.TrimSpace(call)
	lp := strings.Index(call, "(")
	rp := strings.LastIndex(call, ")")
	if lp < 0 || rp != len(call)-1 || rp <= lp {
		return metric, esqlUnsupported("stats", "ES|QL STATS metric must be a function call: "+call)
	}
	metric.Function = strings.ToLower(strings.TrimSpace(call[:lp]))
	metric.Field = strings.TrimSpace(call[lp+1 : rp])
	switch metric.Function {
	case "count":
		if metric.Field == "*" {
			metric.Field = ""
		}
	case "avg", "sum", "min", "max":
		if metric.Field == "" || metric.Field == "*" {
			return metric, esqlUnsupported("stats", fmt.Sprintf("ES|QL %s requires a field argument", metric.Function))
		}
	default:
		return metric, esqlUnsupported("stats", "ES|QL STATS function "+metric.Function+" is not supported")
	}
	if metric.Field != "" && !bareESQLStatsName(metric.Field) {
		return metric, esqlUnsupported("stats", "ES|QL STATS expects a field argument: "+metric.Field)
	}
	return metric, nil
}

func bareESQLStatsName(name string) bool {
	if name == "" || !isIdentStart(name[0]) {
		return false
	}
	for i := 1; i < len(name); i++ {
		if !isIdentPart(name[i]) {
			return false
		}
	}
	return true
}

func esqlStatsVLName(name string) string {
	if bareESQLStatsName(name) {
		return name
	}
	return strconv.Quote(name)
}

// prepareESQLStatsRows converts VictoriaLogs aggregate strings to ES|QL values.
// Prefer declared source types, and infer numeric types for undeclared fields.
func prepareESQLStatsRows(rows []map[string]any, metrics []esqlStatMetric, fieldTypes map[string]string) map[string]string {
	types := make(map[string]string, len(metrics))
	for _, metric := range metrics {
		typ := esqlMetricType(metric, fieldTypes[metric.Field], rows)
		types[metric.Name] = typ
		for _, row := range rows {
			row[metric.Name] = esqlMetricValue(row[metric.Name], typ)
		}
	}
	return types
}

func esqlMetricType(metric esqlStatMetric, fieldType string, rows []map[string]any) string {
	switch metric.Function {
	case "count":
		return "long"
	case "avg":
		return "double"
	}
	switch fieldType {
	case "byte", "short", "integer":
		if metric.Function == "sum" {
			return "long"
		}
		return "integer"
	case "long", "unsigned_long":
		return fieldType
	case "half_float", "float", "double", "scaled_float":
		return "double"
	}
	// Field types may be absent on a VictoriaLogs index without a mapping.
	typ := "long"
	for _, row := range rows {
		value := row[metric.Name]
		if value == nil || value == "" {
			continue
		}
		text := fmt.Sprint(value)
		if _, err := strconv.ParseInt(text, 10, 64); err == nil {
			continue
		}
		if _, err := strconv.ParseFloat(text, 64); err == nil {
			typ = "double"
			continue
		}
		if metric.Function != "sum" {
			return "keyword"
		}
	}
	return typ
}

func esqlMetricValue(value any, typ string) any {
	if value == nil || typ == "keyword" {
		return value
	}
	text := fmt.Sprint(value)
	switch typ {
	case "integer", "long":
		if parsed, err := strconv.ParseInt(text, 10, 64); err == nil {
			return parsed
		}
	case "unsigned_long":
		if parsed, err := strconv.ParseUint(text, 10, 64); err == nil {
			return parsed
		}
	case "double":
		if parsed, err := strconv.ParseFloat(text, 64); err == nil && !math.IsNaN(parsed) && !math.IsInf(parsed, 0) {
			return parsed
		}
	}
	return nil
}

// splitTopLevel splits outside string literals and parentheses.
func splitTopLevel(s string, sep byte) []string {
	var out []string
	depth, start := 0, 0
	quoted := false
	for i := 0; i < len(s); i++ {
		if quoted {
			switch s[i] {
			case '\\':
				i++
			case '"':
				quoted = false
			}
			continue
		}
		switch s[i] {
		case '"':
			quoted = true
		case '(':
			depth++
		case ')':
			depth--
		case sep:
			if depth == 0 {
				out = append(out, s[start:i])
				start = i + 1
			}
		}
	}
	return append(out, s[start:])
}
