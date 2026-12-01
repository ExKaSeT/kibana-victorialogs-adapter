package proxy

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"

	"example.com/kibana-victorialogs-adapter/internal/backend"
	"example.com/kibana-victorialogs-adapter/internal/metadata"
	"example.com/kibana-victorialogs-adapter/internal/metrics"
	"example.com/kibana-victorialogs-adapter/internal/query"
	"example.com/kibana-victorialogs-adapter/internal/response"
	"example.com/kibana-victorialogs-adapter/internal/savedobjects"
	"example.com/kibana-victorialogs-adapter/internal/tenant"
)

type recordingVL struct {
	queries []string
}

func (v *recordingVL) Query(_ context.Context, logsql string, _, _ time.Time, _ int) (io.ReadCloser, error) {
	v.queries = append(v.queries, logsql)
	switch {
	case strings.Contains(logsql, "stats by"):
		return io.NopCloser(strings.NewReader(`{"_time":"2026-06-26T01:00:00Z","service":"checkout","count":"4"}` + "\n" +
			`{"_time":"2026-06-26T01:00:00Z","service":"payment","count":"2"}` + "\n")), nil
	case strings.Contains(logsql, "count() as count"):
		return io.NopCloser(strings.NewReader(`{"count":"1"}` + "\n")), nil
	}
	return io.NopCloser(strings.NewReader(`{"_time":"2026-06-26T01:00:00Z","service":"checkout","log_type":"istio"}` + "\n")), nil
}

func newTestMetrics(t *testing.T) *metrics.Metrics {
	t.Helper()
	reg := prometheus.NewRegistry()
	m, err := metrics.NewWithRegisterer(reg)
	if err != nil {
		t.Fatalf("NewWithRegisterer() error = %v", err)
	}
	return m
}

// newTestProxy builds a Proxy with a stub VL server (returns empty NDJSON) and a temp BoltDB
// for saved objects.
func newTestProxy(t *testing.T) (*Proxy, *metrics.Metrics) {
	t.Helper()

	vlSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(vlSrv.Close)

	store, err := savedobjects.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("savedobjects.Open: %v", err)
	}
	t.Cleanup(func() { store.Close() })

	m := newTestMetrics(t)
	p := New(Options{
		VL:           backend.NewVL(vlSrv.URL),
		Translator:   query.New(),
		Metadata:     metadata.NewRegistry(metadata.RegistryConfig{}),
		Logger:       slog.Default(),
		Metrics:      m,
		SavedObjects: savedobjects.NewHandler(store),
	})
	return p, m
}

// TestProxy_MatchNoneShortCircuits verifies a match_none query answers an empty
// 200 without calling VictoriaLogs and without counting an unsupported error.
func TestProxy_MatchNoneShortCircuits(t *testing.T) {
	p, m := newTestProxy(t)

	body := `{"query":{"match_none":{}}}`
	req := httptest.NewRequest(http.MethodPost, "/logs-*/_search", strings.NewReader(body))
	rec := httptest.NewRecorder()
	p.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (empty result, no VL call)", rec.Code)
	}
	var resp struct {
		Hits struct {
			Total struct {
				Value int `json:"value"`
			} `json:"total"`
		} `json:"hits"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if resp.Hits.Total.Value != 0 {
		t.Errorf("hits.total = %d, want 0", resp.Hits.Total.Value)
	}
	if v := testutil.ToFloat64(m.TranslationErrors.WithLabelValues("unsupported")); v != 0 {
		t.Errorf("unsupported errors = %v, want 0 (match_none is not unsupported)", v)
	}
}

func TestProxy_MatchNoneRetainsExtendedBounds(t *testing.T) {
	p, _ := newTestProxy(t)
	body := `{"size":0,"query":{"match_none":{}},"aggs":{"per_day":{"date_histogram":{"field":"@timestamp","fixed_interval":"1d","min_doc_count":0,"format":"yyyy-MM-dd","extended_bounds":{"min":"2026-01-01","max":"2026-01-02"}}}}}`
	rec := httptest.NewRecorder()
	p.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/logs/_search", strings.NewReader(body)))
	var result struct {
		Aggregations map[string]response.ESAggBuckets `json:"aggregations"`
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	buckets := result.Aggregations["per_day"].Buckets
	if len(buckets) != 2 || buckets[0].KeyAsString != "2026-01-01" || buckets[1].KeyAsString != "2026-01-02" ||
		buckets[0].DocCount != 0 || buckets[1].DocCount != 0 {
		t.Fatalf("empty histogram = %#v", buckets)
	}
}

func TestClassify(t *testing.T) {
	classifier := NewPathClassifier()

	tests := []struct {
		name      string
		method    string
		path      string
		wantRoute RouteType
	}{
		{"kibana index", http.MethodGet, "/.kibana_7.10.1/_doc/abc", RouteSavedObject},
		{"kibana task manager", http.MethodGet, "/.kibana_task_manager/_doc/xyz", RouteSavedObject},
		{"saved objects API", http.MethodGet, "/api/saved_objects/_find", RouteSavedObject},
		{"saved objects export", http.MethodPost, "/api/saved_objects/_export", RouteSavedObject},
		{"security endpoint", http.MethodGet, "/_security/_authenticate", RouteSecurity},
		{"search request", http.MethodPost, "/logs-*/_search", RouteLogQuery},
		{"msearch request", http.MethodPost, "/logs-*/_msearch", RouteLogQuery},
		{"search with index", http.MethodPost, "/my-index/_search", RouteLogQuery},
		{"search GET is not log query", http.MethodGet, "/logs-*/_search", RouteDefault},
		{"cluster health", http.MethodGet, "/_cluster/health", RouteMetadata},
		{"cluster settings", http.MethodGet, "/_cluster/settings", RouteMetadata},
		{"cluster health with trailing slash", http.MethodGet, "/_cluster/health/", RouteMetadata},
		{"nodes info", http.MethodGet, "/_nodes", RouteMetadata},
		{"nodes stats", http.MethodGet, "/_nodes/_stats", RouteMetadata},
		{"mapping", http.MethodGet, "/_mapping", RouteMetadata},
		{"field caps", http.MethodGet, "/_field_caps", RouteMetadata},
		{"cat indices", http.MethodGet, "/_cat/indices", RouteMetadata},
		{"aliases is saved-object op", http.MethodPost, "/_aliases", RouteSavedObject},
		{"root pit search is saved-object op", http.MethodPost, "/_search", RouteSavedObject},
		{"reindex is saved-object op", http.MethodPost, "/_reindex", RouteSavedObject},
		{"tasks is saved-object op", http.MethodGet, "/_tasks/abc", RouteSavedObject},
		{"pit is saved-object op", http.MethodDelete, "/_pit", RouteSavedObject},
		{"indexed search is still log query", http.MethodPost, "/logs/_search", RouteLogQuery},
		{"unknown path", http.MethodGet, "/_nonexistent", RouteDefault},
		{"root path", http.MethodGet, "/", RouteMetadata},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(tt.method, tt.path, nil)
			got := classifier.Classify(req)
			if got != tt.wantRoute {
				t.Errorf("Classify(%s %s) = %v, want %v", tt.method, tt.path, got, tt.wantRoute)
			}
		})
	}
}

func TestProxy_RoutesSavedObjectToBolt(t *testing.T) {
	p, _ := newTestProxy(t)

	// First PUT so GET can find it.
	putReq := httptest.NewRequest(http.MethodPut, "/.kibana/_doc/test", strings.NewReader(`{"type":"dashboard"}`))
	p.ServeHTTP(httptest.NewRecorder(), putReq)

	req := httptest.NewRequest(http.MethodGet, "/.kibana/_doc/test", nil)
	rec := httptest.NewRecorder()
	p.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	if !strings.Contains(rec.Body.String(), `"found"`) {
		t.Errorf("body = %q, want saved-object response", rec.Body.String())
	}
}

func TestProxy_RejectsEmptySearchBody(t *testing.T) {
	p, _ := newTestProxy(t)

	req := httptest.NewRequest(http.MethodPost, "/logs-*/_search", nil)
	rec := httptest.NewRecorder()
	p.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusBadRequest)
	}
}

func TestProxy_RejectsMalformedMSearch(t *testing.T) {
	p, _ := newTestProxy(t)

	body := `{"index":"logs-*"}`
	req := httptest.NewRequest(http.MethodPost, "/logs-*/_msearch", strings.NewReader(body))
	rec := httptest.NewRecorder()
	p.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusBadRequest)
	}
}

func TestParseNDJSON(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		wantLen int
		wantErr bool
	}{
		{"valid paired lines", `{"index":"logs-*"}` + "\n" + `{"query":{"match_all":{}}}` + "\n", 2, false},
		{"empty body", "", 0, true},
		{"odd number of lines", `{"index":"logs-*"}` + "\n" + `{"query":{}}` + "\n" + `{"index":"other"}` + "\n", 3, true},
		{"invalid JSON line", "not-json\n" + `{"query":{}}` + "\n", 0, true},
		{"skips blank lines", "\n" + `{"index":"logs-*"}` + "\n\n" + `{"query":{}}` + "\n\n", 2, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			lines, err := parseNDJSON([]byte(tt.input))
			if tt.wantErr {
				if err == nil {
					t.Error("expected error, got nil")
				}
			} else {
				if err != nil {
					t.Errorf("unexpected error: %v", err)
				}
				if len(lines) != tt.wantLen {
					t.Errorf("got %d lines, want %d", len(lines), tt.wantLen)
				}
			}
		})
	}
}

func TestMetadata_ClusterHealth(t *testing.T) {
	p, _ := newTestProxy(t)

	req := httptest.NewRequest(http.MethodGet, "/_cluster/health", nil)
	rec := httptest.NewRecorder()
	p.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	var resp map[string]any
	if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if resp["status"] != "green" {
		t.Errorf("cluster status = %v, want green", resp["status"])
	}
}

func TestMetadata_FieldCaps(t *testing.T) {
	p, _ := newTestProxy(t)

	req := httptest.NewRequest(http.MethodGet, "/_field_caps", nil)
	rec := httptest.NewRecorder()
	p.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
}

func TestMSearch_ReturnsESResponsesEnvelope(t *testing.T) {
	p, _ := newTestProxy(t)

	// Two _msearch pairs. The ES _msearch contract is a SINGLE JSON document
	// {"responses":[{...},{...}]} with one entry per pair — never
	// newline-delimited responses. Kibana/ES clients parse the whole body as one
	// object and read .responses[]; NDJSON breaks that.
	body := `{"index":"logs-*"}` + "\n" + `{"query":{"match_all":{}}}` + "\n" +
		`{"index":"logs-*"}` + "\n" + `{"query":{"match_all":{}}}` + "\n"
	req := httptest.NewRequest(http.MethodPost, "/logs-*/_msearch", strings.NewReader(body))
	rec := httptest.NewRecorder()
	p.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Errorf("content-type = %q, want application/json", ct)
	}

	var got struct {
		Responses []struct {
			Hits struct {
				Total struct {
					Value int `json:"value"`
				} `json:"total"`
			} `json:"hits"`
		} `json:"responses"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("body is not a single JSON object (responses envelope missing): %v\nbody=%q", err, rec.Body.String())
	}
	if len(got.Responses) != 2 {
		t.Errorf("responses length = %d, want 2 (one entry per _msearch pair)", len(got.Responses))
	}
}

