package proxy

import (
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
