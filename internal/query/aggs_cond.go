package query

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"sort"
	"strings"
	"time"
)

// condBucketKinds are bucket aggregations defined by a per-bucket filter rather
// than a field grouping. Each bucket becomes its own VL stats query (the
// documented fallback: VL has no count_if to fold the condition into one query).
var condBucketKinds = map[string]bool{
	"filter": true, "filters": true, "range": true, "date_range": true,
	"adjacency_matrix": true, "missing": true, "ip_range": true, "rare_terms": true,
}

func isCondBucket(kind string) bool { return condBucketKinds[kind] }

// condBucket is one conditional bucket: a display label and its LogsQL filter.
type condBucket struct {
	label string
	cond  string
}

// walkCond plans a conditional-bucket agg: one draft per bucket (keyed by the
// accumulated cond chain), then sub-aggs recursed with this bucket's cond
// pushed so descendants inherit the filter.
func (p *aggPlanner) walkCond(s AggSpec, path []string) (AggSpec, error) {
	if s.Kind == "rare_terms" {
		return p.walkRareTerms(s, path)
	}
	buckets, err := condBuckets(s, p.opts.Tr)
	if err != nil {
		return s, err
	}
	s.Conds = make([]string, 0, len(buckets))
	s.CondLabels = make([]string, 0, len(buckets))
	for _, b := range buckets {
		p.condChain = append(p.condChain, b.cond)
		d := p.draft(path)
		d.extraFilter = joinAggFilters(p.condChain...)
		s.Conds = append(s.Conds, d.disc)
		s.CondLabels = append(s.CondLabels, b.label)
		if err := p.walkSubAggs(&s, path); err != nil {
			return s, err
		}
		p.condChain = p.condChain[:len(p.condChain)-1]
	}
	return s, nil
}

// walkRareTerms plans rare_terms like terms but sorted ascending (least
// frequent first) — there is no per-bucket filter.
func (p *aggPlanner) walkRareTerms(s AggSpec, path []string) (AggSpec, error) {
	s.GroupPart = p.groupPart(s.Field, FormatField(s.BackendField()))
	nodePath := append(append([]string{}, path...), s.GroupPart)
	d := p.draft(nodePath)
	d.extraFilter = joinAggFilters(p.condChain...)
	d.sortDir = "asc"
	if s.Size > 0 {
		d.sortLimit = s.Size
	}
	return s, p.walkSubAggs(&s, nodePath)
}

// walkSubAggs recurses into an agg's children under the current cond chain.
func (p *aggPlanner) walkSubAggs(s *AggSpec, path []string) error {
	for i := range s.SubAggs {
		sub, err := p.walk(s.SubAggs[i], path)
		if err != nil {
			return err
		}
		s.SubAggs[i] = sub
	}
	return nil
}

func condBuckets(s AggSpec, tr *Translator) ([]condBucket, error) {
	switch s.Kind {
	case "filter":
		// The filter agg body is the clause itself: {"filter": <clause>}.
		c, err := translateClause(tr, s.Raw)
		if err != nil {
			return nil, err
		}
		return []condBucket{{cond: c}}, nil
	case "filters", "adjacency_matrix":
		return filtersBuckets(s, tr)
	case "missing":
		if s.SourceField != "" {
			return []condBucket{{cond: "NOT " + fieldExists(s.SourceField)}}, nil
		}
		return []condBucket{{cond: "-" + FormatField(s.Field) + ":*"}}, nil
	case "range":
		return rangeBuckets(s)
	case "date_range":
		return dateRangeBuckets(s)
	case "ip_range":
		return ipRangeBuckets(s)
	}
	return nil, unsupportedAggKind(s.Kind)
}

// filtersBuckets handles "filters" and "adjacency_matrix": a named map of
// clauses, emitted in label order for deterministic queries.
func filtersBuckets(s AggSpec, tr *Translator) ([]condBucket, error) {
	fm, _ := s.Raw["filters"].(map[string]any)
	labels := make([]string, 0, len(fm))
	for l := range fm {
		labels = append(labels, l)
	}
	sort.Strings(labels)
	out := make([]condBucket, 0, len(labels))
	for _, label := range labels {
		c, err := translateClause(tr, fm[label])
		if err != nil {
			return nil, err
		}
		out = append(out, condBucket{label: label, cond: c})
	}
	return out, nil
}