// TestProxy_ESQLQueryRejectedGracefully verifies unsupported ES|QL clauses
// (DROP here) are rejected with a typed unsupported_feature 400, so Kibana's
// Discover ES|QL mode surfaces a clean error instead of a parse crash.
func TestProxy_ESQLQueryRejectedGracefully(t *testing.T) {
	p, _ := newTestProxy(t)

	for _, path := range []string{"/_query", "/_query/async"} {
		req := httptest.NewRequest(http.MethodPost, path,
			strings.NewReader(`{"query":"FROM logs | DROP service"}`))
		rec := httptest.NewRecorder()
		p.ServeHTTP(rec, req)

		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%s: status = %d, want 400 (typed unsupported_feature)", path, rec.Code)
		}
		var resp struct {
			Error struct {
				Type string `json:"type"`
			} `json:"error"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("%s: decode: %v (%s)", path, err, rec.Body.String())
		}
		if resp.Error.Type != "unsupported_feature" {
			t.Errorf("%s: error.type = %q, want unsupported_feature", path, resp.Error.Type)
		}
	}
}

// TestProxy_ESQLFromLimitReturnsRows verifies the supported ES|QL subset
// (FROM <index> | LIMIT n) returns an ES|QL {columns, values} table with one
// row per VictoriaLogs hit and @timestamp (from _time) as a datetime column.
func TestProxy_ESQLFromLimitReturnsRows(t *testing.T) {
	vl := &sizeVL{hits: []string{
		`{"_time":"2026-07-31T01:00:00Z","service":"checkout","log_type":"istio"}`,
		`{"_time":"2026-07-31T01:00:01Z","service":"payment","log_type":"application"}`,
	}, count: "2"}
	p := newSearchProxy(vl)

	req := httptest.NewRequest(http.MethodPost, "/_query",
		strings.NewReader(`{"query":"FROM logs | LIMIT 10"}`))
	rec := httptest.NewRecorder()
	p.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Columns []map[string]string `json:"columns"`
		Values  [][]any             `json:"values"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode: %v (%s)", err, rec.Body.String())
	}
	if len(resp.Values) != 2 {
		t.Errorf("values rows = %d, want 2", len(resp.Values))
	}
	names := make([]string, 0, len(resp.Columns))
	for _, c := range resp.Columns {
		names = append(names, c["name"])
	}
	if !contains(names, "@timestamp") {
		t.Errorf("columns missing @timestamp: %v", names)
	}
	for _, c := range resp.Columns {
		if c["name"] == "@timestamp" && c["type"] != "datetime" {
			t.Errorf("@timestamp type = %q, want datetime", c["type"])
		}
	}
}

