package query

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// supportedPipelineKinds are pipeline aggs the formatter computes in-proxy from
// sibling bucket values. The planner carries them through without a draft.
var supportedPipelineKinds = map[string]bool{
	"derivative": true, "cumulative_sum": true, "moving_avg": true,
	"serial_diff": true, "bucket_sort": true, "avg_bucket": true,
	"sum_bucket": true, "min_bucket": true, "max_bucket": true,
	"stats_bucket": true, "extended_stats_bucket": true, "percentiles_bucket": true,
}

// unsupportedPipelineKinds need a script engine the proxy does not have.
var unsupportedPipelineKinds = map[string]bool{
	"bucket_script": true, "bucket_selector": true, "moving_fn": true,
	"bucket_correlation": true, "bucket_count_ks_test": true,
}

func pipelineUnsupportedReason(kind string) string {
	return "no script engine in the proxy"
}

// multiBucketKinds are aggs that group by a derived token (multi-field, cursor,
// auto interval) rather than a single field.
var multiBucketKinds = map[string]bool{
	"multi_terms": true, "composite": true, "auto_date_histogram": true, "global": true,
}

func isMultiBucket(kind string) bool { return multiBucketKinds[kind] }

// walkMulti plans the multi-field / cursor / global bucket kinds.
func (p *aggPlanner) walkMulti(s AggSpec, path []string) (AggSpec, error) {
	switch s.Kind {
	case "global":
		return p.walkGlobal(s, path)
	case "multi_terms":
		return p.walkMultiTerms(s, path)
	case "composite":
		return p.walkComposite(s, path)
	case "auto_date_histogram":
		return p.walkAutoDateHistogram(s, path)
	}
	return s, unsupportedAggKind(s.Kind)
}

// walkMultiTerms groups by several fields at once: the group token is the
// comma-joined fields, sorted by count like terms.
func (p *aggPlanner) walkMultiTerms(s AggSpec, path []string) (AggSpec, error) {
	fields := multiTermsFields(s)
	columns := make([]string, len(fields))
	for i, field := range fields {
		columns[i] = FormatField(keywordAliases(p.opts.KeywordAliases).source(field))
	}
	token := p.groupPart(strings.Join(fields, ", "), columns...)
	s.GroupFields = p.opts.KeywordAliases
	s.GroupPart = token
	nodePath := append(path, token)
	d := p.draft(nodePath)
	d.extraFilter = joinAggFilters(p.condChain...)
	if len(nodePath) == 1 && s.Size > 0 {
		d.sortLimit = s.Size
		d.sortDir = "desc"
	}
	return s, p.walkSubAggs(&s, nodePath)
}

func multiTermsFields(s AggSpec) []string {
	terms, _ := s.Raw["terms"].([]any)
	fields := make([]string, 0, len(terms))
	for _, t := range terms {
		if tm, ok := t.(map[string]any); ok {
			if f, ok := tm["field"].(string); ok && f != "" {
				fields = append(fields, f)
			}
		}
	}
	return fields
}

func (p *aggPlanner) walkComposite(s AggSpec, path []string) (AggSpec, error) {
	sources := compositeSources(s)
	if len(sources) == 0 {
		return s, unsupportedAggKind(s.Kind)
	}
	fields := make([]string, len(sources))
	columns := make([]string, len(sources))
	s.GroupFields = p.opts.KeywordAliases
	s.CompositeTypes = make(map[string]string, len(sources))
	for i, src := range sources {
		fields[i] = src.field
		physicalField := keywordAliases(p.opts.KeywordAliases).source(src.field)
		sources[i].field = physicalField
		s.CompositeTypes[src.field] = p.opts.FieldTypes[src.field]
		if len(s.SubAggs) == 0 {
			// Quoted fields keep this raw grouping separate from a multi_terms
			// or a composite with child metrics over the same fields.
			fields[i] = strconv.Quote(src.field)
			columns[i] = strconv.Quote(physicalField)
		} else {
			columns[i] = FormatField(physicalField)
		}
	}
	token := p.groupPart(strings.Join(fields, ", "), columns...)
	s.GroupPart = token
	nodePath := append(append([]string{}, path...), token)
	d := p.draft(nodePath)
	if len(s.SubAggs) == 0 {
		// A raw tuple groups documents with identical values. The formatter
		// expands each tuple into unique array combinations and applies the
		// cursor to the resulting keys, which differ from the raw values.
		d.extraFilter = joinAggFilters(p.condChain...)
		return s, nil
	}
	if after := compositeAfterFilter(sources, compositeAfterValues(s)); after != "" {
		if chain := joinAggFilters(p.condChain...); chain != "" {
			d.extraFilter = joinAggFilters(chain, after)
		} else {
			d.extraFilter = after
		}
	} else {
		d.extraFilter = joinAggFilters(p.condChain...)
	}
	if s.Size > 0 {
		d.sortLimit = s.Size
	}
	d.sortBy = strings.Join(backendGroupColumns([]string{token}, p.groupColumns), ", ")
	return s, p.walkSubAggs(&s, nodePath)
}

