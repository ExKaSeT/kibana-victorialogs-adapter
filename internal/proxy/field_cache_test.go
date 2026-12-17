package proxy

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"example.com/kibana-victorialogs-adapter/internal/backend"
	"example.com/kibana-victorialogs-adapter/internal/cache"
	"example.com/kibana-victorialogs-adapter/internal/metadata"
	"example.com/kibana-victorialogs-adapter/internal/query"
)

func TestColdMetadataFailure(t *testing.T) {
	var loads atomic.Int32
	fc := cache.NewFieldCache(cache.Config{TTL: time.Nanosecond})
	fc.SetFetchFunc(func(string) ([]cache.FieldMeta, error) {
		if loads.Add(1) == 2 {
			return []cache.FieldMeta{{Name: "sample", Type: "text"}}, nil
		}
		return nil, errors.New("synthetic metadata failure")
	})
	p, _ := newTestProxy(t)
	p.metadata = metadata.NewRegistry(metadata.RegistryConfig{Cache: fc})
	calls := make(chan string, 16)
	vl := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls <- r.FormValue("query")
		fmt.Fprintln(w, `{"count":"2"}`)
	}))
	defer vl.Close()
	p.vl = backend.NewVL(vl.URL)
	const body = `{"size":0,"query":{"match_phrase":{"sample":"two words"}}}`
	request := func(path, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		p.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, path, strings.NewReader(body)))
		return rec
	}
	if rec := request("/logs/_search", body); rec.Code != 502 || len(calls) != 0 || !strings.Contains(rec.Body.String(), `"type":"status_exception"`) || strings.Contains(rec.Body.String(), "synthetic metadata failure") {
		t.Errorf("cold search: %d %s, backend calls=%d", rec.Code, rec.Body, len(calls))
	}
	for len(calls) > 0 {
		<-calls
	}
	for range 3 {
		if rec := request("/logs/_async_search", body); rec.Code != 200 || len(calls) != 1 {
			t.Fatalf("recovered/warm search: %d %s, calls=%d", rec.Code, rec.Body, len(calls))
		}
		if got := <-calls; got != `"sample":"two words" | stats count() as count` {
			t.Errorf("phrase query = %q", got)
		}
	}
	fc.Invalidate()
	for _, path := range []string{"/logs/_mapping", "/logs/_field_caps", "/logs/_async_search", "/logs/_msearch"} {
		payload := body
		if strings.HasSuffix(path, "_msearch") {
			payload = "{}\n" + body + "\n"
		}
		if strings.HasSuffix(path, "_field_caps") || strings.HasSuffix(path, "_mapping") {
			payload = "{}"
		}
		rec := request(path, payload)
		if strings.HasSuffix(path, "_msearch") {
			if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"status":502`) {
				t.Errorf("%s: %d %s", path, rec.Code, rec.Body)
			}
		} else if rec.Code != 502 {
			t.Errorf("%s: %d %s", path, rec.Code, rec.Body)
		}
	}
	if len(calls) != 0 {
		t.Errorf("failed metadata triggered %d searches", len(calls))
	}
	if rec := request("/logs/_search", `{"size":0}`); rec.Code != 502 {
		t.Errorf("cold search = %d", rec.Code)
	}
	declared := httptest.NewRecorder()
	p.ServeHTTP(declared, httptest.NewRequest(http.MethodPut, "/logs-declared", strings.NewReader(`{"mappings":{"properties":{"sample":{"type":"text"}}}}`)))
	if declared.Code != 200 {
		t.Fatalf("declare mapping: %d %s", declared.Code, declared.Body)
	}
	before := loads.Load()
	if rec := request("/logs-declared/_search", body); rec.Code != 200 || len(calls) != 1 || loads.Load() != before {
		t.Fatalf("declared mapping: %d %s, loads=%d, calls=%d", rec.Code, rec.Body, loads.Load()-before, len(calls))
	}
	if got := <-calls; got != `"sample":"two words" | stats count() as count` {
		t.Errorf("declared query = %q", got)
	}
	batch := "{}\n" + body + "\n" + `{"index":"logs-declared"}` + "\n" + body + "\n"
	if rec := request("/logs/_msearch", batch); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"status":502`) || !strings.Contains(rec.Body.String(), `"value":2`) || len(calls) != 1 {
		t.Fatalf("mixed cold/declared search: %d %s, calls=%d", rec.Code, rec.Body, len(calls))
	}
	if got := <-calls; got != `"sample":"two words" | stats count() as count` {
		t.Errorf("declared batch query = %q", got)
	}
	fc.SetFetchFunc(func(string) ([]cache.FieldMeta, error) { return nil, nil })
	fc.Invalidate()
	if rec := request("/logs/_search", body); rec.Code != 200 || len(calls) != 1 {
		t.Fatalf("successful empty metadata: %d %s, calls=%d", rec.Code, rec.Body, len(calls))
	}
	if got := <-calls; got != `"sample":="two words" | stats count() as count` {
		t.Errorf("missing field query = %q", got)
	}
}

