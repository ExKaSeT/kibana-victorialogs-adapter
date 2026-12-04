package proxy

import (
	"fmt"
	"net/http"
	"strconv"

	"example.com/kibana-victorialogs-adapter/internal/query"
	"example.com/kibana-victorialogs-adapter/internal/response"
)

// topLevelTopHits returns the top_hits spec when the request has exactly one
// top-level top_hits aggregation (no parent bucket, no sibling/sub aggs). Returns
// nil otherwise — nested or mixed top_hits is left to the planner, which rejects
// it with a typed unsupported_feature (per-bucket doc fetch is not yet built).
func topLevelTopHits(specs []query.AggSpec) *query.AggSpec {
	if len(specs) != 1 || specs[0].Kind != "top_hits" || len(specs[0].SubAggs) > 0 {
		return nil
	}
	return &specs[0]
}

// topHitsParams reads a top_hits agg's size and sort (field, direction) from its
// raw params. ES defaults: size 3, sort by score; the adapter defaults to the
// most-recent docs (_time desc) since VL scoring differs from ES relevance.
func topHitsParams(raw map[string]any) (int, string, string) {
	size := 3
	if s, ok := raw["size"].(float64); ok {
		size = int(s)
	}
	field, dir := "_time", "desc"
	if arr, ok := raw["sort"].([]any); ok && len(arr) > 0 {
		if m, ok := arr[0].(map[string]any); ok {
			for k, v := range m {
				field = esFieldToVL(k)
				switch vv := v.(type) {
				case string: // shorthand: {"@timestamp": "desc"}
					dir = vv
				case map[string]any: // {"@timestamp": {"order": "desc"}}
					if order, ok := vv["order"].(string); ok {
						dir = order
					}
				}
				break
			}
		}
	}
	return size, field, dir
}

func esFieldToVL(field string) string {
	if field == "@timestamp" {
		return "_time"
	}
	return field
}

// fetchTopHitsDocs fetches the top-N docs (sorted) matching baseFilter from VL.
func (p *Proxy) fetchTopHitsDocs(r *http.Request, baseFilter string, tr query.TimeRange, th *query.AggSpec, index string, aliases map[string]string) []response.ESHit {
	size, field, dir := topHitsParams(th.Raw)
	if source := aliases[field]; source != "" {
		field = strconv.Quote(source)
	}
	q := fmt.Sprintf("%s | sort by (%s %s) limit %d", baseFilter, field, dir, size)
	vlBody, err := p.vl.Query(r.Context(), q, tr.Start, tr.End, size)
	if err != nil {
		p.incBackendErrors(backendVL)
		return nil
	}
	defer vlBody.Close()
	hits, err := response.Format(vlBody, index)
	if err != nil || hits == nil {
		return nil
	}
	return hits.Hits.Hits
}

// executeTopHits runs a top-level top_hits aggregation: fetches the top N docs
// (sorted) from VictoriaLogs and returns them under aggregations.<name>.hits,
// matching the ES top_hits result shape.
func (p *Proxy) executeTopHits(r *http.Request, logsql string, tr query.TimeRange, th *query.AggSpec, index string, aliases map[string]string) searchOutcome {
	docs := p.fetchTopHitsDocs(r, logsql, tr, th, index, aliases)
	resp := emptySearchResponse()
	resp.Aggs = response.ESAggregations{th.Name: map[string]any{
		"hits": response.ESHits{
			Total:    response.ESTotal{Value: len(docs), Relation: "eq"},
			MaxScore: 1.0,
			Hits:     docs,
		},
	}}
	return searchOutcome{resp: resp, logsql: logsql, tr: tr, status: http.StatusOK}
}

// attachNestedTopHits fills a top_hits sub-aggregation nested under top-level
// terms buckets: for each bucket key, fetch the top-N matching docs and attach
// them under aggregations.<bucket>.buckets[].<top_hits>.hits.
func (p *Proxy) attachNestedTopHits(r *http.Request, aggs response.ESAggregations, specs []query.AggSpec, base string, tr query.TimeRange, index string, aliases map[string]string) {
	for si := range specs {
		spec := specs[si]
		// top_hits per bucket is supported under terms (point filter) and
		// histogram (numeric range). date_histogram needs calendar-interval time
		// math and is not handled (the formatter leaves the slot empty there).
		if spec.Kind != "terms" && spec.Kind != "histogram" {
			continue
		}
		var th *query.AggSpec
		for i := range spec.SubAggs {
			if spec.SubAggs[i].Kind == "top_hits" {
				th = &spec.SubAggs[i]
				break
			}
		}
		if th == nil {
			continue
		}
		bucketsNode, ok := aggs[spec.Name].(response.ESAggBuckets)
		if !ok {
			continue
		}
		for i := range bucketsNode.Buckets {
			b := &bucketsNode.Buckets[i]
			bf, ok := bucketTopHitsFilter(spec, *b)
			if !ok {
				continue
			}
			filter := query.ConjoinFilters(base, bf)
			docs := p.fetchTopHitsDocs(r, filter, tr, th, index, aliases)
			if b.Aggs == nil {
				b.Aggs = response.ESAggregations{}
			}
			b.Aggs[th.Name] = map[string]any{
				"hits": response.ESHits{
					Total:    response.ESTotal{Value: len(docs), Relation: "eq"},
					MaxScore: 1.0,
					Hits:     docs,
				},
			}
		}
	}
}

// vlQuote quotes a term value for LogsQL unless it is a bare number.
func vlQuote(s string) string {
	if s == "" {
		return `""`
	}
	if _, err := strconv.ParseFloat(s, 64); err == nil {
		return s
	}
	return "\"" + s + "\""
}

// bucketTopHitsFilter builds the LogsQL filter that selects a bucket's docs for a
// nested top_hits. terms → point filter; histogram → numeric half-open range.
// Other kinds (e.g. date_histogram) return false (slot left empty).
func bucketTopHitsFilter(spec query.AggSpec, b response.ESAggBucket) (string, bool) {
	switch spec.Kind {
	case "terms":
		if spec.SourceField != "" {
			return fmt.Sprintf("%q:=%q", spec.SourceField, fmt.Sprint(b.Key)), true
		}
		return fmt.Sprintf("%s:%s", spec.Field, vlQuote(fmt.Sprint(b.Key))), true
	case "histogram":
		start := toFloat64Any(b.Key)
		step, err := strconv.ParseFloat(spec.Interval, 64)
		if err != nil || step <= 0 {
			return "", false
		}
		return fmt.Sprintf("%s:>=%v AND %s:<%v", spec.BackendField(), start, spec.BackendField(), start+step), true
	}
	return "", false
}

// toFloat64Any coerces a numeric any (float64/int/int64) to float64.
func toFloat64Any(v any) float64 {
	switch n := v.(type) {
	case float64:
		return n
	case int:
		return float64(n)
	case int64:
		return float64(n)
	}
	return 0
}
