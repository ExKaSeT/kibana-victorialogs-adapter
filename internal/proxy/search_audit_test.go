package proxy

import (
	"bytes"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/prometheus/client_golang/prometheus"

	"example.com/kibana-victorialogs-adapter/internal/backend"
	"example.com/kibana-victorialogs-adapter/internal/cache"
	"example.com/kibana-victorialogs-adapter/internal/metadata"
	"example.com/kibana-victorialogs-adapter/internal/metrics"
	"example.com/kibana-victorialogs-adapter/internal/tenant"
)

func TestSearchDiagnosticsPrivate(t *testing.T) {
	const canary = "probe/ABC+123?"
	encoded := url.QueryEscape(canary)
	vl := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.FormValue("query"), canary) {
			t.Error("missing synthetic input")
		}
		http.Error(w, canary+" "+encoded, http.StatusServiceUnavailable)
	}))
	defer vl.Close()
	p, _ := newTestProxy(t)
	reg := prometheus.NewRegistry()
	m, err := metrics.NewWithRegisterer(reg)
	if err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	p.logger = slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	p.vl, p.metrics = backend.NewVL(vl.URL), m
	rec := httptest.NewRecorder()
	body := fmt.Sprintf(`{"size":0,"query":{"match_phrase":{"title":%q}}}`, canary)
	p.ServeHTTP(rec, httptest.NewRequest("POST", "/logs/_search", strings.NewReader(body)))
	families, err := reg.Gather()
	if err != nil || rec.Code != 502 {
		t.Fatalf("gather %v, status %d", err, rec.Code)
	}
	for name, value := range map[string]string{"logs": logs.String(), "metrics": fmt.Sprint(families), "response": rec.Body.String()} {
		if strings.Contains(value, canary) || strings.Contains(value, encoded) {
			t.Errorf("synthetic input exposed in %s", name)
		}
	}
}

func TestExclusionBatchIsolation(t *testing.T) {
	p, _ := newTestProxy(t)
	p.tenants = tenant.NewResolver([]tenant.Rule{
		{Pattern: "logs", Tenant: tenant.Tenant{AccountID: 1}},
		{Pattern: "b", Tenant: tenant.Tenant{AccountID: 2}},
	})
	calls := make(chan string, 10)
	vl := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/select/logsql/field_names" {
			fmt.Fprint(w, `{"values":[{"value":"app"}]}`)
			return
		}
		calls <- r.Header.Get("AccountID") + ":" + r.FormValue("query")
		fmt.Fprintln(w, `{"count":"1"}`)
	}))
	defer vl.Close()
	p.vl = backend.NewVL(vl.URL)
	p.metadata = metadata.NewRegistry(metadata.RegistryConfig{Cache: cache.NewFieldCache(cache.Config{VLURL: vl.URL}), StreamFields: []string{"app"}})
	var body strings.Builder
	for i, index := range []string{"logs", "b", "logs"} {
		field := "app"
		if i == 1 {
			mapping := fmt.Sprintf(`{"mappings":{"properties":{"%s":{"type":"keyword"}}}}`, field)
			p.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("PUT", "/"+index, strings.NewReader(mapping)))
		}
		fmt.Fprintf(&body, "{\"index\":%q}\n", index)
		fmt.Fprintf(&body, `{"size":0,"query":{"bool":{"must_not":[{"match_phrase":{"%s":"x"}},{"match_phrase":{"%s":"y"}}]}}}`+"\n", field, field)
	}
	rec := httptest.NewRecorder()
	p.ServeHTTP(rec, httptest.NewRequest("POST", "/_msearch", strings.NewReader(body.String())))
	if rec.Code != 200 || len(calls) != 3 {
		t.Fatalf("calls=%d response=%s", len(calls), rec.Body.String())
	}
	const selector = `1:{app not_in ("x","y")}`
	for _, want := range []string{selector, `2:NOT app:in("x","y")`, selector} {
		if got := <-calls; got != want+" | stats count() as count" {
			t.Errorf("got %s, expected %s", got, want)
		}
	}
}