// TestProxy_ESQLStatsTranslation verifies the ES|QL STATS clause translates to a
// VictoriaLogs stats pipeline (count + metric, grouped) and is executed.
func TestProxy_ESQLStatsTranslation(t *testing.T) {
	vl := &recordingVL{}
	p := newSearchProxy(vl)

	body, _ := json.Marshal(map[string]string{"query": "FROM logs | STATS c = count(*), avg_lat = avg(latency_ms) BY service"})
	req := httptest.NewRequest(http.MethodPost, "/_query", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	p.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	got := strings.Join(vlQueries(vl), " ")
	for _, want := range []string{"stats by (service)", "count() as c", "avg(latency_ms) as avg_lat"} {
		if !strings.Contains(got, want) {
			t.Errorf("STATS translation missing %q in VL query: %s", want, got)
		}
	}
}

// TestProxy_ESQLSortTranslation verifies ES|QL SORT translates to a VL sort-by.
func TestProxy_ESQLSortTranslation(t *testing.T) {
	vl := &recordingVL{}
	p := newSearchProxy(vl)

	body, _ := json.Marshal(map[string]string{"query": "FROM logs | SORT response_code DESC | LIMIT 10"})
	req := httptest.NewRequest(http.MethodPost, "/_query", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	p.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	got := strings.Join(vlQueries(vl), " ")
	if !strings.Contains(got, "sort by (response_code desc)") {
		t.Errorf("SORT translation missing 'sort by (response_code desc)' in VL query: %s", got)
	}
}

// TestProxy_ESQLLikeTranslation verifies ES|QL LIKE maps to a LogsQL regex.
func TestProxy_ESQLLikeTranslation(t *testing.T) {
	vl := &recordingVL{}
	p := newSearchProxy(vl)

	body, _ := json.Marshal(map[string]string{"query": `FROM logs | WHERE service LIKE "check%" | LIMIT 5`})
	req := httptest.NewRequest(http.MethodPost, "/_query", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	p.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	got := strings.Join(vlQueries(vl), " ")
	if !strings.Contains(got, `service:~"check.*"`) {
		t.Errorf("LIKE translation missing service:~\"check.*\": %s", got)
	}
}

// TestProxy_ESQLInTranslation verifies ES|QL IN maps to a LogsQL in(...) set.
func TestProxy_ESQLInTranslation(t *testing.T) {
	vl := &recordingVL{}
	p := newSearchProxy(vl)

	body, _ := json.Marshal(map[string]string{"query": `FROM logs | WHERE service IN ("checkout", "payment") | LIMIT 5`})
	req := httptest.NewRequest(http.MethodPost, "/_query", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	p.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	got := strings.Join(vlQueries(vl), " ")
	if !strings.Contains(got, `service:in("checkout", "payment")`) {
		t.Errorf("IN translation missing service:in(\"checkout\", \"payment\"): %s", got)
	}
}

// TestProxy_ESQLEvalTranslation verifies an EVAL clause adds a computed column.
func TestProxy_ESQLEvalTranslation(t *testing.T) {
	vl := &recordingVL{}
	p := newSearchProxy(vl)

	body, _ := json.Marshal(map[string]string{"query": "FROM logs | EVAL latency_s = latency_ms / 1000 | LIMIT 5"})
	req := httptest.NewRequest(http.MethodPost, "/_query", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	p.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Columns []map[string]any `json:"columns"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	names := make([]string, 0, len(resp.Columns))
	for _, c := range resp.Columns {
		names = append(names, c["name"].(string))
	}
	if !contains(names, "latency_s") {
		t.Errorf("EVAL column latency_s missing: %v", names)
	}
}

// TestESQLEvalComputes verifies the EVAL expression evaluator (arithmetic,
// precedence, missing-field -> nil).
func TestESQLEvalComputes(t *testing.T) {
	ev, err := parseESQLEval("dbl = latency_ms * 2 + 1")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if got := ev.expr.eval(map[string]any{"latency_ms": float64(21)}); got != float64(43) {
		t.Errorf("eval = %v, want 43", got)
	}
	if got := ev.expr.eval(map[string]any{}); got != nil {
		t.Errorf("missing field -> %v, want nil", got)
	}
	if got := ev.expr.eval(map[string]any{"latency_ms": "21"}); got != float64(43) {
		t.Errorf("string-numeric field -> %v, want 43", got)
	}
}

// TestProxy_ESQLKeepProjection verifies KEEP restricts (and reorders) columns.
func TestProxy_ESQLKeepProjection(t *testing.T) {
	vl := &recordingVL{}
	p := newSearchProxy(vl)

	body, _ := json.Marshal(map[string]string{"query": "FROM logs | KEEP service, @timestamp | LIMIT 5"})
	req := httptest.NewRequest(http.MethodPost, "/_query", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	p.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Columns []map[string]any `json:"columns"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	names := make([]string, 0, len(resp.Columns))
	for _, c := range resp.Columns {
		names = append(names, c["name"].(string))
	}
	if len(names) != 2 || names[0] != "service" || names[1] != "@timestamp" {
		t.Errorf("KEEP projection columns = %v, want [service @timestamp]", names)
	}
}

func contains(s []string, v string) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}

// TestProxy_ESQLWhereTranslation verifies the ES|QL WHERE subset (==, !=,
// comparisons, AND/OR/NOT) translates to LogsQL and is applied to the VL query.
func TestProxy_ESQLWhereTranslation(t *testing.T) {
	vl := &recordingVL{}
	p := newSearchProxy(vl)

	body := `{"query":"FROM logs | WHERE service == \"checkout\" AND response_code >= 500 OR level != \"info\" | LIMIT 5"}`
	req := httptest.NewRequest(http.MethodPost, "/_query", strings.NewReader(body))
	rec := httptest.NewRecorder()
	p.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	got := strings.Join(vlQueries(vl), " ")
	for _, want := range []string{`service:"checkout"`, "response_code:>=500", `level:"info"`} {
		if !strings.Contains(got, want) {
			t.Errorf("WHERE translation missing %q in VL query: %s", want, got)
		}
	}
}

// TestProxy_ESQLWhereUnsupported verifies unsupported WHERE features (LIKE,
// parentheses, IN) are rejected with a typed unsupported_feature.
func TestProxy_ESQLWhereUnsupported(t *testing.T) {
	vl := &recordingVL{}
	p := newSearchProxy(vl)

	for _, q := range []string{
		`FROM logs | WHERE length(service) > 3`,
		`FROM logs | WHERE (service == "checkout")`,
	} {
		body, _ := json.Marshal(map[string]string{"query": q})
		req := httptest.NewRequest(http.MethodPost, "/_query", bytes.NewReader(body))
		rec := httptest.NewRecorder()
		p.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s: status = %d, want 400", q, rec.Code)
		}
	}
}

// TestProxy_IndexCreateStubAcknowledged verifies bare PUT /{index} (index
// creation) for non-saved-object indices is acknowledged — ES returns
// {acknowledged, shards_acknowledged, index}. This clears Kibana's non-fatal
// boot warnings for plugin indices (.apm-agent-configuration, .asset-criticality-*).
func TestProxy_IndexCreateStubAcknowledged(t *testing.T) {
	p, _ := newTestProxy(t)

	for _, idx := range []string{"/.apm-agent-configuration", "/my-index"} {
		req := httptest.NewRequest(http.MethodPut, idx, nil)
		rec := httptest.NewRecorder()
		p.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("PUT %s: status = %d, want 200 (acknowledged)", idx, rec.Code)
		}
		var resp struct {
			Acknowledged       bool   `json:"acknowledged"`
			ShardsAcknowledged bool   `json:"shards_acknowledged"`
			Index              string `json:"index"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("PUT %s: decode: %v (%s)", idx, err, rec.Body.String())
		}
		want := strings.TrimPrefix(idx, "/")
		if !resp.Acknowledged || !resp.ShardsAcknowledged || resp.Index != want {
			t.Errorf("PUT %s: body = %s, want acknowledged+shards_acknowledged+index=%s", idx, rec.Body.String(), want)
		}
	}

	// Non-PUT bare paths still 404; index-scoped PUT ops are not mistaken for creation.
	req := httptest.NewRequest(http.MethodGet, "/totally-unknown-idx", nil)
	rec := httptest.NewRecorder()
	p.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Errorf("GET unknown index: status = %d, want 404", rec.Code)
	}
}

// TestProxy_IndexWriteByQueryOpsStubbed verifies POST /{index}/_update_by_query
// and /_delete_by_query on non-saved-object indices are acknowledged as no-ops —
// VL-backed indices aren't ES-mutable, and this keeps plugin migration tasks
// (e.g. the asset-criticality Security migration) from erroring on boot.
func TestProxy_IndexWriteByQueryOpsStubbed(t *testing.T) {
	p, _ := newTestProxy(t)

	for _, c := range []struct{ path, key string }{
		{"/my-index/_update_by_query", "updated"},
		{"/.asset-criticality.asset-criticality-0_1/_update_by_query", "updated"},
		{"/my-index/_delete_by_query", "deleted"},
	} {
		req := httptest.NewRequest(http.MethodPost, c.path, strings.NewReader(`{"query":{"match_all":{}}}`))
		rec := httptest.NewRecorder()
		p.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: status = %d, want 200 (no-op ack)", c.path, rec.Code)
		}
		var resp map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("%s: decode: %v (%s)", c.path, err, rec.Body.String())
		}
		if v, _ := resp[c.key].(float64); v != 0 {
			t.Errorf("%s: %s = %v, want 0 (no-op)", c.path, c.key, resp[c.key])
		}
	}
}

// TestProxy_IndexSettingsUpdateAcknowledged verifies PUT /{index}/_settings on
// a non-saved-object index is acknowledged — the eventLog plugin sets its
// indices hidden at boot via this op, and acking it clears the noise.
func TestProxy_IndexSettingsUpdateAcknowledged(t *testing.T) {
	p, _ := newTestProxy(t)

	for _, idx := range []string{"/error/_settings", "/status/_settings"} {
		req := httptest.NewRequest(http.MethodPut, idx, strings.NewReader(`{"index":{"hidden":true}}`))
		rec := httptest.NewRecorder()
		p.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("PUT %s: status = %d, want 200 (acknowledged)", idx, rec.Code)
		}
		var resp struct {
			Acknowledged bool `json:"acknowledged"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("PUT %s: decode: %v (%s)", idx, err, rec.Body.String())
		}
		if !resp.Acknowledged {
			t.Errorf("PUT %s: body = %s, want acknowledged", idx, rec.Body.String())
		}
	}
}

func TestProxy_SearchReturnsESFormat(t *testing.T) {
	p, _ := newTestProxy(t)

	body := `{"query":{"match_all":{}}}`
	req := httptest.NewRequest(http.MethodPost, "/logs-*/_search", strings.NewReader(body))
	rec := httptest.NewRecorder()
	p.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}

	var resp map[string]any
	if err := json.NewDecoder(bytes.NewReader(rec.Body.Bytes())).Decode(&resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	hits, ok := resp["hits"].(map[string]any)
	if !ok {
		t.Fatal("response missing hits object")
	}
	total, ok := hits["total"].(map[string]any)
	if !ok {
		t.Fatal("hits missing total object")
	}
	if total["value"] != float64(0) {
		t.Errorf("total.value = %v, want 0", total["value"])
	}
}

func TestProxy_SearchFormatsNestedDashboardAggregations(t *testing.T) {
	vl := &recordingVL{}
	p := New(Options{
		VL:         vl,
		Translator: query.New(),
		Logger:     slog.New(slog.NewTextHandler(io.Discard, nil)),
	})

	body := `{
		"query": {"bool": {"filter": [{"term": {"log_type": "istio"}}], "must_not": [{"term": {"response_code": 404}}]}},
		"aggs": {
			"timeseries": {
				"date_histogram": {"field": "@timestamp", "fixed_interval": "1h"},
				"aggs": {
					"by_service": {"terms": {"field": "service", "size": 3}}
				}
			}
		}
	}`
	req := httptest.NewRequest(http.MethodPost, "/logs/_search", strings.NewReader(body))
	rec := httptest.NewRecorder()
	p.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d: %s", rec.Code, http.StatusOK, rec.Body.String())
	}
	if len(vl.queries) != 4 {
		t.Fatalf("VL queries = %v, want main search + count + one aggregation query per bucket node", vl.queries)
	}
	wantCount := `log_type:istio AND NOT response_code:404 | stats count() as count`
	if vl.queries[1] != wantCount {
		t.Fatalf("count query = %q, want %q", vl.queries[1], wantCount)
	}
	wantTop := `log_type:istio AND NOT response_code:404 | stats by (_time:1h) count() as count`
	if vl.queries[2] != wantTop {
		t.Fatalf("date_histogram query = %q, want %q", vl.queries[2], wantTop)
	}
	wantNested := `log_type:istio AND NOT response_code:404 | stats by (_time:1h, service) count() as count`
	if vl.queries[3] != wantNested {
		t.Fatalf("nested terms query = %q, want %q", vl.queries[3], wantNested)
	}

	var resp struct {
		Aggregations map[string]struct {
			Buckets []struct {
				KeyAsString string `json:"key_as_string"`
				DocCount    int64  `json:"doc_count"`
				ByService   struct {
					Buckets []struct {
						Key      string `json:"key"`
						DocCount int64  `json:"doc_count"`
					} `json:"buckets"`
				} `json:"by_service"`
			} `json:"buckets"`
		} `json:"aggregations"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode: %v (%s)", err, rec.Body.String())
	}
	buckets := resp.Aggregations["timeseries"].Buckets
	if len(buckets) != 1 || buckets[0].KeyAsString != "2026-06-26T01:00:00.000Z" || buckets[0].DocCount != 6 {
		t.Fatalf("timeseries buckets = %+v, want one 01:00 bucket with doc_count 6", buckets)
	}
	child := buckets[0].ByService.Buckets
	if len(child) != 2 || child[0].Key != "checkout" || child[0].DocCount != 4 || child[1].Key != "payment" || child[1].DocCount != 2 {
		t.Fatalf("nested service buckets = %+v, want checkout=4 payment=2", child)
	}
}

// sizeVL serves a configurable set of hit lines (truncated to the requested
// limit) and a single count row, letting tests assert size/total behavior.
type sizeVL struct {
	hits    []string
	count   string
	queries []string
	limits  []int
}

func (m *sizeVL) Query(_ context.Context, logsql string, _, _ time.Time, limit int) (io.ReadCloser, error) {
	m.queries = append(m.queries, logsql)
	m.limits = append(m.limits, limit)
	if strings.Contains(logsql, "count() as count") {
		return io.NopCloser(strings.NewReader(`{"count":` + m.count + `}` + "\n")), nil
	}
	n := len(m.hits)
	if limit > 0 && limit < n {
		n = limit
	}
	return io.NopCloser(strings.NewReader(strings.Join(m.hits[:n], "\n") + "\n")), nil
}

func newSearchProxy(vl LogQuerier) *Proxy {
	return New(Options{
		VL:         vl,
		Translator: query.New(),
		Logger:     slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
}

func TestExecuteSearch_RespectsSizeAndReportsAccurateTotal(t *testing.T) {
	hits := make([]string, 5)
	for i := range hits {
		hits[i] = `{"_time":"2026-07-03T01:00:0` + strconv.Itoa(i) + `Z","service":"checkout"}`
	}
	vl := &sizeVL{hits: hits, count: "99"}
	p := newSearchProxy(vl)

	body := []byte(`{"size":2,"query":{"term":{"service":"checkout"}}}`)
	out := p.executeSearch(httptest.NewRequest(http.MethodPost, "/logs/_search", bytes.NewReader(body)), body, "logs")

	if out.status != http.StatusOK {
		t.Fatalf("status = %d, msg = %s", out.status, out.msg)
	}
	if got := len(out.resp.Hits.Hits); got != 2 {
		t.Errorf("hits = %d, want 2 (size)", got)
	}
	if got := out.resp.Hits.Total.Value; got != 99 {
		t.Errorf("total = %d, want 99 (from count query)", got)
	}
}

func TestExecuteSearch_TrackTotalHitsFalseSkipsCountQuery(t *testing.T) {
	hits := make([]string, 3)
	for i := range hits {
		hits[i] = `{"_time":"2026-07-03T01:00:0` + strconv.Itoa(i) + `Z","service":"checkout"}`
	}
	vl := &sizeVL{hits: hits, count: "99"}
	p := newSearchProxy(vl)

	body := []byte(`{"track_total_hits":false,"query":{"match_all":{}}}`)
	out := p.executeSearch(httptest.NewRequest(http.MethodPost, "/logs/_search", bytes.NewReader(body)), body, "logs")

	if out.status != http.StatusOK {
		t.Fatalf("status = %d, msg = %s", out.status, out.msg)
	}
	// Default size (10) >= 3 available hits, so all 3 are returned.
	if got := len(out.resp.Hits.Hits); got != 3 {
		t.Errorf("hits = %d, want 3", got)
	}
	// No count query ran: total falls back to the fetched hit count.
	if got := out.resp.Hits.Total.Value; got != 3 {
		t.Errorf("total = %d, want 3 (no count query)", got)
	}
	for _, q := range vlQueries(vl) {
		if strings.Contains(q, "count() as count") {
			t.Errorf("count query should not run when track_total_hits=false, got %q", q)
		}
	}
}

func TestExecuteSearch_SizeZeroFetchesNoHits(t *testing.T) {
	vl := &sizeVL{hits: []string{`{"_time":"2026-07-03T01:00:00Z"}`}, count: "7"}
	p := newSearchProxy(vl)

	body := []byte(`{"size":0,"query":{"match_all":{}}}`)
	out := p.executeSearch(httptest.NewRequest(http.MethodPost, "/logs/_search", bytes.NewReader(body)), body, "logs")

	if out.status != http.StatusOK {
		t.Fatalf("status = %d, msg = %s", out.status, out.msg)
	}
	if got := len(out.resp.Hits.Hits); got != 0 {
		t.Errorf("hits = %d, want 0 (size:0 aggs/count-only)", got)
	}
	if got := out.resp.Hits.Total.Value; got != 7 {
		t.Errorf("total = %d, want 7 (count still reported)", got)
	}
}

func TestExecuteSearch_MissingQueryDefaultsToMatchAll(t *testing.T) {
	vl := &sizeVL{hits: []string{`{"_time":"2026-07-03T01:00:00Z"}`}, count: "0"}
	p := newSearchProxy(vl)

	// ES treats a body with no "query" as match_all; the adapter must not reject it as 400.
	body := []byte(`{"size":0,"track_total_hits":false}`)
	out := p.executeSearch(httptest.NewRequest(http.MethodPost, "/logs/_search", bytes.NewReader(body)), body, "logs")

	if out.status != http.StatusOK {
		t.Fatalf("status = %d, want 200 (missing query is match_all), msg = %s", out.status, out.msg)
	}
	if out.logsql != "*" {
		t.Errorf("logsql = %q, want *", out.logsql)
	}
}

// vlQueries returns the recorded queries for a *recordingVL or *sizeVL, so tests
// can assert which pipelines ran.
func vlQueries(vl LogQuerier) []string {
	switch v := vl.(type) {
	case *recordingVL:
		return v.queries
	case *sizeVL:
		return v.queries
	}
	return nil
}

// TestExecuteSearch_TopLevelTopHits verifies a single top-level top_hits
// aggregation fetches the top N docs from VictoriaLogs (sorted) and returns
// them under aggregations.<name>.hits, matching the ES top_hits shape.
func TestExecuteSearch_TopLevelTopHits(t *testing.T) {
	vl := &sizeVL{hits: []string{
		`{"_time":"2026-07-31T01:00:00Z","service":"a","_msg":"first"}`,
		`{"_time":"2026-07-31T01:00:01Z","service":"b","_msg":"second"}`,
		`{"_time":"2026-07-31T01:00:02Z","service":"c","_msg":"third"}`,
	}, count: "3"}
	p := newSearchProxy(vl)

	body := []byte(`{"size":0,"aggs":{"top":{"top_hits":{"size":2,"sort":[{"@timestamp":"desc"}]}}}}`)
	out := p.executeSearch(httptest.NewRequest(http.MethodPost, "/logs/_search", bytes.NewReader(body)), body, "logs")

	if out.status != http.StatusOK {
		t.Fatalf("status = %d, msg = %s", out.status, out.msg)
	}
	top, ok := out.resp.Aggs["top"].(map[string]any)
	if !ok {
		t.Fatalf("aggregations.top missing: %v", out.resp.Aggs)
	}
	th, ok := top["hits"].(response.ESHits)
	if !ok {
		t.Fatalf("top.hits wrong type: %T", top["hits"])
	}
	if len(th.Hits) != 2 {
		t.Errorf("top_hits returned %d docs, want 2 (size)", len(th.Hits))
	}
	got := strings.Join(vlQueries(vl), " ")
	if !strings.Contains(got, "sort by (_time desc)") || !strings.Contains(got, "limit 2") {
		t.Errorf("VL query = %q, want sort by (_time desc) ... limit 2", got)
	}
}

// TestExecuteSearch_NestedTopHitsInTerms verifies a top_hits nested under a
// terms bucket fetches the top-N docs per bucket key.
func TestExecuteSearch_NestedTopHitsInTerms(t *testing.T) {
	vl := &recordingVL{}
	p := newSearchProxy(vl)

	body := []byte(`{"size":0,"aggs":{"by_svc":{"terms":{"field":"service"},"aggs":{"top":{"top_hits":{"size":1,"sort":[{"@timestamp":"desc"}]}}}}}}`)
	out := p.executeSearch(httptest.NewRequest(http.MethodPost, "/logs/_search", bytes.NewReader(body)), body, "logs")

	if out.status != http.StatusOK {
		t.Fatalf("status = %d, msg = %s", out.status, out.msg)
	}
	bySvc, ok := out.resp.Aggs["by_svc"].(response.ESAggBuckets)
	if !ok {
		t.Fatalf("by_svc buckets missing: %v", out.resp.Aggs)
	}
	if len(bySvc.Buckets) != 2 {
		t.Fatalf("buckets = %d, want 2 (checkout, payment)", len(bySvc.Buckets))
	}
	for _, b := range bySvc.Buckets {
		top, ok := b.Aggs["top"].(map[string]any)
		if !ok {
			t.Errorf("bucket %v: missing top_hits", b.Key)
			continue
		}
		hits, _ := top["hits"].(response.ESHits)
		if len(hits.Hits) != 1 {
			t.Errorf("bucket %v: top_hits docs = %d, want 1", b.Key, len(hits.Hits))
		}
	}
	got := strings.Join(vlQueries(vl), " ")
	if !strings.Contains(got, `service:"checkout"`) || !strings.Contains(got, `service:"payment"`) {
		t.Errorf("per-bucket top_hits filters missing: %s", got)
	}
}

func TestProxy_DefaultRouteReturns404(t *testing.T) {
	p, _ := newTestProxy(t)

	req := httptest.NewRequest(http.MethodGet, "/unknown-path", nil)
	rec := httptest.NewRecorder()
	p.ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404", rec.Code)
	}
}

func TestRouteType_String(t *testing.T) {
	tests := []struct {
		r    RouteType
		want string
	}{
		{RouteSavedObject, "saved_object"},
		{RouteLogQuery, "log_query"},
		{RouteMetadata, "metadata"},
		{RouteSecurity, "security"},
		{RouteDefault, "default"},
		{RouteType(99), "unknown"},
	}
	for _, tt := range tests {
		if got := tt.r.String(); got != tt.want {
			t.Errorf("RouteType(%d).String() = %q, want %q", tt.r, got, tt.want)
		}
	}
}

func TestIsMSearch(t *testing.T) {
	if !isMSearch("/logs-*/_msearch") {
		t.Error("expected /logs-*/_msearch to be msearch")
	}
	if isMSearch("/logs-*/_search") {
		t.Error("expected /logs-*/_search to not be msearch")
	}
}

func TestProxy_NilMetricsNoPanic(t *testing.T) {
	store, err := savedobjects.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	p := New(Options{
		VL:           backend.NewVL("http://localhost:9428"),
		Translator:   query.New(),
		Metadata:     metadata.NewRegistry(metadata.RegistryConfig{}),
		Logger:       slog.Default(),
		SavedObjects: savedobjects.NewHandler(store),
	})

	req := httptest.NewRequest(http.MethodGet, "/_cluster/health", nil)
	rec := httptest.NewRecorder()
	p.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusOK)
	}
}

// Metrics instrumentation tests

func TestProxy_MetricsActiveConnections(t *testing.T) {
	p, m := newTestProxy(t)

	req := httptest.NewRequest(http.MethodGet, "/_cluster/health", nil)
	p.ServeHTTP(httptest.NewRecorder(), req)

	if v := testutil.ToFloat64(m.ActiveConnections); v != 0 {
		t.Errorf("ActiveConnections after request = %v, want 0", v)
	}
}

func TestProxy_MetricsRequestsTotalByRoute(t *testing.T) {
	p, m := newTestProxy(t)

	for _, tt := range []struct{ path, method, body string }{
		{"/.kibana/_doc/test", http.MethodGet, ""},
		{"/_cluster/health", http.MethodGet, ""},
		{"/logs-*/_search", http.MethodPost, `{"query":{"match_all":{}}}`},
		{"/unknown", http.MethodGet, ""},
	} {
		req := httptest.NewRequest(tt.method, tt.path, strings.NewReader(tt.body))
		p.ServeHTTP(httptest.NewRecorder(), req)
	}

	for _, tc := range []struct {
		label string
		want  float64
	}{
		{"saved_object", 1}, {"metadata", 1}, {"log_query", 1}, {"default", 1},
	} {
		if v := testutil.ToFloat64(m.RequestsTotal.WithLabelValues(tc.label)); v != tc.want {
			t.Errorf("RequestsTotal(%s) = %v, want %v", tc.label, v, tc.want)
		}
	}
}

func TestProxy_MetricsBackendRequests(t *testing.T) {
	p, m := newTestProxy(t)

	p.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/logs-*/_search", strings.NewReader(`{"query":{"match_all":{}}}`)))

	if v := testutil.ToFloat64(m.BackendRequestsTotal.WithLabelValues("vl")); v != 1 {
		t.Errorf("BackendRequestsTotal(vl) = %v, want 1", v)
	}
}

func TestProxy_MetricsRequestDuration(t *testing.T) {
	p, m := newTestProxy(t)

	p.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/_cluster/health", nil))

	if count := testutil.CollectAndCount(m.RequestDuration); count == 0 {
		t.Error("expected RequestDuration to be collected after request")
	}
}

func TestProxy_MetricsTranslationDuration(t *testing.T) {
	p, m := newTestProxy(t)

	p.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/logs-*/_search", strings.NewReader(`{"query":{"match_all":{}}}`)))

	if count := testutil.CollectAndCount(m.TranslationDuration); count == 0 {
		t.Error("expected TranslationDuration to be collected after search")
	}
}

func TestProxy_MetricsTranslationErrorsOnBadMSearch(t *testing.T) {
	p, m := newTestProxy(t)

	p.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/logs-*/_msearch", strings.NewReader(`{"index":"logs-*"}`)))

	if v := testutil.ToFloat64(m.TranslationErrors.WithLabelValues("parse")); v != 1 {
		t.Errorf("TranslationErrors(parse) = %v, want 1", v)
	}
}

func TestHealthReady(t *testing.T) {
	vlUp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer vlUp.Close()
	vlDown := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer vlDown.Close()

	tests := []struct {
		name       string
		vlURL      string
		gateActive bool
		wantStatus int
	}{
		{"healthy", vlUp.URL, false, http.StatusOK},
		{"vl down", vlDown.URL, false, http.StatusServiceUnavailable},
		{"shutting down", vlUp.URL, true, http.StatusServiceUnavailable},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gate := &ShutdownGate{}
			if tt.gateActive {
				gate.Begin()
			}
			r := chi.NewRouter()
			vlURL := tt.vlURL
			RegisterHealth(r, nil, &vlURL, gate)
			req := httptest.NewRequest(http.MethodGet, "/health/ready", nil)
			rr := httptest.NewRecorder()
			r.ServeHTTP(rr, req)
			if rr.Code != tt.wantStatus {
				t.Fatalf("status=%d want %d", rr.Code, tt.wantStatus)
			}
		})
	}
}

// --- logger / middleware / openapi / shutdown / tenant / stream tests ---

func TestNewLogger(t *testing.T) {
	tests := []struct {
		name, level, format string
		wantLevel           slog.Level
		wantSubstr          string
	}{
		{"json info default", "info", "json", slog.LevelInfo, `"level":"INFO"`},
		{"text debug", "debug", "text", slog.LevelDebug, "level=DEBUG"},
		{"unknown level falls back to info", "verbose", "json", slog.LevelInfo, `"level":"INFO"`},
		{"unknown format falls back to json", "warn", "yaml", slog.LevelWarn, `"level":"WARN"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			buf := &bytes.Buffer{}
			logger := NewLogger(buf, tt.level, tt.format)
			logger.Log(t.Context(), tt.wantLevel, "msg")
			if !strings.Contains(buf.String(), tt.wantSubstr) {
				t.Fatalf("output %q missing %q", buf.String(), tt.wantSubstr)
			}
		})
	}
}

