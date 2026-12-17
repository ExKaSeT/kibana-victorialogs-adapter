package response

import (
	"encoding/json"
	"strings"
	"testing"
)

func rows(t *testing.T, ndjson string) []AggRow {
	t.Helper()
	out, err := ParseAggRows(strings.NewReader(ndjson))
	if err != nil {
		t.Fatalf("ParseAggRows: %v", err)
	}
	return out
}

func marshalAggs(t *testing.T, aggs ESAggregations) map[string]any {
	t.Helper()
	data, err := json.Marshal(aggs)
	if err != nil {
		t.Fatalf("marshal aggs: %v", err)
	}
	var out map[string]any
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatalf("unmarshal aggs: %v", err)
	}
	return out
}

func TestFormatAggsMulti_Terms(t *testing.T) {
	results := map[string][]AggRow{
		"log_type": rows(t, `{"count":"25380","log_type":"istio"}`+"\n"+`{"count":"100","log_type":"application"}`+"\n"),
	}
	specs := []AggSpecInfo{{Name: "byType", Kind: "terms", Field: "log_type", GroupPart: "log_type", Size: 10}}

	aggs, err := FormatAggsMulti(t.Context(), results, specs)
	if err != nil {
		t.Fatalf("FormatAggsMulti: %v", err)
	}
	out := marshalAggs(t, aggs)
	buckets := out["byType"].(map[string]any)["buckets"].([]any)
	if len(buckets) != 2 {
		t.Fatalf("buckets = %+v, want 2", buckets)
	}
	first := buckets[0].(map[string]any)
	if first["key"] != "istio" || first["doc_count"] != float64(25380) {
		t.Errorf("first bucket = %+v, want istio/25380 (count desc)", first)
	}
}

func TestFormatAggsMulti_FieldStatsSampler(t *testing.T) {
	scope := "$sampler:sample"
	field := "sage_env.keyword"
	results := map[string][]AggRow{
		"|" + scope: {{Count: 4, Fields: map[string]any{"__m0": "3"}}},
		field + "|" + scope: {
			{Count: 2, Fields: map[string]any{field: "perf-2-env"}},
			{Count: 1, Fields: map[string]any{field: "perf-regress-2-env"}},
			{Count: 1, Fields: map[string]any{field: ""}},
		},
	}
	aggs, err := FormatAggsMulti(t.Context(), results, []AggSpecInfo{{
		Name: "sample", Kind: "sampler", GroupPart: scope,
		SubAggs: []AggSpecInfo{
			{Name: "sample_count", Kind: "value_count", Field: field, Alias: "__m0"},
			{Name: "top_values", Kind: "terms", Field: field, GroupPart: field, Size: 10},
		},
	}})
	if err != nil {
		t.Fatal(err)
	}
	sample, ok := aggs["sample"].(map[string]any)
	if !ok || sample["doc_count"] != int64(4) || sample["sample_count"].(map[string]any)["value"] != 3 {
		t.Fatalf("unexpected sample: %+v", aggs["sample"])
	}
	buckets := sample["top_values"].(ESAggBuckets).Buckets
	if len(buckets) != 2 || buckets[0].Key != "perf-2-env" || buckets[0].DocCount != 2 ||
		buckets[1].Key != "perf-regress-2-env" || buckets[1].DocCount != 1 {
		t.Errorf("unexpected sampled terms: %+v", buckets)
	}
}

func TestFormatAggsMulti_TermsSizeTruncates(t *testing.T) {
	results := map[string][]AggRow{
		"svc": rows(t, `{"count":"9","svc":"a"}`+"\n"+`{"count":"7","svc":"b"}`+"\n"+`{"count":"5","svc":"c"}`+"\n"),
	}
	specs := []AggSpecInfo{{Name: "top", Kind: "terms", Field: "svc", GroupPart: "svc", Size: 2}}

	aggs, err := FormatAggsMulti(t.Context(), results, specs)
	if err != nil {
		t.Fatalf("FormatAggsMulti: %v", err)
	}
	out := marshalAggs(t, aggs)
	buckets := out["top"].(map[string]any)["buckets"].([]any)
	if len(buckets) != 2 {
		t.Fatalf("buckets = %d, want size-truncated 2", len(buckets))
	}
}

