//go:build integration

package integration

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/ekarisky/kibana-victorialogs-adapter/internal/backend"
	"github.com/ekarisky/kibana-victorialogs-adapter/internal/proxy"
	"github.com/ekarisky/kibana-victorialogs-adapter/internal/query"
)

// TestVictoriaLogs_EndToEnd ingests realistic Istio access logs and application
// logs into a live VictoriaLogs, then queries them THROUGH THE ADAPTER and
// asserts the ES Query DSL -> LogsQL translation returns the right hits.
//
// Requires a running VictoriaLogs (skips otherwise):
//
//	docker compose -f docker/docker-compose.test.yml up -d victorialogs
//	go test -tags=integration ./tests/integration/ -run VictoriaLogs
//
// Each run tags its documents with a unique itest_id and scopes every query to
// it, so the assertions are deterministic regardless of other data in VL.
func TestVictoriaLogs_EndToEnd(t *testing.T) {
	base := vlBaseURL()
	requireVictoriaLogs(t, base)

	runID := fmt.Sprintf("itest%d", time.Now().UnixNano())
	docs := sampleLogs(runID)
	ingestJSONLine(t, base, docs)
	waitQueryable(t, base, runID, len(docs))

	srv := httptest.NewServer(newQueryProxy(base))
	t.Cleanup(srv.Close)

	// scoped wraps a leaf query in a bool that also pins itest_id, isolating this run.
	scoped := func(inner string) string {
		return `{"size":0,"query":{"bool":{"must":[{"term":{"itest_id":"` + runID + `"}},` + inner + `]}}}`
	}

	cases := []struct {
		name string
		body string
		want int
	}{
		{"baseline: all run docs (term)", `{"size":0,"query":{"term":{"itest_id":"` + runID + `"}}}`, len(docs)},
		{"istio access logs (term)", scoped(`{"term":{"log_type":"istio"}}`), 10},
		{"application logs (term)", scoped(`{"term":{"log_type":"application"}}`), 8},
		{"5xx server errors (range gte 500)", scoped(`{"range":{"response_code":{"gte":"500"}}}`), 2},
		{"exactly 503 (term)", scoped(`{"term":{"response_code":"503"}}`), 1},
		{"error level app logs (term)", scoped(`{"term":{"level":"error"}}`), 2},
		{"logs carrying error_type (exists)", scoped(`{"exists":{"field":"error_type"}}`), 2},
		{"/api/* requests (wildcard)", scoped(`{"wildcard":{"path":"/api/*"}}`), 4},
		{"checkout service (query_string)", scoped(`{"query_string":{"query":"service:checkout"}}`), 4},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := searchTotal(t, srv.URL, "logs", tc.body)
			if got != tc.want {
				t.Errorf("%s: got %d hits, want %d", tc.name, got, tc.want)
			}
		})
	}
}

func vlBaseURL() string {
	if u := os.Getenv("PROXY_VL_URL"); u != "" {
		return strings.TrimRight(u, "/")
	}
	return "http://localhost:9428"
}

// requireVictoriaLogs skips the test when VictoriaLogs is not reachable.
func requireVictoriaLogs(t *testing.T, base string) {
	t.Helper()
	client := &http.Client{Timeout: 2 * time.Second}
	resp, err := client.Get(base + "/health")
	if err != nil {
		t.Skipf("VictoriaLogs not reachable at %s (%v); start it with docker compose -f docker/docker-compose.test.yml up -d victorialogs", base, err)
	}
	resp.Body.Close()
}

