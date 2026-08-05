package proxy

import (
	"fmt"
	"strings"
)

// parseESQLStats parses an ES|QL STATS clause into VictoriaLogs stats metric
// columns and group-by fields. Supported functions: count (incl. count(*)),
// avg, sum, min, max. Groups are field names (@timestamp → _time).
func parseESQLStats(rest string) (cols, groups []string, err error) {
	metricsPart, byPart := rest, ""
	if i := strings.Index(strings.ToUpper(rest), " BY "); i >= 0 {
		metricsPart = strings.TrimSpace(rest[:i])
		byPart = strings.TrimSpace(rest[i+4:])
	}
	for _, g := range splitTopLevel(byPart, ',') {
		if g = strings.TrimSpace(g); g != "" {
			groups = append(groups, esFieldToVL(g))
		}
	}
	for _, m := range splitTopLevel(metricsPart, ',') {
		if m = strings.TrimSpace(m); m == "" {
			continue
		}
		col, err := esqlMetricColumn(m)
		if err != nil {
			return nil, nil, err
		}
		cols = append(cols, col)
	}
	if len(cols) == 0 {
		return nil, nil, esqlUnsupported("stats", "ES|QL STATS needs at least one metric expression")
	}
	return cols, groups, nil
}

// buildStatsQuery renders the VictoriaLogs stats pipeline for an ES|QL STATS.
func buildStatsQuery(base string, groups, cols []string) string {
	q := base + " | stats "
	if len(groups) > 0 {
		q += "by (" + strings.Join(groups, ", ") + ") "
	}
	return q + strings.Join(cols, ", ")
}

// esqlMetricColumn turns "alias = func(arg)" into a VL stats "func(arg) as alias".
func esqlMetricColumn(expr string) (string, error) {
	eq := strings.Index(expr, "=")
	if eq < 0 {
		return "", esqlUnsupported("stats", "ES|QL STATS metric must be 'alias = func(arg)': "+expr)
	}
	alias := strings.TrimSpace(expr[:eq])
	call := strings.TrimSpace(expr[eq+1:])
	lp := strings.Index(call, "(")
	rp := strings.LastIndex(call, ")")
	if lp < 0 || rp < 0 || rp <= lp {
		return "", esqlUnsupported("stats", "ES|QL STATS metric must be a function call: "+call)
	}
	fn := strings.ToLower(strings.TrimSpace(call[:lp]))
	arg := strings.TrimSpace(call[lp+1 : rp])
	switch fn {
	case "count":
		if arg == "" || arg == "*" {
			return fmt.Sprintf("count() as %s", alias), nil
		}
		return fmt.Sprintf("count(%s) as %s", arg, alias), nil
	case "avg", "sum", "min", "max":
		if arg == "" || arg == "*" {
			return "", esqlUnsupported("stats", fmt.Sprintf("ES|QL %s requires a field argument", fn))
		}
		return fmt.Sprintf("%s(%s) as %s", fn, arg, alias), nil
	default:
		return "", esqlUnsupported("stats", "ES|QL STATS function "+fn+" is not supported")
	}
}

// splitTopLevel splits on sep at parenthesis depth 0.
func splitTopLevel(s string, sep byte) []string {
	var out []string
	depth, start := 0, 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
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