func TestFormatAggsMulti_DateHistogramSortedMillis(t *testing.T) {
	results := map[string][]AggRow{
		"_time:1h": rows(t, `{"_time":"2026-06-26T03:00:00Z","count":"360"}`+"\n"+`{"_time":"2026-06-26T01:00:00Z","count":"140"}`+"\n"),
	}
	specs := []AggSpecInfo{{Name: "chart", Kind: "date_histogram", Field: "@timestamp", GroupPart: "_time:1h"}}

	aggs, err := FormatAggsMulti(t.Context(), results, specs)
	if err != nil {
		t.Fatalf("FormatAggsMulti: %v", err)
	}
	out := marshalAggs(t, aggs)
	buckets := out["chart"].(map[string]any)["buckets"].([]any)
	if len(buckets) != 2 {
		t.Fatalf("buckets = %d, want 2", len(buckets))
	}
	first := buckets[0].(map[string]any)
	if first["key_as_string"] != "2026-06-26T01:00:00.000Z" {
		t.Errorf("buckets not ascending: %+v", first)
	}
	if first["key"].(float64) <= 0 {
		t.Errorf("key not epoch millis: %v", first["key"])
	}
}

func TestFormatAggsMulti_NestedWithMetrics(t *testing.T) {
	// Query per bucket node: the date_histogram node carries avg __m0,
	// the nested terms node carries max __m1.
	results := map[string][]AggRow{
		"_time:1h": rows(t,
			`{"_time":"2026-06-26T01:00:00Z","count":"6","__m0":"12.5"}`+"\n"+
				`{"_time":"2026-06-26T02:00:00Z","count":"3","__m0":"20"}`+"\n"),
		"_time:1h,service": rows(t,
			`{"_time":"2026-06-26T01:00:00Z","service":"checkout","count":"4","__m1":"99"}`+"\n"+
				`{"_time":"2026-06-26T01:00:00Z","service":"payment","count":"2","__m1":"45"}`+"\n"+
				`{"_time":"2026-06-26T02:00:00Z","service":"checkout","count":"3","__m1":"70"}`+"\n"),
	}
	specs := []AggSpecInfo{{
		Name: "timeseries", Kind: "date_histogram", Field: "@timestamp", GroupPart: "_time:1h",
		SubAggs: []AggSpecInfo{
			{Name: "mean_dur", Kind: "avg", Field: "duration", Alias: "__m0"},
			{Name: "by_service", Kind: "terms", Field: "service", GroupPart: "service", Size: 10,
				SubAggs: []AggSpecInfo{{Name: "max_dur", Kind: "max", Field: "duration", Alias: "__m1"}}},
		},
	}}

	aggs, err := FormatAggsMulti(t.Context(), results, specs)
	if err != nil {
		t.Fatalf("FormatAggsMulti: %v", err)
	}
	out := marshalAggs(t, aggs)
	buckets := out["timeseries"].(map[string]any)["buckets"].([]any)
	if len(buckets) != 2 {
		t.Fatalf("top buckets = %d, want 2", len(buckets))
	}
	first := buckets[0].(map[string]any)
	if first["doc_count"] != float64(6) {
		t.Errorf("doc_count = %v, want 6", first["doc_count"])
	}
	if got := first["mean_dur"].(map[string]any)["value"]; got != float64(12.5) {
		t.Errorf("mean_dur = %v, want 12.5", got)
	}
	svc := first["by_service"].(map[string]any)["buckets"].([]any)
	if len(svc) != 2 {
		t.Fatalf("nested buckets = %+v, want 2 (only 01:00 rows)", svc)
	}
	top := svc[0].(map[string]any)
	if top["key"] != "checkout" || top["doc_count"] != float64(4) {
		t.Errorf("nested first = %+v, want checkout/4", top)
	}
	if got := top["max_dur"].(map[string]any)["value"]; got != float64(99) {
		t.Errorf("nested max_dur = %v, want 99", got)
	}
	second := buckets[1].(map[string]any)
	if got := second["mean_dur"].(map[string]any)["value"]; got != float64(20) {
		t.Errorf("second mean_dur = %v, want 20", got)
	}
}

