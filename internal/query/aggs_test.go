package query

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestCompositePlanPreservesCursorAndRawTuples(t *testing.T) {
	specs, err := ParseAggs([]byte(`{"aggs":{"c":{"composite":{"size":2,"sources":[{"seq":{"terms":{"field":"row"}}}],"after":{"seq":9007199254740993}}}}}`))
	if err != nil {
		t.Fatal(err)
	}
	queries, annotated, err := BuildAggPlan("*", AggPlanOpts{FieldTypes: map[string]string{"row": "long"}}, specs)
	if err != nil {
		t.Fatal(err)
	}
	after := annotated[0].Raw["after"].(map[string]any)
	if after["seq"] != json.Number("9007199254740993") || annotated[0].CompositeTypes["row"] != "long" {
		t.Fatalf("cursor = %#v, composite types = %#v", after, annotated[0].CompositeTypes)
	}
	const want = `* | stats by ("row") count() as count`
	if len(queries) != 1 || queries[0].LogsQL != want {
		t.Fatalf("queries = %#v, want %q", queries, want)
	}
}

func TestCompositeMetricAfterFieldNames(t *testing.T) {
	for _, tc := range []struct {
		name, sources, after, groups, filter string
		aliases                              map[string]string
	}{
		{"plain", `[{"key":{"terms":{"field":"sample"}}}]`, `{"key":"1"}`, `sample`, `sample:>"1"`, nil},
		{"quoted", `[{"key":{"terms":{"field":"sample field"}}}]`, `{"key":"1"}`, `"sample field"`, `"sample field":>"1"`, nil},
		{"alias", `[{"key":{"terms":{"field":"sample.keyword"}}}]`, `{"key":"1"}`, `"sample field"`, `"sample field":>"1"`, map[string]string{"sample.keyword": "sample field"}},
		{"compound", `[{"first":{"terms":{"field":"sample field"}}},{"second":{"terms":{"field":"sample"}}}]`, `{"first":"1","second":"2"}`, `"sample field", sample`, `"sample field":>"1" OR ("sample field":="1" AND sample:>"2")`, nil},
		{"compound alias", `[{"first":{"terms":{"field":"sample"}}},{"second":{"terms":{"field":"special.keyword"}}}]`, `{"first":"1","second":"2"}`, `sample, "sample field"`, `sample:>"1" OR (sample:="1" AND "sample field":>"2")`, map[string]string{"special.keyword": "sample field"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := `{"aggs":{"c":{"composite":{"size":10,"sources":` + tc.sources + `,"after":` + tc.after + `},"aggs":{"total":{"sum":{"field":"amount"}}}}}}`
			specs, err := ParseAggs([]byte(body))
			if err != nil {
				t.Fatal(err)
			}
			queries, _, err := BuildAggPlan("*", AggPlanOpts{KeywordAliases: tc.aliases}, specs)
			want := `(*) AND (` + tc.filter + `) | stats by (` + tc.groups + `) count() as count, sum(amount) as __m0`
			if err != nil || len(queries) != 1 || queries[0].LogsQL != want {
				t.Fatalf("queries = %#v, error = %v; want %q", queries, err, want)
			}
		})
	}
}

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
	want := `* | stats by (level) count() as count`
	if queries[0].LogsQL != want {
		t.Errorf("logsql = %q, want %q", queries[0].LogsQL, want)
	}
	if queries[0].Key() != "level" {
		t.Errorf("key = %q, want level", queries[0].Key())
	}
}