func TestElasticProduct(t *testing.T) {
	h := ElasticProduct(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/", nil))
	if got := rr.Header().Get("X-Elastic-Product"); got != "Elasticsearch" {
		t.Errorf("X-Elastic-Product = %q, want %q", got, "Elasticsearch")
	}
}

func TestMiddleware(t *testing.T) {
	tests := []struct {
		name        string
		inboundRID  string
		wantLogPart string
	}{
		{"generates rid when missing", "", `"rid":"`},
		{"echoes inbound rid", "abc123", `"rid":"abc123"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			buf := &bytes.Buffer{}
			logger := slog.New(slog.NewJSONHandler(buf, nil))
			h := RequestID(AccessLog(logger)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusOK)
			})))
			req := httptest.NewRequest(http.MethodGet, "/x", nil)
			if tt.inboundRID != "" {
				req.Header.Set("X-Request-ID", tt.inboundRID)
			}
			rr := httptest.NewRecorder()
			h.ServeHTTP(rr, req)
			if rr.Header().Get("X-Request-ID") == "" {
				t.Fatal("response missing X-Request-ID")
			}
			if !strings.Contains(buf.String(), tt.wantLogPart) {
				t.Fatalf("log %q missing %q", buf.String(), tt.wantLogPart)
			}
		})
	}
}

// TestOpenAPIRoute serves the embedded spec and checks the response, plus a
// sync guard: every directly-registered admin route exists as a path entry in
// the spec so the two cannot silently drift apart.
func TestOpenAPIRoute(t *testing.T) {
	r := chi.NewRouter()
	RegisterOpenAPI(r)

	rr := httptest.NewRecorder()
	r.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/openapi.yaml", nil))

	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rr.Code)
	}
	if ct := rr.Header().Get("Content-Type"); ct != "application/yaml" {
		t.Errorf("content-type = %q, want application/yaml", ct)
	}
	body := rr.Body.String()
	if !strings.Contains(body, "openapi: 3.0.3") {
		t.Errorf("body does not contain the openapi version line: %q", body)
	}

	// Sync guard: each admin route registered directly on the router must be a
	// documented path in the spec.
	for _, admin := range []string{
		"/health:", "/health/ready:", "/metrics:", "/_savedobjects/backup:", "/openapi.yaml:",
	} {
		if !strings.Contains(body, admin) {
			t.Errorf("spec missing admin path %q (sync drift)", admin)
		}
	}
}

func TestServeDrainsBeforeReturning(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	gate := &ShutdownGate{}
	started := make(chan struct{})
	release := make(chan struct{})
	defer close(release)
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		close(started)
		<-release
		w.WriteHeader(http.StatusNoContent)
	})}
	draining := make(chan struct{})
	srv.RegisterOnShutdown(func() { close(draining) })
	done := make(chan error, 1)
	go func() { done <- Serve(ctx, srv, ln, gate) }()
	result := make(chan error, 1)
	go func() {
		resp, err := http.Get("http://" + ln.Addr().String())
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode != http.StatusNoContent {
				err = fmt.Errorf("response status %d", resp.StatusCode)
			}
		}
		result <- err
	}()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("request did not reach handler")
	}
	cancel()
	select {
	case <-draining:
	case <-time.After(2 * time.Second):
		t.Fatal("server did not start draining")
	}
	select {
	case err := <-done:
		t.Fatalf("Serve returned while request was active: %v", err)
	default:
	}
	release <- struct{}{}
	if err := <-result; err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil || !gate.Active() {
		t.Fatalf("shutdown returned %v, gate active = %v", err, gate.Active())
	}
}

// tenantVL records the tenant found in each query's context.
type tenantVL struct {
	tenants []tenant.Tenant
	present []bool
}

func (v *tenantVL) Query(ctx context.Context, _ string, _, _ time.Time, _ int) (io.ReadCloser, error) {
	t, ok := tenant.FromContext(ctx)
	v.tenants = append(v.tenants, t)
	v.present = append(v.present, ok)
	return io.NopCloser(strings.NewReader("")), nil
}

func TestLogQueryResolvesTenantFromIndex(t *testing.T) {
	vl := &tenantVL{}
	p := New(Options{
		VL:         vl,
		Translator: query.New(),
		Logger:     slog.New(slog.NewTextHandler(io.Discard, nil)),
		Tenants: tenant.NewResolver([]tenant.Rule{
			{Pattern: "team1-*", Tenant: tenant.Tenant{AccountID: 1, ProjectID: 10}},
		}),
	})

	req := httptest.NewRequest(http.MethodPost, "/team1-logs/_search", strings.NewReader(`{"query":{"match_all":{}}}`))
	rec := httptest.NewRecorder()
	p.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if len(vl.present) == 0 {
		t.Fatal("VL was never queried")
	}
	for i, ok := range vl.present {
		if !ok || vl.tenants[i].AccountID != 1 || vl.tenants[i].ProjectID != 10 {
			t.Errorf("query %d tenant = %+v (present=%v), want 1:10 on every VL call", i, vl.tenants[i], ok)
		}
	}
}

func TestLogQueryWithoutTenantRule(t *testing.T) {
	vl := &tenantVL{}
	p := New(Options{
		VL:         vl,
		Translator: query.New(),
		Logger:     slog.New(slog.NewTextHandler(io.Discard, nil)),
		Tenants: tenant.NewResolver([]tenant.Rule{
			{Pattern: "team1-*", Tenant: tenant.Tenant{AccountID: 1}},
		}),
	})

	req := httptest.NewRequest(http.MethodPost, "/other/_search", strings.NewReader(`{"query":{"match_all":{}}}`))
	rec := httptest.NewRecorder()
	p.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	for i, ok := range vl.present {
		if ok {
			t.Errorf("query %d carries tenant %+v, want none for unmatched index", i, vl.tenants[i])
		}
	}
}

// streamVL fakes VictoriaLogs for streaming tests: hit queries return three
// rows, count pipelines return 7, and every call records the limit it got.
type streamVL struct {
	limits []int
}

func (v *streamVL) Query(_ context.Context, logsql string, _, _ time.Time, limit int) (io.ReadCloser, error) {
	v.limits = append(v.limits, limit)
	if strings.Contains(logsql, "count() as count") {
		return io.NopCloser(strings.NewReader(`{"count":"7"}` + "\n")), nil
	}
	return io.NopCloser(strings.NewReader(
		`{"_time":"2026-06-26T01:00:00Z","service":"a"}` + "\n" +
			`{"_time":"2026-06-26T01:00:01Z","service":"b"}` + "\n" +
			`{"_time":"2026-06-26T01:00:02Z","service":"c"}` + "\n")), nil
}

func newStreamProxy(vl *streamVL, threshold int) *Proxy {
	return New(Options{
		VL:              vl,
		Translator:      query.New(),
		Metadata:        metadata.NewRegistry(metadata.RegistryConfig{}),
		Logger:          slog.Default(),
		StreamThreshold: threshold,
	})
}

func doSearch(t *testing.T, p *Proxy, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/logs/_search", strings.NewReader(body))
	rec := httptest.NewRecorder()
	p.ServeHTTP(rec, req)
	return rec
}

func TestSearchStreamsLargeSize(t *testing.T) {
	vl := &streamVL{}
	p := newStreamProxy(vl, 100)

	rec := doSearch(t, p, `{"size":500,"query":{"match_all":{}}}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body: %s", rec.Code, rec.Body.String())
	}
	var resp response.ESSearchResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, rec.Body.String())
	}
	if len(resp.Hits.Hits) != 3 {
		t.Errorf("hits = %d, want 3", len(resp.Hits.Hits))
	}
	if resp.Hits.Total.Value != 7 {
		t.Errorf("total = %d, want 7 (from count query)", resp.Hits.Total.Value)
	}
	if got := resp.Hits.Hits[0].Source["@timestamp"]; got != "2026-06-26T01:00:00Z" {
		t.Errorf("@timestamp = %v, want remapped _time", got)
	}
	// The hit query must be capped at the requested size.
	found := false
	for _, l := range vl.limits {
		if l == 500 {
			found = true
		}
	}
	if !found {
		t.Errorf("VL limits = %v, want one call with limit 500", vl.limits)
	}
}