func TestFormatAggsMulti_TopLevelPercentiles(t *testing.T) {
	results := map[string][]AggRow{
		"": rows(t, `{"count":"100","__m0_p0":"12","__m0_p1":"98.5"}`+"\n"),
	}
	specs := []AggSpecInfo{{Name: "lat", Kind: "percentiles", Field: "duration", Alias: "__m0", Percents: []float64{50, 95}}}

	aggs, err := FormatAggsMulti(t.Context(), results, specs)
	if err != nil {
		t.Fatalf("FormatAggsMulti: %v", err)
	}
	out := marshalAggs(t, aggs)
	values := out["lat"].(map[string]any)["values"].(map[string]any)
	if values["50.0"] != float64(12) || values["95.0"] != float64(98.5) {
		t.Errorf("values = %+v, want 50.0=12 95.0=98.5", values)
	}
}

func TestFormatAggsMulti_TopLevelCardinality(t *testing.T) {
	results := map[string][]AggRow{
		"": rows(t, `{"count":"100","__m0":"17"}`+"\n"),
	}
	specs := []AggSpecInfo{{Name: "uniq", Kind: "cardinality", Field: "host", Alias: "__m0"}}

	aggs, err := FormatAggsMulti(t.Context(), results, specs)
	if err != nil {
		t.Fatalf("FormatAggsMulti: %v", err)
	}
	out := marshalAggs(t, aggs)
	if got := out["uniq"].(map[string]any)["value"]; got != float64(17) {
		t.Errorf("cardinality = %v, want 17", got)
	}
}

func TestFormatAggsMulti_NonFiniteMetricIsNull(t *testing.T) {
	// VL emits "NaN"/"Inf" strings when a stats function runs over a field
	// with no numeric values; those must become JSON null, never a NaN float
	// (json.Marshal rejects NaN and the response write would abort).
	results := map[string][]AggRow{
		"svc": rows(t, `{"count":"5","svc":"a","__m0":"NaN","__m1_p0":"NaN","__m2":"+Inf"}`+"\n"),
	}
	specs := []AggSpecInfo{{Name: "top", Kind: "terms", Field: "svc", GroupPart: "svc", Size: 10,
		SubAggs: []AggSpecInfo{
			{Name: "mean", Kind: "avg", Field: "duration", Alias: "__m0"},
			{Name: "pct", Kind: "percentiles", Field: "duration", Alias: "__m1", Percents: []float64{50}},
			{Name: "peak", Kind: "max", Field: "duration", Alias: "__m2"},
		}}}

	aggs, err := FormatAggsMulti(t.Context(), results, specs)
	if err != nil {
		t.Fatalf("FormatAggsMulti: %v", err)
	}
	out := marshalAggs(t, aggs)
	bucket := out["top"].(map[string]any)["buckets"].([]any)[0].(map[string]any)
	if v := bucket["mean"].(map[string]any)["value"]; v != nil {
		t.Errorf("NaN avg = %v, want null", v)
	}
	if v := bucket["pct"].(map[string]any)["values"].(map[string]any)["50.0"]; v != nil {
		t.Errorf("NaN percentile = %v, want null", v)
	}
	if v := bucket["peak"].(map[string]any)["value"]; v != nil {
		t.Errorf("+Inf max = %v, want null", v)
	}
}

func TestFormatAggsMulti_MissingMetricIsNull(t *testing.T) {
	results := map[string][]AggRow{
		"svc": rows(t, `{"count":"5","svc":"a"}`+"\n"),
	}
	specs := []AggSpecInfo{{Name: "top", Kind: "terms", Field: "svc", GroupPart: "svc", Size: 10,
		SubAggs: []AggSpecInfo{{Name: "mean", Kind: "avg", Field: "duration", Alias: "__m9"}}}}

	aggs, err := FormatAggsMulti(t.Context(), results, specs)
	if err != nil {
		t.Fatalf("FormatAggsMulti: %v", err)
	}
	out := marshalAggs(t, aggs)
	bucket := out["top"].(map[string]any)["buckets"].([]any)[0].(map[string]any)
	if v, ok := bucket["mean"].(map[string]any); !ok || v["value"] != nil {
		t.Errorf("mean = %+v, want {\"value\": null}", bucket["mean"])
	}
}