func TestBuildAggPlan_ZeroCountTermsUseUnfilteredKeyUniverse(t *testing.T) {
	specs, err := ParseAggs([]byte(`{"aggs":{
		"a":{"terms":{"field":"level","min_doc_count":0}},
		"b":{"terms":{"field":"level","min_doc_count":0}},
		"c":{"terms":{"field":"service","min_doc_count":2}}
	}}`))
	if err != nil {
		t.Fatal(err)
	}
	queries, _ := planQueries(t, "service:error", specs)
	if len(queries) != 3 {
		t.Fatalf("queries = %+v, want two filtered stats and one unfiltered key universe", queries)
	}
	universe := queries[1]
	if universe.Key() != "level|"+termsUniverseDisc || !universe.IgnoreTime ||
		universe.LogsQL != "* | stats by (level) count() as count" {
		t.Errorf("unexpected key universe: %+v", universe)
	}
	for _, i := range []int{0, 2} {
		if queries[i].IgnoreTime || !strings.HasPrefix(queries[i].LogsQL, "service:error |") {
			t.Errorf("expected request filters on main query: %+v", queries[i])
		}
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

func TestBuildAggPlan_DateHistogramWithMetricInAbidjan(t *testing.T) {
	for _, tc := range []struct {
		name, interval string
		start, end     time.Time
		wantNative     bool
	}{
		{"Lens dashboard window", "30m", time.Date(2026, 1, 22, 0, 0, 0, 0, time.UTC), time.Date(2026, 1, 23, 0, 0, 0, 0, time.UTC), true},
		{"Lens custom window", "12h", time.Date(2026, 10, 25, 0, 0, 0, 0, time.UTC), time.Date(2026, 11, 24, 0, 0, 0, 0, time.UTC), true},
		{"window crosses historical transition", "30m", time.Date(1912, 1, 1, 0, 10, 0, 0, time.UTC), time.Date(1912, 1, 1, 1, 0, 0, 0, time.UTC), false},
		{"first bucket crosses historical transition", "30m", time.Date(1912, 1, 1, 0, 20, 0, 0, time.UTC), time.Date(1912, 1, 1, 1, 0, 0, 0, time.UTC), false},
		{"first bucket starts after historical transition", "30m", time.Date(1912, 1, 1, 0, 30, 0, 0, time.UTC), time.Date(1912, 1, 1, 1, 0, 0, 0, time.UTC), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			specs := []AggSpec{{
				Name: "by_ip", Kind: "terms", Field: "ip", Size: 3,
				SubAggs: []AggSpec{{
					Name: "over_time", Kind: "date_histogram", Field: "@timestamp", Interval: tc.interval,
					Raw:     map[string]any{"fixed_interval": tc.interval, "time_zone": "Africa/Abidjan"},
					SubAggs: []AggSpec{{Name: "mean_bytes", Kind: "avg", Field: "bytes"}},
				}},
			}}
			queries, annotated, err := BuildAggPlan("*", AggPlanOpts{Start: tc.start, End: tc.end}, specs)
			if !tc.wantNative {
				var unsupported *UnsupportedFeatureError
				if !errors.As(err, &unsupported) || unsupported.Feature != "date_histogram" {
					t.Fatalf("expected unsupported date histogram, got %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got := annotated[0].SubAggs[0].GroupPart; got != "_time:"+tc.interval {
				t.Fatalf("date histogram group = %q, want _time:%s", got, tc.interval)
			}
			if len(queries) != 2 || !strings.Contains(queries[1].LogsQL, "avg(bytes)") {
				t.Fatalf("expected a grouped average query, got %+v", queries)
			}
		})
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

func TestBuildAggPlan_FieldStatsSampler(t *testing.T) {
	specs, err := ParseAggs([]byte(`{"aggs":{
		"sample":{"sampler":{"shard_size":5000},"aggs":{
			"sample_count":{"value_count":{"field":"sage_env.keyword"}},
			"top_values":{"terms":{"field":"sage_env.keyword","size":10}}
		}},
		"unsampled":{"value_count":{"field":"sage_env.keyword"}}
	}}`))
	if err != nil {
		t.Fatal(err)
	}
	base := `_stream:{app="fixture"}`
	queries, annotated, err := BuildAggPlan(base, AggPlanOpts{
		KeywordAliases: map[string]string{"sage_env.keyword": "sage_env"},
	}, specs)
	if err != nil {
		t.Fatal(err)
	}
	if len(queries) != 2 || len(annotated) != 2 {
		t.Fatalf("queries = %+v, annotated = %+v", queries, annotated)
	}
	scope := annotated[0].GroupPart
	wants := []struct{ key, logsQL string }{
		{"sage_env.keyword|" + scope, base + " | sort by (_time desc, _stream_id, _msg, _id) limit 5000 | stats by (sage_env) count() as count, count(sage_env) as __sample_value_count"},
		{"", base + " | stats count() as count, count(sage_env) as __m0"},
	}
	for i, want := range wants {
		if got := queries[i]; got.Key() != want.key || got.LogsQL != want.logsQL {
			t.Errorf("query %d = %+v, want key %q and query %q", i, got, want.key, want.logsQL)
		}
	}
}

func TestBuildAggPlan_SamplerWithDifferentFields(t *testing.T) {
	specs, err := ParseAggs([]byte(`{"aggs":{"sample":{"sampler":{"shard_size":5},"aggs":{
		"sample_count":{"value_count":{"field":"state"}},
		"top_values":{"terms":{"field":"host"}}
	}}}}`))
	if err != nil {
		t.Fatal(err)
	}
	queries, annotated := planQueries(t, "*", specs)
	if len(queries) != 2 || annotated[0].SampleGroupPart != "" {
		t.Fatalf("expected separate sampler and terms queries, got %+v", queries)
	}
	prefix := "* | sort by (_time desc, _stream_id, _msg, _id) limit 5"
	if got, want := queries[0].LogsQL, prefix+" | stats count() as count, count(state) as __m0"; got != want {
		t.Errorf("sampler totals query = %q, want %q", got, want)
	}
	if got, want := queries[1].LogsQL, prefix+" | stats by (host) count() as count"; got != want {
		t.Errorf("sampler terms query = %q, want %q", got, want)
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
		{"ip_range", "*", `{"i":{"ip_range":{"field":"ip","ranges":[{"to":"192.0.2.9","from":"192.0.2.1"}]}}}`, []string{`ip:ipv4_range("192.0.2.1","192.0.2.9")`}, ""},
		{"multi_terms", "*", `{"m":{"multi_terms":{"terms":[{"field":"a"},{"field":"b"}]}}}`, []string{`stats by (a, b)`}, ""},
		{"composite_after", "*", `{"c":{"composite":{"size":2,"sources":[{"s1":{"terms":{"field":"a"}}},{"s2":{"terms":{"field":"b"}}}],"after":{"s1":"x","s2":"y"}}}}`, []string{`* | stats by ("a", "b") count() as count`}, ""},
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