// translateClause wraps a bare ES query clause as {"query": <clause>} and
// translates it to LogsQL via the shared Translator.
func translateClause(tr *Translator, clause any) (string, error) {
	if tr == nil {
		return "", fmt.Errorf("conditional bucket needs a translator")
	}
	body, err := json.Marshal(map[string]any{"query": clause})
	if err != nil {
		return "", err
	}
	logsql, err := tr.Translate(body)
	if errors.Is(err, ErrMatchNone) {
		return "NOT *", nil
	}
	if err != nil {
		return "", err
	}
	if logsql == "" {
		return "*", nil
	}
	return logsql, nil
}

// rangeBuckets turns a numeric "range" agg into per-range conds. ES "from" is
// inclusive, "to" exclusive.
func rangeBuckets(s AggSpec) ([]condBucket, error) {
	ranges, _ := s.Raw["ranges"].([]any)
	out := make([]condBucket, 0, len(ranges))
	for i, r := range ranges {
		rm, _ := r.(map[string]any)
		var conds []string
		if from, ok := rm["from"]; ok {
			value := formatValue(from)
			if validateNumber("double", value) != nil {
				return nil, unsafeAggBound(s.Kind)
			}
			conds = append(conds, fmt.Sprintf("%s:>=%s", FormatField(s.BackendField()), value))
		}
		if to, ok := rm["to"]; ok {
			value := formatValue(to)
			if validateNumber("double", value) != nil {
				return nil, unsafeAggBound(s.Kind)
			}
			conds = append(conds, fmt.Sprintf("%s:<%s", FormatField(s.BackendField()), value))
		}
		out = append(out, condBucket{label: rangeLabel(rm, i), cond: strings.Join(conds, " AND ")})
	}
	return out, nil
}

// dateRangeBuckets turns a "date_range" agg into per-range _time filters. The
// ES field is ignored in favor of VL's _time; bounds are resolved before formatting.
func dateRangeBuckets(s AggSpec) ([]condBucket, error) {
	ranges, _ := s.Raw["ranges"].([]any)
	out := make([]condBucket, 0, len(ranges))
	for i, r := range ranges {
		rm, _ := r.(map[string]any)
		var conds []string
		if from, ok := rm["from"]; ok {
			bound, err := dateRangeBound(from, "gte", s)
			if err != nil {
				return nil, err
			}
			conds = append(conds, "_time:>="+bound)
		}
		if to, ok := rm["to"]; ok {
			bound, err := dateRangeBound(to, "lte", s)
			if err != nil {
				return nil, err
			}
			conds = append(conds, "_time:<="+bound)
		}
		out = append(out, condBucket{label: rangeLabel(rm, i), cond: strings.Join(conds, " AND ")})
	}
	return out, nil
}

func dateRangeBound(v any, op string, s AggSpec) (string, error) {
	format, _ := s.Raw["format"].(string)
	zone, _ := s.Raw["time_zone"].(string)
	loc, err := timestampLocation(zone)
	if err != nil {
		return "", unsafeAggBound(s.Kind)
	}
	bound, err := parseDateBound(formatValue(v), format, op, loc)
	if err != nil {
		return "", unsafeAggBound(s.Kind)
	}
	return bound.Format(time.RFC3339Nano), nil
}

func unsafeAggBound(kind string) error {
	return &UnsupportedFeatureError{Kind: KindAggregation, Feature: kind, Reason: "invalid or unsupported filter bound"}
}

// ipRangeBuckets turns an "ip_range" agg into per-range ipv4_range() filters,
// expanding any CIDR mask to its first/last address.
func ipRangeBuckets(s AggSpec) ([]condBucket, error) {
	ranges, _ := s.Raw["ranges"].([]any)
	out := make([]condBucket, 0, len(ranges))
	for i, r := range ranges {
		rm, _ := r.(map[string]any)
		from, to := ipRangeBounds(rm)
		if net.ParseIP(from).To4() == nil || net.ParseIP(to).To4() == nil {
			return nil, unsafeAggBound(s.Kind)
		}
		out = append(out, condBucket{label: rangeLabel(rm, i), cond: fmt.Sprintf("%s:ipv4_range(%q,%q)", FormatField(s.BackendField()), from, to)})
	}
	return out, nil
}

