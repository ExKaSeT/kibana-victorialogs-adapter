package query

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestParseAggs_NestedDateHistogramTerms(t *testing.T) {
	body := []byte(`{
		"aggs": {
			"timeseries": {
				"date_histogram": {"field": "@timestamp", "fixed_interval": "1h"},
				"aggs": {
					"by_service": {
						"terms": {"field": "service", "size": 3}
					}
				}
			}
		}
	}`)

	specs, err := ParseAggs(body)
	if err != nil {
		t.Fatalf("ParseAggs() error = %v", err)
	}
	if len(specs) != 1 || specs[0].Name != "timeseries" || specs[0].Kind != "date_histogram" || specs[0].Interval != "1h" {
		t.Fatalf("top spec = %+v, want timeseries date_histogram 1h", specs)
	}
	if len(specs[0].SubAggs) != 1 || specs[0].SubAggs[0].Name != "by_service" || specs[0].SubAggs[0].Kind != "terms" || specs[0].SubAggs[0].Field != "service" {
		t.Fatalf("sub spec = %+v, want by_service terms service", specs[0].SubAggs)
	}
}

func TestParseAggs_MetricsAndPercents(t *testing.T) {
	body := []byte(`{
		"aggs": {
			"lat": {"percentiles": {"field": "duration", "percents": [50, 95]}},
			"mean": {"avg": {"field": "duration"}},
			"peak": {"max": {"field": "duration"}}
		}
	}`)

	specs, err := ParseAggs(body)
	if err != nil {
		t.Fatalf("ParseAggs() error = %v", err)
	}
	if len(specs) != 3 {
		t.Fatalf("specs = %d, want 3", len(specs))
	}
	byName := map[string]AggSpec{}
	for _, s := range specs {
		byName[s.Name] = s
	}
	if got := byName["lat"]; got.Kind != "percentiles" || !reflect.DeepEqual(got.Percents, []float64{50, 95}) {
		t.Errorf("lat = %+v, want percentiles [50 95]", got)
	}
	if got := byName["mean"]; got.Kind != "avg" || got.Field != "duration" {
		t.Errorf("mean = %+v, want avg(duration)", got)
	}
	if got := byName["peak"]; got.Kind != "max" {
		t.Errorf("peak = %+v, want max", got)
	}
}

func TestParseAggs_DefaultPercents(t *testing.T) {
	specs, err := ParseAggs([]byte(`{"aggs":{"lat":{"percentiles":{"field":"d"}}}}`))
	if err != nil {
		t.Fatalf("ParseAggs() error = %v", err)
	}
	want := []float64{1, 5, 25, 50, 75, 95, 99}
	if !reflect.DeepEqual(specs[0].Percents, want) {
		t.Errorf("default percents = %v, want %v", specs[0].Percents, want)
	}
}

func planQueries(t *testing.T, base string, specs []AggSpec) ([]AggQuery, []AggSpec) {
	t.Helper()
	queries, annotated, err := BuildAggPlan(base, AggPlanOpts{}, specs)
	if err != nil {
		t.Fatalf("BuildAggPlan() error = %v", err)
	}
	return queries, annotated
}

func TestBuildAggPlan_SingleTerms(t *testing.T) {
	queries, _ := planQueries(t, "*", []AggSpec{{Name: "by_lvl", Kind: "terms", Field: "level", Size: 5}})
	if len(queries) != 1 {
		t.Fatalf("queries = %+v, want 1", queries)
	}
	want := `* | stats by (level) count() as count | sort by (count desc) limit 5`
	if queries[0].LogsQL != want {
		t.Errorf("logsql = %q, want %q", queries[0].LogsQL, want)
	}
	if queries[0].Key() != "level" {
		t.Errorf("key = %q, want level", queries[0].Key())
	}
}

