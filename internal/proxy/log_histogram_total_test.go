package proxy

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"example.com/kibana-victorialogs-adapter/internal/backend"
	"example.com/kibana-victorialogs-adapter/internal/cache"
	"example.com/kibana-victorialogs-adapter/internal/metadata"
	"example.com/kibana-victorialogs-adapter/internal/query"
	"example.com/kibana-victorialogs-adapter/internal/tenant"
)

const discoverHistogramBody = `{"size":0,"track_total_hits":true,"aggs":{"0":{"date_histogram":{"field":"@timestamp","calendar_interval":"1m","time_zone":"Africa/Abidjan","min_doc_count":1}}},"after":false,"query":{"bool":{"must":[],"filter":[{"bool":{"filter":[{"bool":{"should":[{"term":{"level":{"value":"info"}}}],"minimum_should_match":1}},{"bool":{"should":[{"range":{"@timestamp":{"gte":"2026-01-09T00:00:10.000Z","time_zone":"Africa/Abidjan"}}}],"minimum_should_match":1}}]}},{"range":{"@timestamp":{"format":"strict_date_optional_time","gte":"2026-01-09T00:00:00.000Z","lte":"2026-01-09T00:03:00.000Z"}}}],"should":[],"must_not":[]}}}`

type discoverHistogramBucket struct {
	Key   int64 `json:"key"`
	Count int64 `json:"doc_count"`
}

func TestDiscoverHistogramTotal(t *testing.T) {
	full := []discoverHistogramBucket{{1767916800000, 1}, {1767916860000, 12}, {1767916920000, 1}}
	for _, tc := range []struct {
		name, track, minimum string
		empty, stream        bool
		wantTotal, wantCalls int
		wantBuckets          []discoverHistogramBucket
	}{
		{name: "exact", track: "true", minimum: "1", wantTotal: 14, wantCalls: 1, wantBuckets: full},
		{name: "stream selector", track: "true", minimum: "1", stream: true, wantTotal: 14, wantCalls: 1, wantBuckets: full},
		{name: "empty", track: "true", minimum: "1", empty: true, wantCalls: 1},
		{name: "minimum hides matches", track: "true", minimum: "2", wantTotal: 14, wantCalls: 2, wantBuckets: full[1:2]},
		{name: "disabled", track: "false", minimum: "1", wantCalls: 1, wantBuckets: full},
		{name: "numeric", track: "10", minimum: "1", wantTotal: 14, wantCalls: 2, wantBuckets: full},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checkDiscoverHistogramTotal(t, tc.track, tc.minimum, tc.empty, tc.stream, tc.wantTotal, tc.wantCalls, tc.wantBuckets)
		})
	}
}

