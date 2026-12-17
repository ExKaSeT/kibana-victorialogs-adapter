package proxy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"example.com/kibana-victorialogs-adapter/internal/backend"
)

// Cancel only after the proxy has consumed bytes from a real response body.
// This exercises the read path rather than cancellation before client.Do.
type interruptQuery struct {
	LogQuerier
	cancel context.CancelFunc
	calls  int
	closed bool
}

func (q *interruptQuery) Query(ctx context.Context, filter string, start, end time.Time, limit int) (io.ReadCloser, error) {
	q.calls++
	body, err := q.LogQuerier.Query(ctx, filter, start, end, limit)
	if err != nil {
		return nil, err
	}
	return &interruptBody{body, q}, nil
}

type interruptBody struct {
	io.ReadCloser
	query *interruptQuery
}

func (b *interruptBody) Read(buf []byte) (int, error) {
	n, err := b.ReadCloser.Read(buf)
	if n > 0 {
		b.query.cancel()
	}
	return n, err
}

func (b *interruptBody) Close() error {
	b.query.closed = true
	return b.ReadCloser.Close()
}

func TestCancelWhileReadingStopsSearch(t *testing.T) {
	for _, path := range []string{"/logs/_search", "/logs/_async_search"} {
		t.Run(path, func(t *testing.T) { cancelWhileReading(t, path) })
	}
}

func cancelWhileReading(t *testing.T, path string) {
	stopped := make(chan struct{})
	vl := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintln(w, `{"title":"first"}`)
		w.(http.Flusher).Flush()
		select {
		case <-r.Context().Done():
			close(stopped)
		case <-time.After(5 * time.Second):
			t.Error("upstream read outlived cancellation")
		}
	}))
	defer vl.Close()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	q := &interruptQuery{LogQuerier: backend.NewVL(vl.URL), cancel: cancel}
	p, _ := newTestProxy(t)
	p.vl = q
	req := httptest.NewRequestWithContext(ctx, http.MethodPost, path,
		strings.NewReader(`{"size":1000,"track_total_hits":true,"aggs":{"a":{"terms":{"field":"title"}}}}`))
	rec := httptest.NewRecorder()
	p.ServeHTTP(rec, req)
	select {
	case <-stopped:
	case <-time.After(2 * time.Second):
		t.Fatal("VictoriaLogs did not see the client cancel")
	}
	if q.calls != 1 || !q.closed || !strings.Contains(rec.Body.String(), "task_cancelled_exception") {
		t.Fatalf("calls=%d closed=%t response=%s", q.calls, q.closed, rec.Body)
	}
}

// A faulty second header write is silently ignored by ResponseRecorder.
type headerCounter struct {
	*httptest.ResponseRecorder
	writes int
}

func (w *headerCounter) WriteHeader(status int) {
	w.writes++
	w.ResponseRecorder.WriteHeader(status)
}

func TestTruncatedUpstreamBeforeResponse(t *testing.T) {
	for _, size := range []int{999, 1000} {
		for _, payload := range []int{8, 16384} {
			t.Run(fmt.Sprintf("%d/%d", size, payload), func(t *testing.T) {
				var calls atomic.Int32
				vl := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					calls.Add(1)
					// A complete row followed by premature TCP EOF.
					w.Header().Set("Content-Length", "65536")
					fmt.Fprintf(w, "{\"title\":%q}\n", strings.Repeat("x", payload))
				}))
				defer vl.Close()
				p, _ := newTestProxy(t)
				p.vl = backend.NewVL(vl.URL)
				req := httptest.NewRequest(http.MethodPost, "/logs/_search", strings.NewReader(fmt.Sprintf(`{"size":%d,"track_total_hits":false}`, size)))
				rec := &headerCounter{ResponseRecorder: httptest.NewRecorder()}
				p.ServeHTTP(rec, req)
				if calls.Load() != 1 || rec.Code != 502 || rec.writes != 1 || !json.Valid(rec.Body.Bytes()) || !strings.Contains(rec.Body.String(), "status_exception") {
					t.Fatalf("calls=%d status=%d headers=%d response=%s", calls.Load(), rec.Code, rec.writes, rec.Body)
				}
			})
		}
	}
}

func TestClientDeadlineBeforeBackend(t *testing.T) {
	var calls atomic.Int32
	cancelled := make(chan struct{}, 1)
	vl := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		select {
		case <-r.Context().Done():
			cancelled <- struct{}{}
		case <-time.After(5 * time.Second):
			t.Error("backend outlived HTTP client")
		}
	}))
	defer vl.Close()
	p, _ := newTestProxy(t)
	p.vl = backend.NewVL(vl.URL)
	server := httptest.NewServer(p)
	defer server.Close()
	client := server.Client()
	client.Timeout = 500 * time.Millisecond
	resp, err := client.Post(server.URL+"/logs/_async_search", "application/json",
		strings.NewReader(`{"size":1,"timeout":"4s","track_total_hits":true}`))
	if resp != nil {
		resp.Body.Close()
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected client deadline, got %v", err)
	}
	select {
	case <-cancelled:
	case <-time.After(2 * time.Second):
		t.Fatal("client timeout did not cancel upstream")
	}
	server.Close()
	if calls.Load() != 1 {
		t.Fatalf("expected one attempt, got %d", calls.Load())
	}
}