func TestColdSearchBudgetSharesFieldLoad(t *testing.T) {
	for _, cancelSearch := range []bool{false, true} {
		name := "deadline"
		if cancelSearch {
			name = "cancel"
		}
		t.Run(name, func(t *testing.T) {
			started := make(chan struct{})
			release := make(chan struct{})
			var fieldCalls, queryCalls atomic.Int32
			vl := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/select/logsql/field_names" {
					if fieldCalls.Add(1) == 1 {
						close(started)
					}
					select {
					case <-release:
					case <-r.Context().Done():
						return
					}
					fmt.Fprint(w, `{"values":[{"value":"component"}]}`)
					return
				}
				queryCalls.Add(1)
				if !strings.Contains(r.FormValue("query"), `"component":="proxy"`) {
					t.Errorf("missing discovered field: %s", r.FormValue("query"))
				}
				fmt.Fprintln(w, `{"count":"1"}`)
			}))
			defer vl.Close()
			fc := cache.NewFieldCache(cache.Config{VLURL: vl.URL})
			p := New(Options{VL: backend.NewVL(vl.URL), Translator: query.New(), Metadata: metadata.NewRegistry(metadata.RegistryConfig{Cache: fc}), Logger: slog.Default()})
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			search := func(ctx context.Context, timeout string) <-chan *httptest.ResponseRecorder {
				result := make(chan *httptest.ResponseRecorder, 1)
				go func() {
					rec := httptest.NewRecorder()
					body := `{"size":0,"query":{"term":{"component.keyword":"proxy"}}}`
					p.ServeHTTP(rec, httptest.NewRequestWithContext(ctx, http.MethodPost, "/logs/_search?timeout="+timeout, strings.NewReader(body)))
					result <- rec
				}()
				return result
			}
			budget, status, typ := "250ms", 500, "timeout_exception"
			if cancelSearch {
				budget, status, typ = "-1", 400, "task_cancelled_exception"
			}
			short := search(ctx, budget)
			select {
			case <-started:
			case <-time.After(5 * time.Second):
				close(release)
				t.Fatal("field load did not start")
			}
			long := search(t.Context(), "-1")
			if cancelSearch {
				cancel()
			}
			select {
			case rec := <-short:
				if rec.Code != status || !strings.Contains(rec.Body.String(), typ) || queryCalls.Load() != 0 {
					t.Errorf("short search = %d %s; query calls = %d", rec.Code, rec.Body, queryCalls.Load())
				}
			case <-time.After(time.Second):
				t.Error("short search waited for cold field load")
				close(release)
				<-short
				<-long
				return
			}
			close(release)
			if rec := <-long; rec.Code != 200 || !strings.Contains(rec.Body.String(), `"value":1`) {
				t.Errorf("long search = %d %s", rec.Code, rec.Body)
			}
			if fieldCalls.Load() != 1 || queryCalls.Load() != 1 {
				t.Errorf("field calls = %d, query calls = %d", fieldCalls.Load(), queryCalls.Load())
			}
		})
	}
}

func TestWarmSearchCompletesDuringFieldRefresh(t *testing.T) {
	refreshStarted := make(chan struct{})
	releaseRefresh := make(chan struct{})
	var fieldRequests atomic.Int32
	vl := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/select/logsql/field_names" {
			if fieldRequests.Add(1) == 2 {
				close(refreshStarted)
				<-releaseRefresh
			}
			fmt.Fprint(w, `{"values":[{"value":"component"}]}`)
			return
		}
		if q := r.FormValue("query"); !strings.Contains(q, `"component":="proxy"`) {
			t.Errorf("VictoriaLogs search query = %s; want exact filter on discovered field", q)
		}
		fmt.Fprintln(w, `{"count":"1"}`)
	}))
	defer vl.Close()
	defer close(releaseRefresh)

	fc := cache.NewFieldCache(cache.Config{VLURL: vl.URL, TTL: time.Nanosecond})
	cfg := metadata.RegistryConfig{Cache: fc}
	p := New(Options{VL: backend.NewVL(vl.URL), Translator: query.New(), Metadata: metadata.NewRegistry(cfg), Logger: slog.Default()})
	caps := httptest.NewRecorder()
	p.ServeHTTP(caps, httptest.NewRequest(http.MethodGet, "/logs/_field_caps?fields=*", nil))
	if caps.Code != http.StatusOK || !strings.Contains(caps.Body.String(), "component.keyword") {
		t.Fatalf("initial field caps = %d: %s", caps.Code, caps.Body)
	}

	result := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		rec := httptest.NewRecorder()
		body := `{"size":0,"query":{"term":{"component.keyword":"proxy"}}}`
		p.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/logs/_search", strings.NewReader(body)))
		result <- rec
	}()

	timeout := time.NewTimer(5 * time.Second)
	defer timeout.Stop()
	select {
	case <-refreshStarted:
	case <-timeout.C:
		t.Fatal("search did not trigger a field refresh")
	}
	select {
	case rec := <-result:
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"value":1`) {
			t.Fatalf("search response = %d: %s", rec.Code, rec.Body)
		}
	case <-timeout.C:
		t.Fatal("warm search waited for /field_names")
	}
}