func checkDiscoverHistogramTotal(t *testing.T, track, minimum string, empty, stream bool, wantTotal, wantCalls int, wantBuckets []discoverHistogramBucket) {
	t.Helper()
	filter := "level:info AND _time:>=2026-01-09T00:00:10Z"
	if stream {
		filter = `{level="info"} AND _time:>=2026-01-09T00:00:10Z`
	}
	count := filter + " | stats count() as count"
	histogram := filter + " | stats by (_time:1m) count() as count"
	calls := make(chan string, 8)
	vl := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if stream && r.URL.Path == "/select/logsql/field_names" {
			fmt.Fprintln(w, `{"values":[{"value":"level"}]}`)
			return
		}
		if r.URL.Path != "/select/logsql/query" || r.Header.Get("AccountID") != "7" || r.Header.Get("ProjectID") != "9" ||
			r.FormValue("start") != "2026-01-09T00:00:00Z" || r.FormValue("end") != "2026-01-09T00:03:00.000000001Z" || r.FormValue("limit") != "" {
			t.Errorf("unexpected backend request: %s AccountID=%q ProjectID=%q", r.URL, r.Header.Get("AccountID"), r.Header.Get("ProjectID"))
		}
		logsQL := r.FormValue("query")
		calls <- logsQL
		switch logsQL {
		case count:
			value := 14
			if empty {
				value = 0
			}
			fmt.Fprintf(w, "{\"count\":\"%d\"}\n", value)
		case histogram:
			if !empty {
				fmt.Fprintln(w, "{\"_time\":\"2026-01-09T00:00:00Z\",\"count\":\"1\"}")
				fmt.Fprintln(w, "{\"_time\":\"2026-01-09T00:01:00Z\",\"count\":\"12\"}")
				fmt.Fprintln(w, "{\"_time\":\"2026-01-09T00:02:00Z\",\"count\":\"1\"}")
			}
		default:
			t.Errorf("unexpected LogsQL: %s", logsQL)
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer vl.Close()
	var registry metadata.RegistryConfig
	if stream {
		registry.Cache = cache.NewFieldCache(cache.Config{VLURL: vl.URL})
		registry.StreamFields = []string{"level"}
		if _, err := registry.Cache.Get(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	p := New(Options{
		VL: backend.NewVL(vl.URL), Translator: query.New(), Logger: slog.Default(),
		Metadata: metadata.NewRegistry(registry),
		Tenants:  tenant.NewResolver([]tenant.Rule{{Pattern: "logs", Tenant: tenant.Tenant{AccountID: 7, ProjectID: 9}}}),
	})
	body := strings.Replace(discoverHistogramBody, "\"track_total_hits\":true", "\"track_total_hits\":"+track, 1)
	body = strings.Replace(body, "\"min_doc_count\":1", "\"min_doc_count\":"+minimum, 1)
	rec := httptest.NewRecorder()
	p.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/logs/_async_search", strings.NewReader(body)))
	var got struct {
		Response struct {
			Hits struct {
				Total struct {
					Value    int
					Relation string
				}
			}
			Aggregations map[string]struct{ Buckets []discoverHistogramBucket }
		}
	}
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &got) != nil {
		t.Fatalf("search status = %d, body = %s", rec.Code, rec.Body)
	}
	if total := got.Response.Hits.Total; total.Value != wantTotal || (track != "false" && total.Relation != "eq") || (track == "false" && total.Relation != "") {
		t.Errorf("hits.total = %+v, want %d eq", total, wantTotal)
	}
	if agg, exists := got.Response.Aggregations["0"]; !exists || agg.Buckets == nil || !slices.Equal(agg.Buckets, wantBuckets) {
		t.Errorf("histogram = %+v, want buckets %v", got.Response.Aggregations, wantBuckets)
	}
	want := []string{histogram}
	if wantCalls == 2 {
		want = []string{count, histogram}
	}
	var queries []string
	for len(calls) > 0 {
		queries = append(queries, <-calls)
	}
	if !slices.Equal(queries, want) {
		t.Errorf("VictoriaLogs requests = %v, want %v", queries, want)
	}
}

func TestDiscoverHistogramRejectsCorruptRows(t *testing.T) {
	for _, tc := range []struct {
		name, rows string
		truncated  bool
	}{
		{name: "invalid count", rows: `{"_time":"2026-01-09T00:00:00Z","count":"bad"}`},
		{name: "missing count", rows: `{"_time":"2026-01-09T00:00:00Z"}`},
		{name: "wrong column name", rows: `{"_time":"2026-01-09T00:00:00Z","Count":"2"}`},
		{name: "boolean count", rows: `{"_time":"2026-01-09T00:00:00Z","count":true}`},
		{name: "null count", rows: `{"_time":"2026-01-09T00:00:00Z","count":null}`},
		{name: "negative count", rows: `{"_time":"2026-01-09T00:00:00Z","count":"-1"}`},
		{name: "fractional string", rows: `{"_time":"2026-01-09T00:00:00Z","count":"1.5"}`},
		{name: "fractional number", rows: `{"_time":"2026-01-09T00:00:00Z","count":1.5}`},
		{name: "out of range string", rows: `{"_time":"2026-01-09T00:00:00Z","count":"9223372036854775808"}`},
		{name: "out of range number", rows: `{"_time":"2026-01-09T00:00:00Z","count":9223372036854775808}`},
		{name: "invalid time", rows: `{"_time":"bad","count":"2"}`},
		{name: "missing time", rows: `{"count":"2"}`},
		{name: "array time", rows: `{"_time":"[\"2026-01-09T00:00:00Z\"]","count":"2"}`},
		{name: "same bucket overflow", rows: `{"_time":"2026-01-09T00:00:00Z","count":"9223372036854775807"}
{"_time":"2026-01-09T00:00:00Z","count":"9223372036854775807"}
{"_time":"2026-01-09T00:00:00Z","count":"3"}`},
		{name: "different bucket overflow", rows: `{"_time":"2026-01-09T00:00:00Z","count":"9223372036854775807"}
{"_time":"2026-01-09T00:01:00Z","count":"1"}`},
		{name: "malformed JSON", rows: `{"_time":"2026-01-09T00:00:00Z","count":`},
		{name: "interrupted response", rows: `{"_time":"2026-01-09T00:00:00Z","count":"2"}`, truncated: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := make(chan string, 4)
			vl := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				logsQL := r.FormValue("query")
				calls <- logsQL
				if !strings.Contains(logsQL, "stats by (_time:1m)") {
					fmt.Fprintln(w, `{"count":"2"}`)
					return
				}
				if tc.truncated {
					w.Header().Set("Content-Length", fmt.Sprint(len(tc.rows)+20))
				}
				fmt.Fprintln(w, tc.rows)
			}))
			defer vl.Close()
			p := New(Options{VL: backend.NewVL(vl.URL), Translator: query.New(), Logger: slog.Default()})
			rec := httptest.NewRecorder()
			p.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/logs/_async_search", strings.NewReader(discoverHistogramBody)))
			if rec.Code != http.StatusBadGateway {
				t.Errorf("status = %d, want 502; response: %s", rec.Code, rec.Body)
			}
			if len(calls) != 1 {
				t.Errorf("backend requests = %d, want exactly one histogram query", len(calls))
			}
		})
	}
}