func newQueryProxy(base string) http.Handler {
	return proxy.New(proxy.Options{
		VL:         backend.NewVL(base),
		Translator: query.New(),
		Logger:     slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
}

// sampleLogs returns a fixed dataset: 10 Istio access logs (2 of them 5xx, 4 on
// /api/* paths) and 8 application logs (2 errors with error_type). Counts are
// referenced by the assertions above.
func sampleLogs(runID string) []map[string]any {
	now := time.Now().UTC()
	ts := func(i int) string { return now.Add(time.Duration(-i) * time.Second).Format(time.RFC3339) }
	var docs []map[string]any

	istio := []struct {
		path string
		code int
	}{
		{"/api/v1/orders", 200}, {"/api/v1/orders", 200}, {"/api/v1/products", 200}, {"/api/v1/products", 404},
		{"/health", 200}, {"/health", 200}, {"/health", 200}, {"/health", 404},
		{"/checkout", 500}, {"/checkout", 503},
	}
	for i, e := range istio {
		svc := "productpage"
		if strings.HasPrefix(e.path, "/checkout") {
			svc = "checkout"
		}
		docs = append(docs, map[string]any{
			"_time": ts(i), "_msg": fmt.Sprintf("GET %s %d", e.path, e.code),
			"itest_id": runID, "log_type": "istio", "namespace": "mesh", "service": svc,
			"method": "GET", "path": e.path, "protocol": "HTTP/1.1", "response_code": e.code,
			"response_flags": "-", "duration_ms": 10 + i, "source_workload": "istio-ingressgateway",
			"destination_workload": svc, "connection_security_policy": "mutual_tls",
		})
	}

	app := []struct {
		level, errType string
	}{
		{"info", ""}, {"info", ""}, {"info", ""}, {"info", ""},
		{"warn", ""}, {"warn", ""}, {"error", "TimeoutException"}, {"error", "SQLException"},
	}
	for i, e := range app {
		svc := []string{"checkout", "payment", "inventory", "auth"}[i%4]
		doc := map[string]any{
			"_time": ts(i), "_msg": "application event " + e.level,
			"itest_id": runID, "log_type": "application", "namespace": "shop", "service": svc,
			"level": e.level, "logger": "com.shop." + svc, "latency_ms": 20 + i*5,
		}
		if e.errType != "" {
			doc["error_type"] = e.errType
		}
		docs = append(docs, doc)
	}
	return docs
}

// ingestJSONLine posts docs to VictoriaLogs' JSON line ingestion endpoint.
func ingestJSONLine(t *testing.T, base string, docs []map[string]any) {
	t.Helper()
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	for _, d := range docs {
		if err := enc.Encode(d); err != nil {
			t.Fatalf("encode doc: %v", err)
		}
	}
	endpoint := base + "/insert/jsonline?_stream_fields=log_type,service,itest_id"
	resp, err := http.Post(endpoint, "application/stream+json", &buf)
	if err != nil {
		t.Fatalf("ingest: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("ingest status %d: %s", resp.StatusCode, body)
	}
}

// waitQueryable polls VictoriaLogs until all ingested docs are searchable
// (ingestion flush is asynchronous).
func waitQueryable(t *testing.T, base, runID string, want int) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		if vlCount(t, base, "itest_id:"+runID) >= want {
			return
		}
		time.Sleep(500 * time.Millisecond)
	}
	t.Fatalf("VictoriaLogs did not make %d docs queryable within timeout", want)
}

// vlCount runs a LogsQL query directly against VictoriaLogs and counts results.
func vlCount(t *testing.T, base, logsql string) int {
	t.Helper()
	resp, err := http.PostForm(base+"/select/logsql/query", url.Values{"query": {logsql}})
	if err != nil {
		return 0
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	n := 0
	for _, line := range strings.Split(strings.TrimSpace(string(body)), "\n") {
		if strings.TrimSpace(line) != "" {
			n++
		}
	}
	return n
}

// searchTotal issues an ES _search through the adapter and returns hits.total.value.
func searchTotal(t *testing.T, proxyURL, index, body string) int {
	t.Helper()
	resp, err := http.Post(proxyURL+"/"+index+"/_search", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatalf("adapter search: %v", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("adapter search status %d: %s", resp.StatusCode, raw)
	}
	var out struct {
		Hits struct {
			Total struct {
				Value int `json:"value"`
			} `json:"total"`
		} `json:"hits"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("decode search response: %v (%s)", err, raw)
	}
	return out.Hits.Total.Value
}