type compositeSource struct {
	name  string
	field string
}

func compositeSources(s AggSpec) []compositeSource {
	raw, _ := s.Raw["sources"].([]any)
	out := make([]compositeSource, 0, len(raw))
	for _, src := range raw {
		sm, _ := src.(map[string]any)
		for name, body := range sm {
			bm, _ := body.(map[string]any)
			terms, _ := bm["terms"].(map[string]any)
			if f, ok := terms["field"].(string); ok {
				out = append(out, compositeSource{name: name, field: f})
			}
		}
	}
	return out
}

func compositeAfterValues(s AggSpec) map[string]string {
	after, _ := s.Raw["after"].(map[string]any)
	out := make(map[string]string, len(after))
	for k, v := range after {
		out[k] = fmt.Sprint(v)
	}
	return out
}

// compositeAfterFilter builds the lexicographic after-cursor: for sources
// [a, b] with cursor (a="x", b="y") → a:>"x" OR (a:="x" AND b:>"y").
func compositeAfterFilter(sources []compositeSource, after map[string]string) string {
	if len(after) == 0 {
		return ""
	}
	var clauses []string
	var prefix []string
	for _, src := range sources {
		val, ok := after[src.name]
		if !ok {
			continue
		}
		field := FormatField(src.field)
		gt := field + fmt.Sprintf(":>%q", val)
		// The leading clause is bare; each later clause ties back via the
		// equalities accumulated so far, parenthesized to bind its ANDs.
		cond := gt
		if len(prefix) > 0 {
			cond = "(" + strings.Join(prefix, " AND ") + " AND " + gt + ")"
		}
		clauses = append(clauses, cond)
		prefix = append(prefix, field+fmt.Sprintf(":=%q", val))
	}
	return strings.Join(clauses, " OR ")
}

// walkAutoDateHistogram picks a fixed interval from the request window so the
// bucket count stays near the requested target, then plans like date_histogram.
func (p *aggPlanner) walkAutoDateHistogram(s AggSpec, path []string) (AggSpec, error) {
	interval := autoInterval(p.opts.Start, p.opts.End, s.Size)
	s.Interval = interval
	s.GroupPart = "_time:" + interval
	nodePath := append(path, s.GroupPart)
	d := p.draft(nodePath)
	d.extraFilter = joinAggFilters(p.condChain...)
	return s, p.walkSubAggs(&s, nodePath)
}

// autoDateLadder is the snap ladder (coarsest→finest) used to select an interval.
var autoDateLadder = []time.Duration{
	time.Second, 5 * time.Second, 10 * time.Second, 30 * time.Second,
	time.Minute, 5 * time.Minute, 10 * time.Minute, 30 * time.Minute,
	time.Hour, 3 * time.Hour, 12 * time.Hour, 24 * time.Hour,
	7 * 24 * time.Hour, 30 * 24 * time.Hour,
}

// autoInterval returns the largest ladder step that keeps the window's bucket
// count at or below buckets (default 10), as a VL interval token.
func autoInterval(start, end time.Time, buckets int) string {
	if buckets <= 0 {
		buckets = 10
	}
	span := end.Sub(start)
	if span <= 0 {
		return defaultHistogramInterval
	}
	step := autoDateLadder[0]
	for _, d := range autoDateLadder {
		if int64(span/d) <= int64(buckets) {
			step = d
			break
		}
		step = d
	}
	return vlInterval(step)
}

// vlInterval renders a duration as a VL _time bucket interval token.
func vlInterval(d time.Duration) string {
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d/time.Second))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d/time.Minute))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh", int(d/time.Hour))
	case d < 7*24*time.Hour:
		return fmt.Sprintf("%dd", int(d/(24*time.Hour)))
	}
	return fmt.Sprintf("%dd", int(d/(24*time.Hour)))
}

// walkGlobal plans a "global" agg: it aggregates over every document, ignoring
// the query and any ancestor conditions. Sub-aggs inherit that scope.
func (p *aggPlanner) walkGlobal(s AggSpec, path []string) (AggSpec, error) {
	previousScope, previousChain := p.globalScope, p.condChain
	p.globalScope, p.condChain = "$global", nil
	s.GroupPart = p.draft(path).disc
	err := p.walkSubAggs(&s, path)
	p.globalScope, p.condChain = previousScope, previousChain
	return s, err
}

// Separate the Kibana bucket path from the VictoriaLogs group columns.
func (p *aggPlanner) groupPart(part string, columns ...string) string {
	p.groupColumns[part] = columns
	return part
}

func backendGroupColumns(parts []string, groupColumns map[string][]string) []string {
	var columns []string
	seen := make(map[string]bool)
	for _, part := range parts {
		group := groupColumns[part]
		if len(group) == 0 {
			group = []string{part}
		}
		for _, field := range group {
			if name := strings.Trim(field, "\""); !seen[name] {
				seen[name] = true
				columns = append(columns, field)
			}
		}
	}
	return columns
}
