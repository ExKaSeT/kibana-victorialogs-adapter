package proxy

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"example.com/kibana-victorialogs-adapter/internal/backend"
)

// VictoriaLogs returns 503 for both a query deadline and an admission timeout.
const vlExecutionTimeout = "the request couldn't be executed in 0.002 seconds; possible solutions: to increase -search.maxQueryDuration=1s; to pass bigger value to 'timeout' query arg"

func TestSearchFailureStopsPlan(t *testing.T) {
	const agg = `"aggs":{"a":{"terms":{"field":"service"}}}`
	for _, tc := range []struct {
		path, body string
	}{
		{"/logs/_async_search", `{"size":0,"track_total_hits":false,` + agg + `}`},
		{"/logs/_search", `{"size":0,` + agg + `}`},
		{"/logs/_search", `{"size":1}`},
		{"/logs/_search", `{"size":1,"track_total_hits":false}`},
		{"/logs/_search", `{"size":1,"sort":["@timestamp","_doc"]}`},
		{"/logs/_search", `{"size":0,"aggs":{"a":{"top_hits":{}}}}`},
	} {
		var calls atomic.Int32
		vl := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			calls.Add(1)
			http.Error(w, vlExecutionTimeout, http.StatusServiceUnavailable)
		}))
		p, _ := newTestProxy(t)
		p.vl = backend.NewVL(vl.URL)
		rec := httptest.NewRecorder()
		p.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, tc.path, strings.NewReader(tc.body)))
		vl.Close()
		var got struct{ Error struct{ Type string } }
		if calls.Load() != 1 || rec.Code != 500 || json.Unmarshal(rec.Body.Bytes(), &got) != nil ||
			got.Error.Type != "timeout_exception" || strings.Contains(rec.Body.String(), "maxQueryDuration") {
			t.Errorf("%s %s: %d calls, status %d, response %s", tc.path, tc.body, calls.Load(), rec.Code, rec.Body)
		}
	}
}

func TestSearchStalledDiagnosticStopsPlan(t *testing.T) {
	for _, tc := range []struct {
		budget string
		status int
		typ    string
	}{
		{"-1", http.StatusBadGateway, "status_exception"},
		{"100ms", http.StatusInternalServerError, "timeout_exception"},
	} {
		t.Run(tc.budget, func(t *testing.T) {
			var calls atomic.Int32
			closed := make(chan struct{})
			vl := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if calls.Add(1) != 1 {
					return
				}
				w.WriteHeader(http.StatusServiceUnavailable)
				fmt.Fprint(w, vlExecutionTimeout)
				w.(http.Flusher).Flush()
				select {
				case <-r.Context().Done():
					close(closed)
				case <-time.After(2 * time.Second):
				}
			}))
			defer vl.Close()
			p, _ := newTestProxy(t)
			p.vl = backend.NewVL(vl.URL)
			rec := httptest.NewRecorder()
			p.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/logs/_search?timeout="+tc.budget, strings.NewReader(`{"size":1}`)))
			if rec.Code != tc.status || calls.Load() != 1 || !strings.Contains(rec.Body.String(), tc.typ) || strings.Contains(rec.Body.String(), "maxQueryDuration") {
				t.Errorf("response = %d %s, calls = %d", rec.Code, rec.Body, calls.Load())
			}
			select {
			case <-closed:
			case <-time.After(time.Second):
				t.Error("backend diagnostic connection remained open")
			}
		})
	}
}

func TestSearchBatchIsolatesTimeout(t *testing.T) {
	var calls atomic.Int32
	vl := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		switch calls.Add(1) {
		case 1:
			http.Error(w, vlExecutionTimeout, http.StatusServiceUnavailable)
		case 2:
			http.Error(w, "couldn't start executing the request in 1.000 seconds, since -search.maxConcurrentRequests=1 concurrent requests are already executed", http.StatusServiceUnavailable)
		case 3:
			http.Error(w, "unknown private detail", http.StatusServiceUnavailable)
		default:
			fmt.Fprintln(w, `{"count":"0"}`)
		}
	}))
	defer vl.Close()
	p, _ := newTestProxy(t)
	p.vl = backend.NewVL(vl.URL)
	rec := httptest.NewRecorder()
	body := strings.Repeat("{}\n{\"size\":0}\n", 4)
	p.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/logs/_msearch", strings.NewReader(body)))
	var got struct {
		Responses []struct {
			Status int
			Error  struct{ Type string }
			Hits   *struct{}
		}
	}
	if rec.Code != 200 || calls.Load() != 4 || json.Unmarshal(rec.Body.Bytes(), &got) != nil ||
		len(got.Responses) != 4 || got.Responses[0].Error.Type != "timeout_exception" || got.Responses[0].Status != 500 ||
		got.Responses[1].Status != 502 || got.Responses[2].Status != 502 || got.Responses[3].Hits == nil ||
		strings.Contains(rec.Body.String(), "private detail") {
		t.Fatalf("batch response %d: %s", rec.Code, rec.Body)
	}
}

func TestSearchExpiredContext(t *testing.T) {
	vl := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("expired search reached VictoriaLogs")
	}))
	defer vl.Close()
	p, _ := newTestProxy(t)
	p.vl = backend.NewVL(vl.URL)
	ctx, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancel()
	req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/logs/_search", strings.NewReader(`{"size":0}`))
	rec := httptest.NewRecorder()
	p.ServeHTTP(rec, req)
	if rec.Code != 500 || !strings.Contains(rec.Body.String(), "timeout_exception") {
		t.Fatalf("expired request: %d %s", rec.Code, rec.Body)
	}
}