func TestFormatAggsMulti_FiltersCondBuckets(t *testing.T) {
	// Each filters bucket is its own VL query keyed by path + the bucket cond.
	results := map[string][]AggRow{
		"|level:error": rows(t, `{"count":"5"}`+"\n"),
		"|level:warn":  rows(t, `{"count":"3"}`+"\n"),
	}
	specs := []AggSpecInfo{{
		Name: "f", Kind: "filters",
		Conds:      []string{"level:error", "level:warn"},
		CondLabels: []string{"errs", "warns"},
	}}

	aggs, err := FormatAggsMulti(t.Context(), results, specs)
	if err != nil {
		t.Fatalf("FormatAggsMulti: %v", err)
	}
	out := marshalAggs(t, aggs)
	buckets := out["f"].(map[string]any)["buckets"].(map[string]any)
	if got := buckets["errs"].(map[string]any)["doc_count"]; got != float64(5) {
		t.Errorf("errs doc_count = %v, want 5", got)
	}
	if got := buckets["warns"].(map[string]any)["doc_count"]; got != float64(3) {
		t.Errorf("warns doc_count = %v, want 3", got)
	}
}

func TestFormatAggsMulti_StatsMetric(t *testing.T) {
	results := map[string][]AggRow{
		"": rows(t, `{"count":"100","__m0_c":"100","__m0_min":"1","__m0_max":"50","__m0_sum":"2500","__m0_avg":"25"}`+"\n"),
	}
	specs := []AggSpecInfo{{Name: "s", Kind: "stats", Field: "dur", Alias: "__m0"}}

	aggs, err := FormatAggsMulti(t.Context(), results, specs)
	if err != nil {
		t.Fatalf("FormatAggsMulti: %v", err)
	}
	out := marshalAggs(t, aggs)
	s := out["s"].(map[string]any)
	if s["count"] != float64(100) || s["avg"] != float64(25) || s["max"] != float64(50) {
		t.Errorf("stats = %+v, want count=100 avg=25 max=50", s)
	}
}

// TestFormatAggsMulti_BucketKinds covers the conditional/multi/global/composite
// formatters (aggs_buckets.go) that the planner exercises but VL-driven tests
// only sample. Results are hand-crafted so no backend is needed.
func TestFormatAggsMulti_BucketKinds(t *testing.T) {
	t.Run("range", func(t *testing.T) {
		results := map[string][]AggRow{
			"|bytes:>=100": rows(t, `{"count":"7"}`+"\n"),
			"|bytes:<100":  rows(t, `{"count":"3"}`+"\n"),
		}
		specs := []AggSpecInfo{{Name: "r", Kind: "range", Field: "bytes",
			Conds:      []string{"bytes:>=100", "bytes:<100"},
			CondLabels: []string{"100.0-*", "*-100.0"},
			Raw:        map[string]any{"ranges": []any{map[string]any{"from": 100.0}, map[string]any{"to": 100.0}}}}}
		buckets := marshalAggs(t, mustFormat(t, results, specs))["r"].(map[string]any)["buckets"].([]any)
		if len(buckets) != 2 {
			t.Fatalf("range buckets = %+v, want 2", buckets)
		}
		b0 := buckets[0].(map[string]any)
		if b0["doc_count"] != float64(7) || b0["from"] != 100.0 {
			t.Errorf("range bucket[0] = %+v, want doc_count=7 from=100", b0)
		}
	})

	t.Run("missing", func(t *testing.T) {
		results := map[string][]AggRow{"|-host:*": rows(t, `{"count":"4"}`+"\n")}
		specs := []AggSpecInfo{{Name: "m", Kind: "missing", Conds: []string{"-host:*"}, CondLabels: []string{""}}}
		m := marshalAggs(t, mustFormat(t, results, specs))["m"].(map[string]any)
		if m["doc_count"] != float64(4) {
			t.Errorf("missing doc_count = %v, want 4", m["doc_count"])
		}
	})

	t.Run("global", func(t *testing.T) {
		results := map[string][]AggRow{"": rows(t, `{"count":"100","__m0":"42"}`+"\n")}
		specs := []AggSpecInfo{{Name: "g", Kind: "global",
			SubAggs: []AggSpecInfo{{Name: "avg", Kind: "avg", Field: "x", Alias: "__m0"}}}}
		g := marshalAggs(t, mustFormat(t, results, specs))["g"].(map[string]any)
		if g["doc_count"] != float64(100) {
			t.Errorf("global doc_count = %v, want 100", g["doc_count"])
		}
		if g["avg"].(map[string]any)["value"] != float64(42) {
			t.Errorf("global avg = %v, want 42", g["avg"])
		}
	})

	t.Run("composite", func(t *testing.T) {
		results := map[string][]AggRow{
			"a, b": rows(t, `{"count":"5","a":"x","b":"y"}`+"\n"+`{"count":"3","a":"x","b":"z"}`+"\n"),
		}
		specs := []AggSpecInfo{{Name: "c", Kind: "composite", GroupPart: "a, b",
			Raw: map[string]any{"sources": []any{
				map[string]any{"s1": map[string]any{"terms": map[string]any{"field": "a"}}},
				map[string]any{"s2": map[string]any{"terms": map[string]any{"field": "b"}}},
			}}}}
		c := marshalAggs(t, mustFormat(t, results, specs))["c"].(map[string]any)
		buckets := c["buckets"].([]any)
		if len(buckets) != 2 {
			t.Fatalf("composite buckets = %+v, want 2", buckets)
		}
		key := buckets[0].(map[string]any)["key"].(map[string]any)
		if key["s1"] != "x" || key["s2"] != "y" {
			t.Errorf("composite key = %+v, want s1=x s2=y", key)
		}
		if c["after_key"] == nil {
			t.Errorf("composite missing after_key")
		}
	})

	t.Run("multi_terms", func(t *testing.T) {
		results := map[string][]AggRow{
			"a, b": rows(t, `{"count":"5","a":"x","b":"y"}`+"\n"),
		}
		specs := []AggSpecInfo{{Name: "mt", Kind: "multi_terms", GroupPart: "a, b"}}
		buckets := marshalAggs(t, mustFormat(t, results, specs))["mt"].(map[string]any)["buckets"].([]any)
		key := buckets[0].(map[string]any)["key"].([]any)
		if len(key) != 2 || key[0] != "x" || key[1] != "y" {
			t.Errorf("multi_terms key = %+v, want [x y]", key)
		}
	})
}

