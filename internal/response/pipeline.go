package response

import (
	"fmt"
	"math"
)

// PipeSpec describes one in-proxy pipeline aggregation.
type PipeSpec struct {
	Kind        string
	Name        string
	BucketsPath string
	Window      int
	Lag         int
	Unit        string
}

var reductionPipelines = map[string]bool{
	"avg_bucket": true, "sum_bucket": true, "min_bucket": true, "max_bucket": true,
	"stats_bucket": true, "extended_stats_bucket": true, "percentiles_bucket": true,
}

// applyPipelineSeries computes per-position pipeline values over a series.
// Positions with no defined value (e.g. the first derivative) are 0.
func (f *aggFormatter) applyPipelineSeries(spec PipeSpec, series []float64) []float64 {
	out := make([]float64, len(series))
	for i := range series {
		if f.stopped() {
			return nil
		}
		out[i] = f.windowedAt(spec, series, i)
	}
	return out
}

func (f *aggFormatter) windowedAt(spec PipeSpec, series []float64, idx int) float64 {
	switch spec.Kind {
	case "derivative":
		if idx == 0 {
			return 0
		}
		return series[idx] - series[idx-1]
	case "serial_diff":
		lag := spec.Lag
		if lag < 1 {
			lag = 1
		}
		if idx < lag {
			return 0
		}
		return series[idx] - series[idx-lag]
	case "moving_avg":
		w := spec.Window
		if w < 1 {
			w = 5
		}
		start := idx + 1 - w
		if start < 0 {
			start = 0
		}
		return f.mean(series[start : idx+1])
	case "cumulative_sum":
		return f.sum(series[:idx+1])
	}
	return 0
}

// reducePipeline applies a cross-bucket reduction, returning a single value (or
// object for stats/percentiles variants).
func (f *aggFormatter) reducePipeline(spec PipeSpec, series []float64) any {
	if len(series) == 0 {
		return nil
	}
	switch spec.Kind {
	case "avg_bucket":
		return f.mean(series)
	case "sum_bucket":
		return f.sum(series)
	case "min_bucket":
		return f.minVal(series)
	case "max_bucket":
		return f.maxVal(series)
	case "stats_bucket", "extended_stats_bucket":
		return f.statsObject(spec.Kind, series)
	case "percentiles_bucket":
		return map[string]any{"values": map[string]any{}}
	}
	return nil
}

func (f *aggFormatter) statsObject(kind string, series []float64) map[string]any {
	out := map[string]any{
		"count": len(series),
		"min":   f.minVal(series),
		"max":   f.maxVal(series),
		"avg":   f.mean(series),
		"sum":   f.sum(series),
	}
	if kind == "extended_stats_bucket" {
		out["std_deviation"] = f.stdDev(series)
	}
	return out
}

// applyPipelineAggs walks the built aggregations tree and fills in pipeline aggs
// from their siblings' already-computed bucket values.
func (f *aggFormatter) applyPipelineAggs(out ESAggregations, specs []AggSpecInfo) {
	for _, spec := range specs {
		if f.stopped() {
			return
		}
		f.recursePipeline(out, spec)
	}
}

// recursePipeline processes one agg node: applies its pipeline children to its
// buckets, then descends into each bucket's child aggs.
func (f *aggFormatter) recursePipeline(parent map[string]any, spec AggSpecInfo) {
	if f.stopped() || len(spec.SubAggs) == 0 {
		return
	}
	buckets := f.pipelineBuckets(parent[spec.Name])
	if buckets != nil {
		f.applyPipelines(buckets, spec.SubAggs)
		for _, b := range buckets {
			if f.stopped() {
				return
			}
			for _, sub := range spec.SubAggs {
				f.recursePipeline(b, sub)
			}
		}
	}
}

// pipelineBuckets extracts a mutable view of a node's buckets (each a sibling
// map). Both ESAggBuckets and the map-based cond/composite shapes are handled;
// their bucket slices share storage, so writes flow back to the response.
func (f *aggFormatter) pipelineBuckets(node any) []map[string]any {
	switch t := node.(type) {
	case ESAggBuckets:
		out := make([]map[string]any, len(t.Buckets))
		for i := range t.Buckets {
			if f.stopped() {
				return nil
			}
			if t.Buckets[i].Aggs == nil {
				t.Buckets[i].Aggs = ESAggregations{}
			}
			out[i] = t.Buckets[i].Aggs
		}
		return out
	case map[string]any:
		if arr, ok := t["buckets"].([]any); ok {
			out := make([]map[string]any, 0, len(arr))
			for _, b := range arr {
				if f.stopped() {
					return nil
				}
				if m, ok := b.(map[string]any); ok {
					out = append(out, m)
				}
			}
			return out
		}
	}
	return nil
}