func TestBuildAggPlan_NestedWithMetrics(t *testing.T) {
	specs := []AggSpec{{
		Name: "timeseries", Kind: "date_histogram", Field: "@timestamp", Interval: "1h",
		SubAggs: []AggSpec{
			{Name: "mean_dur", Kind: "avg", Field: "duration"},
			{Name: "by_service", Kind: "terms", Field: "service", Size: 3,
				SubAggs: []AggSpec{{Name: "max_dur", Kind: "max", Field: "duration"}}},
		},
	}}
	queries, annotated := planQueries(t, "app:web", specs)

	if len(queries) != 2 {
		t.Fatalf("queries = %+v, want 2 (one per bucket node)", queries)
	}
	byKey := map[string]string{}
	for _, q := range queries {
		byKey[q.Key()] = q.LogsQL
	}
	wantTop := `app:web | stats by (_time:1h) count() as count, avg(duration) as __m0`
	if byKey["_time:1h"] != wantTop {
		t.Errorf("dh query = %q, want %q", byKey["_time:1h"], wantTop)
	}
	wantChild := `app:web | stats by (_time:1h, service) count() as count, max(duration) as __m1`
	if byKey["_time:1h,service"] != wantChild {
		t.Errorf("terms query = %q, want %q", byKey["_time:1h,service"], wantChild)
	}

	if got := annotated[0].SubAggs[0].Alias; got != "__m0" {
		t.Errorf("avg alias = %q, want __m0", got)
	}
	if got := annotated[0].SubAggs[1].SubAggs[0].Alias; got != "__m1" {
		t.Errorf("max alias = %q, want __m1", got)
	}
	if got := annotated[0].GroupPart; got != "_time:1h" {
		t.Errorf("group part = %q, want _time:1h", got)
	}
}

func TestBuildAggPlan_TopLevelPercentiles(t *testing.T) {
	specs := []AggSpec{{Name: "lat", Kind: "percentiles", Field: "duration", Percents: []float64{50, 95}}}
	queries, annotated := planQueries(t, "*", specs)

	if len(queries) != 1 || queries[0].Key() != "" {
		t.Fatalf("queries = %+v, want one bucket-less query", queries)
	}
	want := `* | stats count() as count, quantile(0.5, duration) as __m0_p0, quantile(0.95, duration) as __m0_p1`
	if queries[0].LogsQL != want {
		t.Errorf("logsql = %q, want %q", queries[0].LogsQL, want)
	}
	if annotated[0].Alias != "__m0" {
		t.Errorf("alias = %q, want __m0", annotated[0].Alias)
	}
}

func TestBuildAggPlan_Histogram(t *testing.T) {
	queries, _ := planQueries(t, "*", []AggSpec{{Name: "sizes", Kind: "histogram", Field: "bytes", Interval: "100"}})
	if len(queries) != 1 {
		t.Fatalf("queries = %+v, want 1", queries)
	}
	want := `* | stats by (bytes:100) count() as count`
	if queries[0].LogsQL != want {
		t.Errorf("logsql = %q, want %q", queries[0].LogsQL, want)
	}
}

func TestBuildAggPlan_UnsupportedKind(t *testing.T) {
	_, _, err := BuildAggPlan("*", AggPlanOpts{}, []AggSpec{{Name: "x", Kind: "geohash_grid"}})
	if err == nil {
		t.Fatal("BuildAggPlan() expected error for unsupported kind")
	}
}

func TestParseAggs_HistogramNumericInterval(t *testing.T) {
	specs, err := ParseAggs([]byte(`{"aggs":{"sizes":{"histogram":{"field":"bytes","interval":100}}}}`))
	if err != nil {
		t.Fatalf("ParseAggs() error = %v", err)
	}
	if specs[0].Kind != "histogram" || specs[0].Interval != "100" {
		t.Fatalf("spec = %+v, want histogram interval 100", specs[0])
	}
}

