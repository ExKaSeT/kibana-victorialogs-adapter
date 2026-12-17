package proxy

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"testing"
	"time"

	"example.com/kibana-victorialogs-adapter/internal/metadata"
	"example.com/kibana-victorialogs-adapter/internal/query"
	"example.com/kibana-victorialogs-adapter/internal/response"
)

type largePageVL struct {
	rows string
	open int
}

func (v *largePageVL) Query(_ context.Context, filter string, _, _ time.Time, _ int) (io.ReadCloser, error) {
	data := v.rows
	if strings.Contains(filter, "count() as count") {
		data = `{"count":"10000"}` + "\n"
	}
	v.open++
	return &countedPageBody{Reader: strings.NewReader(data), vl: v}, nil
}

type countedPageBody struct {
	io.Reader
	vl *largePageVL
}

func (b *countedPageBody) Close() error {
	b.vl.open--
	return nil
}

type pageResponseWriter struct {
	header      http.Header
	vl          *largePageVL
	openAtWrite bool
	status      int
}

func (w *pageResponseWriter) Header() http.Header { return w.header }
func (w *pageResponseWriter) WriteHeader(status int) {
	w.status = status
	w.openAtWrite = w.openAtWrite || w.vl.open > 0
}
func (w *pageResponseWriter) Write(data []byte) (int, error) {
	if w.status == 0 {
		w.WriteHeader(http.StatusOK)
	}
	w.openAtWrite = w.openAtWrite || w.vl.open > 0
	return len(data), nil
}

func bufferingTestProxy(vl *largePageVL) *Proxy {
	return New(Options{VL: vl, Translator: query.New(), Metadata: metadata.NewRegistry(metadata.RegistryConfig{}), Logger: slog.Default()})
}

func TestLargeSearchClosesBackendBeforeResponse(t *testing.T) {
	vl := &largePageVL{rows: strings.Repeat(`{"_time":"2026-07-03T00:00:00Z","message":"synthetic"}`+"\n", 1000)}
	p := bufferingTestProxy(vl)
	w := &pageResponseWriter{header: make(http.Header), vl: vl}
	p.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/logs/_search", strings.NewReader(`{"size":1000}`)))
	if w.status != 200 || w.openAtWrite || vl.open != 0 {
		t.Fatalf("status=%d backend open during HTTP response=%t remaining=%d", w.status, w.openAtWrite, vl.open)
	}
}

func largeSearchFixture() *largePageVL {
	var rows strings.Builder
	payload := strings.Repeat("x", 512)
	for i := range 10000 {
		fmt.Fprintf(&rows, "{\"_id\":%q,\"_time\":\"2026-07-03T00:00:00Z\",\"message\":%q}\n", fmt.Sprint(i), payload)
	}
	return &largePageVL{rows: rows.String()}
}

func BenchmarkLargeUnsortedSearch(b *testing.B) {
	vl := largeSearchFixture()
	p := bufferingTestProxy(vl)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		w := &pageResponseWriter{header: make(http.Header), vl: vl}
		p.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/logs/_search", strings.NewReader(`{"size":10000}`)))
		if w.status != 200 || vl.open != 0 {
			b.Fatal("invalid search result")
		}
	}
}

func TestUnsortedSearchBuffered(t *testing.T) {
	hits := make([]string, 1001)
	for i := range hits {
		hits[i] = fmt.Sprintf(`{"_id":%q,"service":"test"}`, fmt.Sprint(i))
	}
	for _, size := range []int{999, 1000} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			for _, tc := range []struct {
				name, count   string
				track         bool
				status, total int
			}{
				{"exact", "1500", true, 200, 1500},
				{"untracked", "invalid", false, 200, 0},
				{"bad count", `"invalid"`, true, 502, 0},
			} {
				t.Run(tc.name, func(t *testing.T) {
					vl := &sizeVL{hits: hits, count: tc.count}
					p := newSearchProxy(vl)
					req := httptest.NewRequest(http.MethodPost, "/logs/_search", strings.NewReader(fmt.Sprintf(`{"size":%d,"track_total_hits":%t}`, size, tc.track)))
					rec := httptest.NewRecorder()
					p.ServeHTTP(rec, req)
					if rec.Code != tc.status {
						t.Fatalf("status=%d: %s", rec.Code, rec.Body)
					}
					if tc.status != 200 {
						if !json.Valid(rec.Body.Bytes()) || !strings.Contains(rec.Body.String(), "status_exception") {
							t.Fatalf("invalid error: %s", rec.Body)
						}
						return
					}
					var out response.ESSearchResponse
					if json.Unmarshal(rec.Body.Bytes(), &out) != nil || out.Hits.Total.Value != tc.total || (tc.track && out.Hits.Total.Relation != "eq") || (!tc.track && out.Hits.Total.Relation != "") || len(out.Hits.Hits) != size {
						t.Fatalf("invalid hits response: total=%+v len=%d", out.Hits.Total, len(out.Hits.Hits))
					}
					for i, hit := range out.Hits.Hits {
						if hit.ID != fmt.Sprint(i) || hit.Source["service"] != "test" {
							t.Fatalf("hit %d: %+v", i, hit)
						}
					}
					wantCalls := 1
					if tc.track {
						wantCalls = 2
					}
					if len(vl.limits) != wantCalls || vl.limits[0] != size || (tc.track && vl.limits[1] != 0) {
						t.Fatalf("backend limits=%v", vl.limits)
					}
				})
			}
		})
	}
}

// Sample live heap at the first response-body write after forcing collection.
// The sample includes the outgoing JSON buffer and any still-live search data.
type heapSampleWriter struct {
	*pageResponseWriter
	sampled bool
	heap    uint64
}

func (w *heapSampleWriter) Write(data []byte) (int, error) {
	if !w.sampled {
		runtime.GC()
		var stats runtime.MemStats
		runtime.ReadMemStats(&stats)
		runtime.KeepAlive(data)
		w.heap = stats.HeapAlloc
		w.sampled = true
	}
	return w.pageResponseWriter.Write(data)
}

func BenchmarkLargeUnsortedSearchLiveHeapAtWrite(b *testing.B) {
	vl := largeSearchFixture()
	p := bufferingTestProxy(vl)
	var total int64
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		// Two collections clear stale sync.Pool entries from prior requests.
		runtime.GC()
		runtime.GC()
		var before runtime.MemStats
		runtime.ReadMemStats(&before)
		w := &heapSampleWriter{pageResponseWriter: &pageResponseWriter{header: make(http.Header), vl: vl}}
		p.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/logs/_search", strings.NewReader(`{"size":10000}`)))
		if w.status != 200 || vl.open != 0 || !w.sampled {
			b.Fatal("invalid search result")
		}
		total += int64(w.heap) - int64(before.HeapAlloc)
	}
	b.ReportMetric(float64(total)/float64(b.N), "live-B-at-write/op")
}