func TestSearchBelowThresholdBuffers(t *testing.T) {
	vl := &streamVL{}
	p := newStreamProxy(vl, 100)

	rec := doSearch(t, p, `{"size":5,"query":{"match_all":{}}}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body: %s", rec.Code, rec.Body.String())
	}
	var resp response.ESSearchResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, rec.Body.String())
	}
	if len(resp.Hits.Hits) != 3 {
		t.Errorf("hits = %d, want 3", len(resp.Hits.Hits))
	}
}

func TestSearchStreamDisabledByZeroThreshold(t *testing.T) {
	vl := &streamVL{}
	p := newStreamProxy(vl, 0)

	body := `{"size":10000,"query":{"match_all":{}}}`
	if p.shouldStream(httptest.NewRequest(http.MethodPost, "/logs/_search", nil), []byte(body)) {
		t.Fatal("zero threshold should disable streaming for a valid large request")
	}
	rec := doSearch(t, p, body)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body: %s", rec.Code, rec.Body.String())
	}
	var resp response.ESSearchResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	if len(resp.Hits.Hits) != 3 {
		t.Errorf("hits = %d, want 3", len(resp.Hits.Hits))
	}
}

func TestSearchWithAggsNeverStreams(t *testing.T) {
	vl := &streamVL{}
	p := newStreamProxy(vl, 10)

	body := `{"size":50,"query":{"match_all":{}},"aggs":{"by_svc":{"terms":{"field":"service"}}}}`
	rec := doSearch(t, p, body)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body: %s", rec.Code, rec.Body.String())
	}
	var raw map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	if _, ok := raw["aggregations"]; !ok {
		t.Errorf("aggregations missing — aggs request must use the buffered path: %s", rec.Body.String())
	}
}

// scrollVL mimics VictoriaLogs' /select/logsql/query semantics for paging tests:
// it returns rows whose _time falls inside [start, end), in ascending
// _time order, capped at limit (limit <= 0 means unbounded — the behaviour the
// scroll bug relied on). Every call is recorded so tests can assert the window
// and limit each continuation sent downstream.
type scrollVL struct {
	rows  []scrollRow
	calls []scrollCall
}

type scrollRow struct {
	t      time.Time
	ndjson string
}

type scrollCall struct {
	logsql     string
	start, end time.Time
	limit      int
}

func (m *scrollVL) Query(_ context.Context, logsql string, start, end time.Time, limit int) (io.ReadCloser, error) {
	m.calls = append(m.calls, scrollCall{logsql: logsql, start: start, end: end, limit: limit})
	var selected []string
	for _, row := range m.rows {
		if !start.IsZero() && row.t.Before(start) {
			continue
		}
		if !end.IsZero() && !row.t.Before(end) {
			continue
		}
		selected = append(selected, row.ndjson)
		if limit > 0 && len(selected) >= limit {
			break
		}
	}
	if len(selected) == 0 {
		return io.NopCloser(strings.NewReader("")), nil
	}
	return io.NopCloser(strings.NewReader(strings.Join(selected, "\n") + "\n")), nil
}

// TestSearch_ScrollContinuationAdvances verifies that _search/scroll pages
// advance past the first page: the cursor narrows the time window, the original
// end bound and page size are preserved, and each continuation returns the next
// slice of rows (rather than re-reading the whole matching set with limit:0).
func TestSearch_ScrollContinuationAdvances(t *testing.T) {
	ts := func(sec int) (time.Time, string) {
		t := time.Date(2026, 7, 3, 1, 0, sec, 0, time.UTC)
		return t, `{"_time":"` + t.Format(time.RFC3339) + `","i":"` + strconv.Itoa(sec) + `"}`
	}
	rows := make([]scrollRow, 0, 6)
	for sec := 0; sec <= 5; sec++ {
		tt, nd := ts(sec)
		rows = append(rows, scrollRow{t: tt, ndjson: nd})
	}
	vl := &scrollVL{rows: rows}
	p := New(Options{
		VL:         vl,
		Translator: query.New(),
		Logger:     slog.New(slog.NewTextHandler(io.Discard, nil)),
		Scrolls:    response.NewScrollStore(time.Minute),
	})

	// Initial search: size 2 inside a pinned @timestamp window. The term keeps
	// the translator on a well-trodden path; the @timestamp range is stripped
	// and carried on the scroll context as the time window to preserve.
	body := `{"size":2,"track_total_hits":false,"query":{"bool":{"must":[` +
		`{"term":{"service":"checkout"}},` +
		`{"range":{"@timestamp":{"gte":"2026-07-03T01:00:00Z","lte":"2026-07-03T01:00:05Z"}}}]}}}`
	req := httptest.NewRequest(http.MethodPost, "/logs/_search?scroll=1m", strings.NewReader(body))
	rec := httptest.NewRecorder()
	p.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("initial search status = %d, body: %s", rec.Code, rec.Body.String())
	}
	var page1 response.ESSearchResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &page1); err != nil {
		t.Fatalf("decode page 1: %v\n%s", err, rec.Body.String())
	}
	if page1.ScrollID == "" {
		t.Fatal("scroll_id missing — scroll context was not created")
	}
	if got := sourceIDs(page1.Hits.Hits); !equalStringSlices(got, []string{"0", "1"}) {
		t.Fatalf("page 1 ids = %v, want [0 1] (first size rows by ascending _time)", got)
	}

	continueScroll := func(scrollID string) response.ESSearchResponse {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "/_search/scroll", strings.NewReader(`{"scroll_id":"`+scrollID+`"}`))
		crec := httptest.NewRecorder()
		p.ServeHTTP(crec, req)
		if crec.Code != http.StatusOK {
			t.Fatalf("scroll continue status = %d, body: %s", crec.Code, crec.Body.String())
		}
		var resp response.ESSearchResponse
		if err := json.Unmarshal(crec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("decode scroll page: %v\n%s", err, crec.Body.String())
		}
		return resp
	}

	page2 := continueScroll(page1.ScrollID)
	if got := sourceIDs(page2.Hits.Hits); !equalStringSlices(got, []string{"2", "3"}) {
		t.Fatalf("page 2 ids = %v, want [2 3] (cursor must advance past page 1)", got)
	}

	// The continuation sent to VL must carry the original end bound and the page
	// size, and start just past the page-1 cursor (01:00:01 + 1ns).
	contCall := vl.calls[len(vl.calls)-1]
	wantStart := time.Date(2026, 7, 3, 1, 0, 1, 1, time.UTC)
	if !contCall.start.Equal(wantStart) {
		t.Errorf("continuation start = %v, want %v (cursor+1ns)", contCall.start, wantStart)
	}
	wantEnd := time.Date(2026, 7, 3, 1, 0, 5, 1, time.UTC)
	if !contCall.end.Equal(wantEnd) {
		t.Errorf("continuation end = %v, want %v (original window preserved)", contCall.end, wantEnd)
	}
	if contCall.limit != 2 {
		t.Errorf("continuation limit = %d, want 2 (page size, not 0/unbounded)", contCall.limit)
	}
	if contCall.logsql != "service:checkout" {
		t.Errorf("continuation logsql = %q, want service:checkout", contCall.logsql)
	}

	page3 := continueScroll(page1.ScrollID)
	if got := sourceIDs(page3.Hits.Hits); !equalStringSlices(got, []string{"4", "5"}) {
		t.Fatalf("page 3 ids = %v, want [4 5] (final slice)", got)
	}

	page4 := continueScroll(page1.ScrollID)
	if len(page4.Hits.Hits) != 0 {
		t.Fatalf("page 4 ids = %v, want empty (scroll exhausted)", sourceIDs(page4.Hits.Hits))
	}
}

func sourceIDs(hits []response.ESHit) []string {
	out := make([]string, 0, len(hits))
	for _, h := range hits {
		if v, ok := h.Source["i"]; ok {
			if s, ok := v.(string); ok {
				out = append(out, s)
			} else {
				out = append(out, "<non-string>")
			}
		}
	}
	return out
}

func equalStringSlices(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
