package proxy

import (
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"example.com/kibana-victorialogs-adapter/internal/backend"
	"example.com/kibana-victorialogs-adapter/internal/cache"
	"example.com/kibana-victorialogs-adapter/internal/metadata"
	"example.com/kibana-victorialogs-adapter/internal/query"
)

func TestStreamFieldsBackendQuery(t *testing.T) {
	p, queries := streamFieldsTestProxy(t)
	rec := httptest.NewRecorder()
	body := `{"size":0,"query":{"bool":{"filter":[{"match_phrase":{"app.keyword":"KEK"}},{"term":{"component.keyword":"proxy"}}],"must_not":[{"match_phrase":{"_msg":"timeout"}}]}}}`
	p.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/logs/_search", strings.NewReader(body)))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body)
	}
	select {
	case got := <-queries:
		if !strings.HasPrefix(got, `{app="KEK"} AND "component":="proxy"`) || strings.Contains(got, " | copy ") || !strings.Contains(got, `NOT "_msg":i("timeout")`) || strings.Contains(got, "app.keyword") {
			t.Errorf("VictoriaLogs query = %s; want stream selector and exact filter without copy", got)
		}
	default:
		t.Fatal("adapter did not query VictoriaLogs")
	}
}

func streamFieldsTestProxy(t *testing.T) (*Proxy, chan string) {
	t.Helper()
	queries := make(chan string, 8)
	vl := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/select/logsql/field_names" {
			fmt.Fprint(w, `{"values":[{"value":"app"},{"value":"component"}]}`)
			return
		}
		logsQL := r.FormValue("query")
		queries <- logsQL
		if strings.Contains(logsQL, "stats by (") {
			fmt.Fprintln(w, `{"component":"proxy","count":"1"}`)
			return
		}
		fmt.Fprintln(w, `{"count":"1"}`)
	}))
	t.Cleanup(vl.Close)
	cfg := metadata.RegistryConfig{Cache: cache.NewFieldCache(cache.Config{VLURL: vl.URL}), StreamFields: []string{"app"}}
	p := New(Options{VL: backend.NewVL(vl.URL), Translator: query.New(), Metadata: metadata.NewRegistry(cfg), Logger: slog.Default(), StreamThreshold: 2})
	return p, queries
}

func TestStreamFieldsAsyncAndStreaming(t *testing.T) {
	for _, path := range []string{"/logs/_async_search", "/logs/_search"} {
		t.Run(path, func(t *testing.T) {
			p, queries := streamFieldsTestProxy(t)
			rec := httptest.NewRecorder()
			body := `{"size":2,"track_total_hits":false,"query":{"term":{"app":"KEK"}}}`
			p.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, path, strings.NewReader(body)))
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d: %s", rec.Code, rec.Body)
			}
			select {
			case got := <-queries:
				if got != `{app="KEK"}` {
					t.Errorf("VictoriaLogs query = %s; want only the stream selector", got)
				}
			default:
				t.Fatal("adapter did not query VictoriaLogs")
			}
		})
	}
}

func TestExactKeywordAliasBackendQuery(t *testing.T) {
	p, queries := streamFieldsTestProxy(t)
	rec := httptest.NewRecorder()
	body := `{"size":0,"query":{"term":{"component.keyword":"proxy"}}}`
	p.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/logs/_search", strings.NewReader(body)))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body)
	}
	select {
	case got := <-queries:
		if got != `"component":="proxy" | stats count() as count` {
			t.Errorf("VictoriaLogs query = %s; want exact source-field filter without copy", got)
		}
	default:
		t.Fatal("adapter did not query VictoriaLogs")
	}
}