func TestDiscoverHistogramPreservesExactNumericCount(t *testing.T) {
	const count int64 = 9007199254740993
	vl := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.FormValue("query"), "stats by (_time:1m)") {
			t.Errorf("unexpected query %s", r.FormValue("query"))
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		fmt.Fprintf(w, "{\"_time\":\"2026-01-09T00:00:00Z\",\"count\":%d}\n", count)
	}))
	defer vl.Close()
	p := New(Options{VL: backend.NewVL(vl.URL), Translator: query.New(), Logger: slog.Default()})
	rec := httptest.NewRecorder()
	p.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/logs/_async_search", strings.NewReader(discoverHistogramBody)))
	var got struct {
		Response struct {
			Hits struct {
				Total struct {
					Value    int64
					Relation string
				}
			}
			Aggregations map[string]struct{ Buckets []discoverHistogramBucket }
		}
	}
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &got) != nil {
		t.Fatalf("status = %d, response = %s", rec.Code, rec.Body)
	}
	if total := got.Response.Hits.Total; total.Value != count || total.Relation != "eq" {
		t.Errorf("hits.total = %+v, want %d eq", total, count)
	}
	if buckets := got.Response.Aggregations["0"].Buckets; len(buckets) != 1 || buckets[0].Count != count {
		t.Errorf("histogram = %+v, want count %d", buckets, count)
	}
}

func TestMetricAggregationWithoutHistogramCount(t *testing.T) {
	vl := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.FormValue("query"), "avg(duration) as __m0") {
			t.Errorf("unexpected query %s", r.FormValue("query"))
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		fmt.Fprintln(w, `{"__m0":"2.5"}`)
	}))
	defer vl.Close()
	p := New(Options{VL: backend.NewVL(vl.URL), Translator: query.New(), Logger: slog.Default()})
	rec := httptest.NewRecorder()
	body := `{"size":0,"track_total_hits":false,"aggs":{"average":{"avg":{"field":"duration"}}}}`
	p.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/logs/_search", strings.NewReader(body)))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"average":{"value":2.5}`) {
		t.Fatalf("status = %d, response = %s", rec.Code, rec.Body)
	}
}