// applyPipelines evaluates every pipeline child against the sibling values in
// these buckets.
func (f *aggFormatter) applyPipelines(buckets []map[string]any, subAggs []AggSpecInfo) {
	for _, sub := range subAggs {
		if f.stopped() {
			return
		}
		if !isPipelineAggKind(sub.Kind) {
			continue
		}
		spec := pipeSpecFrom(sub)
		if sub.Kind == "bucket_sort" {
			// bucket_sort reorders/truncates its sibling buckets; the proxy
			// leaves the order and size as VL returned them (documented).
			continue
		}
		series := f.siblingSeriesMaps(buckets, spec.BucketsPath)
		if f.stopped() {
			return
		}
		if reductionPipelines[sub.Kind] {
			val := f.reducePipeline(spec, series)
			for _, b := range buckets {
				if f.stopped() {
					return
				}
				b[sub.Name] = map[string]any{"value": val}
			}
			continue
		}
		values := f.applyPipelineSeries(spec, series)
		for i, b := range buckets {
			if f.stopped() {
				return
			}
			b[sub.Name] = map[string]any{"value": values[i]}
		}
	}
}

func pipeSpecFrom(spec AggSpecInfo) PipeSpec {
	return PipeSpec{
		Kind:        spec.Kind,
		Name:        spec.Name,
		BucketsPath: pathString(spec, "buckets_path"),
		Window:      int(toFloat(spec.Raw["window"])),
		Lag:         int(toFloat(spec.Raw["lag"])),
	}
}

// siblingSeriesMaps reads the named sibling's value across each bucket map.
func (f *aggFormatter) siblingSeriesMaps(buckets []map[string]any, name string) []float64 {
	out := make([]float64, len(buckets))
	for i, b := range buckets {
		if f.stopped() {
			return nil
		}
		out[i] = bucketValueMap(b, name)
	}
	return out
}

// bucketValueMap reads a sibling agg's numeric value (supporting one-level
// "parent>child" paths) from a bucket's sibling map.
func bucketValueMap(aggs map[string]any, name string) float64 {
	if name == "" {
		return 0
	}
	for i := 0; i < len(name); i++ {
		if name[i] == '>' {
			if child, ok := aggs[name[:i]].(map[string]any); ok {
				return bucketValueMap(child, name[i+1:])
			}
			return 0
		}
	}
	return valueOf(aggs[name])
}

func valueOf(v any) float64 {
	switch t := v.(type) {
	case map[string]any:
		if val, ok := t["value"]; ok {
			return toFloat(val)
		}
	case float64:
		return t
	}
	return 0
}

func (f *aggFormatter) mean(s []float64) float64 {
	if len(s) == 0 {
		return 0
	}
	return f.sum(s) / float64(len(s))
}

func (f *aggFormatter) sum(s []float64) float64 {
	var t float64
	for i, v := range s {
		if i%aggContextBatch == aggContextBatch-1 && f.stoppedNow() {
			return 0
		}
		t += v
	}
	return t
}

func (f *aggFormatter) minVal(s []float64) float64 {
	if len(s) == 0 {
		return 0
	}
	m := s[0]
	for i, v := range s[1:] {
		if i%aggContextBatch == aggContextBatch-1 && f.stoppedNow() {
			return 0
		}
		if v < m {
			m = v
		}
	}
	return m
}

func (f *aggFormatter) maxVal(s []float64) float64 {
	if len(s) == 0 {
		return 0
	}
	m := s[0]
	for i, v := range s[1:] {
		if i%aggContextBatch == aggContextBatch-1 && f.stoppedNow() {
			return 0
		}
		if v > m {
			m = v
		}
	}
	return m
}

func (f *aggFormatter) stdDev(s []float64) float64 {
	if len(s) < 2 {
		return 0
	}
	m := f.mean(s)
	var ss float64
	for i, v := range s {
		if i%aggContextBatch == aggContextBatch-1 && f.stoppedNow() {
			return 0
		}
		ss += (v - m) * (v - m)
	}
	return math.Sqrt(ss / float64(len(s)))
}

// pathString reads a string field (or first value of an object field) from a
// pipeline agg's raw params.
func pathString(spec AggSpecInfo, key string) string {
	if spec.Raw == nil {
		return ""
	}
	switch v := spec.Raw[key].(type) {
	case string:
		return v
	case map[string]any:
		for _, val := range v {
			if s, ok := val.(string); ok {
				return s
			}
		}
	}
	return fmt.Sprint(spec.Raw[key])
}