func ipRangeBounds(rm map[string]any) (string, string) {
	if cidr, ok := rm["mask"].(string); ok {
		if first, last, ok := cidrFirstLast(cidr); ok {
			return first, last
		}
	}
	from, to := fmt.Sprint(rm["from"]), fmt.Sprint(rm["to"])
	return from, to
}

// cidrFirstLast returns the network and broadcast addresses of a CIDR.
func cidrFirstLast(cidr string) (string, string, bool) {
	_, ipnet, err := net.ParseCIDR(cidr)
	if err != nil || ipnet == nil {
		return "", "", false
	}
	first := ipnet.IP
	last := make(net.IP, len(first))
	for i := range first {
		last[i] = first[i] | ^ipnet.Mask[i]
	}
	return first.String(), last.String(), true
}

// rangeLabel mirrors ES's generated range keys ("*-100.0", "100.0-200.0") or a
// caller-supplied "key", falling back to the bucket index.
func rangeLabel(rm map[string]any, i int) string {
	if k, ok := rm["key"].(string); ok && k != "" {
		return k
	}
	from := anyToFloat(rm["from"])
	to := anyToFloat(rm["to"])
	switch {
	case rm["from"] == nil && rm["to"] != nil:
		return fmt.Sprintf("*-%s", trimFloat(to))
	case rm["to"] == nil && rm["from"] != nil:
		return fmt.Sprintf("%s-*", trimFloat(from))
	case rm["from"] != nil && rm["to"] != nil:
		return fmt.Sprintf("%s-%s", trimFloat(from), trimFloat(to))
	}
	return fmt.Sprintf("range%d", i)
}

func anyToFloat(v any) float64 {
	if f, ok := v.(float64); ok {
		return f
	}
	return 0
}

// unsupportedAggKind wraps an unsupported aggregation kind in the typed error.
func unsupportedAggKind(kind string) error {
	return &UnsupportedFeatureError{
		Kind:    KindAggregation,
		Feature: kind,
		Reason:  aggUnsupportedReason(kind),
	}
}

// aggUnsupportedReasons holds one-line VL limitations for the aggs the proxy
// rejects rather than approximating.
var aggUnsupportedReasons = map[string]string{
	"top_hits":                  "no row-level fetch inside stats queries",
	"top_metrics":               "no any/first-value stats function in VictoriaLogs",
	"nested":                    "no nested-document support in VictoriaLogs",
	"reverse_nested":            "no nested-document support in VictoriaLogs",
	"children":                  "no parent/child document support in VictoriaLogs",
	"parent":                    "no parent/child document support in VictoriaLogs",
	"significant_terms":         "no significance scoring in VictoriaLogs",
	"significant_text":          "no significance scoring in VictoriaLogs",
	"geohash_grid":              "no geo aggregation support in VictoriaLogs",
	"geo_centroid":              "no geo aggregation support in VictoriaLogs",
	"geo_bounds":                "no geo aggregation support in VictoriaLogs",
	"matrix_stats":              "no multivariate statistics in VictoriaLogs",
	"string_stats":              "no string statistics in VictoriaLogs",
	"weighted_avg":              "no weighted average in VictoriaLogs",
	"median_absolute_deviation": "no MAD function in VictoriaLogs",
	"t_test":                    "no statistical test engine in the proxy",
	"rate":                      "no rate pipeline in the proxy",
	"sampler":                   "only top-level sampling for leaf field statistics is supported",
	"diversified_sampler":       "no sampling in VictoriaLogs",
	"random_sampler":            "no sampling in VictoriaLogs",
	"ip_prefix":                 "no prefix-based IP bucketing in VictoriaLogs",
	"time_series":               "no time-series type support in VictoriaLogs",
	"variable_width_histogram":  "no variable-width bucketing in VictoriaLogs",
	"boxplot":                   "no boxplot stats function in VictoriaLogs",
	"scripted_metric":           "no script engine in the proxy",
}

func aggUnsupportedReason(kind string) string {
	if r, ok := aggUnsupportedReasons[kind]; ok {
		return r
	}
	return "not implemented for the VictoriaLogs backend"
}