// TestAggPlanCoverage drives the new aggregation kinds (conditional buckets,
// multi-field/composite/global/auto-date buckets, stats/extended_stats metrics)
// and the structured-error rejections through BuildAggPlan. Success cases assert
// that at least one emitted VL query contains each wanted substring; error
// cases assert the typed message.
func TestAggPlanCoverage(t *testing.T) {
	tr := New()
	t0 := time.Unix(0, 0).UTC()
	opts := AggPlanOpts{Tr: tr, Start: t0, End: t0.Add(time.Hour)}

	cases := []struct {
		name    string
		base    string
		aggs    string
		want    []string
		wantErr string
	}{
		{"filter", "*", `{"f":{"filter":{"term":{"level":"error"}}}}`, []string{`(*) AND (level:error) | stats count()`}, ""},
		{"filters", "*", `{"f":{"filters":{"filters":{"errs":{"term":{"level":"error"}},"warns":{"term":{"level":"warn"}}}}}}`, []string{`(*) AND (level:warn) | stats count()`, `(*) AND (level:error) | stats count()`}, ""},
		{"range", "*", `{"r":{"range":{"field":"bytes","ranges":[{"to":100},{"from":100}]}}}`, []string{`(*) AND (bytes:>=100) | stats count()`, `(*) AND (bytes:<100) | stats count()`}, ""},
		{"missing", "*", `{"m":{"missing":{"field":"host"}}}`, []string{`(*) AND (-host:*) | stats count()`}, ""},
		{"date_range", "*", `{"d":{"date_range":{"field":"@timestamp","ranges":[{"from":"2026-01-01T00:00:00Z"}]}}}`, []string{`_time:>=2026-01-01T00:00:00Z`}, ""},
		{"nested filter and", "*", `{"f":{"filter":{"term":{"a":"b"}},"aggs":{"g":{"filter":{"term":{"c":"d"}}}}}}`, []string{`(*) AND (a:b AND c:d) | stats count()`}, ""},
		{"ip_range", "*", `{"i":{"ip_range":{"field":"ip","ranges":[{"to":"10.0.0.9","from":"10.0.0.1"}]}}}`, []string{`ip:ipv4_range("10.0.0.1","10.0.0.9")`}, ""},
		{"multi_terms", "*", `{"m":{"multi_terms":{"terms":[{"field":"a"},{"field":"b"}]}}}`, []string{`stats by (a, b)`}, ""},
		{"composite_after", "*", `{"c":{"composite":{"size":2,"sources":[{"s1":{"terms":{"field":"a"}}},{"s2":{"terms":{"field":"b"}}}],"after":{"s1":"x","s2":"y"}}}}`, []string{`a:>"x" OR (a:="x" AND b:>"y")`, `sort by (a, b) limit 2`}, ""},
		{"auto_date_histogram", "*", `{"d":{"auto_date_histogram":{"field":"@timestamp","buckets":60}}}`, []string{`_time:1m`}, ""},
		{"global", "app:web", `{"g":{"global":{}}}`, []string{`* | stats count()`}, ""},
		{"stats metric", "*", `{"s":{"stats":{"field":"duration"}}}`, []string{`count() as __m0_c, min(duration) as __m0_min, max(duration) as __m0_max, sum(duration) as __m0_sum, avg(duration) as __m0_avg`}, ""},
		{"extended_stats metric", "*", `{"e":{"extended_stats":{"field":"duration"}}}`, []string{`stddev(duration) as __m0_stddev`}, ""},
		{"top_hits carried through", "*", `{"t":{"top_hits":{"size":3}}}`, nil, ""},
		{"top_metrics unsupported", "*", `{"t":{"top_metrics":{"sort":[{"_score":"desc"}],"size":1}}}`, nil, "unsupported aggregation: top_metrics"},
		{"bucket_script unsupported", "*", `{"p":{"bucket_script":{"buckets_path":{"a":"x"},"script":"params.a"}}}`, nil, "unsupported pipeline-agg: bucket_script"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			specs, err := ParseAggs([]byte(`{"aggs":` + tc.aggs + `}`))
			if err != nil {
				t.Fatalf("ParseAggs: %v", err)
			}
			queries, _, err := BuildAggPlan(tc.base, opts, specs)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("err = %v, want containing %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("BuildAggPlan: %v", err)
			}
			for _, want := range tc.want {
				found := false
				for _, q := range queries {
					if strings.Contains(q.LogsQL, want) {
						found = true
						break
					}
				}
				if !found {
					t.Errorf("no query contains %q\nqueries=%v", want, queries)
				}
			}
		})
	}
}