// TestFormatAggsMulti_PipelineInTree verifies the pipeline post-pass integrates
// with a real built bucket tree: a derivative computed over a sibling metric's
// per-bucket series.
func TestFormatAggsMulti_PipelineInTree(t *testing.T) {
	results := map[string][]AggRow{
		"_time:1h": rows(t,
			`{"_time":"2026-01-01T00:00:00Z","count":"10","__m0":"10"}`+"\n"+
				`{"_time":"2026-01-01T01:00:00Z","count":"10","__m0":"20"}`+"\n"),
	}
	specs := []AggSpecInfo{{Name: "ts", Kind: "date_histogram", Field: "@timestamp", GroupPart: "_time:1h",
		SubAggs: []AggSpecInfo{
			{Name: "avg", Kind: "avg", Field: "v", Alias: "__m0"},
			{Name: "d", Kind: "derivative", Raw: map[string]any{"buckets_path": "avg"}},
			{Name: "avg_of_avg", Kind: "avg_bucket", Raw: map[string]any{"buckets_path": "avg"}},
		}}}
	out := marshalAggs(t, mustFormat(t, results, specs))
	buckets := out["ts"].(map[string]any)["buckets"].([]any)
	if len(buckets) != 2 {
		t.Fatalf("buckets = %+v, want 2", buckets)
	}
	d1 := buckets[1].(map[string]any)["d"].(map[string]any)
	if d1["value"] != float64(10) {
		t.Errorf("derivative[1] = %v, want 10 (20-10)", d1["value"])
	}
	// avg_bucket reduces the avg series (10, 20) → 15, the same in every bucket.
	if got := buckets[0].(map[string]any)["avg_of_avg"].(map[string]any)["value"]; got != float64(15) {
		t.Errorf("avg_bucket = %v, want 15", got)
	}
}

func mustFormat(t *testing.T, results map[string][]AggRow, specs []AggSpecInfo) ESAggregations {
	t.Helper()
	aggs, err := FormatAggsMulti(t.Context(), results, specs)
	if err != nil {
		t.Fatalf("FormatAggsMulti: %v", err)
	}
	return aggs
}
