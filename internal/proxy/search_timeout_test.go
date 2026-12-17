package proxy

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"example.com/kibana-victorialogs-adapter/internal/backend"
	"example.com/kibana-victorialogs-adapter/internal/tenant"
)

func TestSearchBudgetAfterLastStep(t *testing.T) {
	for _, path := range []string{"/logs/_search", "/logs/_async_search", "/logs/_msearch"} {
		t.Run(path, func(t *testing.T) {
			calls := make(chan struct{}, 4)
			vl := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				calls <- struct{}{}
				fmt.Fprintln(w, `{"id":"a"}`)
			}))
			defer vl.Close()
			p, _ := newTestProxy(t)
			p.vl = finishAtDeadline{backend.NewVL(vl.URL)}
			body := `{"size":1,"track_total_hits":false,"timeout":"250ms"}`
			if strings.HasSuffix(path, "_msearch") {
				body = "{}\n" + body + "\n{}\n" + `{"size":1,"track_total_hits":false}` + "\n"
			}
			rec := httptest.NewRecorder()
			p.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, path, strings.NewReader(body)))
			if strings.HasSuffix(path, "_msearch") {
				var got struct {
					Responses []struct {
						Status int
						Error  struct{ Type string }
						Hits   *struct{}
					}
				}
				if rec.Code != 200 || len(calls) != 2 || json.Unmarshal(rec.Body.Bytes(), &got) != nil || len(got.Responses) != 2 ||
					got.Responses[0].Status != 500 || got.Responses[0].Error.Type != "timeout_exception" || got.Responses[0].Hits != nil || got.Responses[1].Hits == nil {
					t.Errorf("batch: calls=%d status=%d body=%s", len(calls), rec.Code, rec.Body)
				}
			} else if rec.Code != 500 || len(calls) != 1 || !strings.Contains(rec.Body.String(), "timeout_exception") || strings.Contains(rec.Body.String(), `"hits"`) {
				t.Errorf("calls=%d response=%d %s", len(calls), rec.Code, rec.Body)
			}
		})
	}
}

func TestSearchBudgetAfterLastAggregation(t *testing.T) {
	for _, bounds := range []string{`"max":1000`, `"max":65536`} {
		t.Run(bounds, func(t *testing.T) {
			p, _ := newTestProxy(t)
			vl := &lastAggAtDeadline{}
			p.vl = vl
			body := `{"size":0,"track_total_hits":false,"timeout":"200ms","aggs":{"dates":{"date_histogram":{"field":"@timestamp","fixed_interval":"1ms","extended_bounds":{"min":0,` + bounds + `}}}}}`
			rec := httptest.NewRecorder()
			p.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/logs/_async_search", strings.NewReader(body)))
			if rec.Code != 500 || vl.calls != 1 || !strings.Contains(rec.Body.String(), "timeout_exception") || strings.Contains(rec.Body.String(), `"aggregations"`) {
				t.Errorf("response=%d %s, calls=%d", rec.Code, rec.Body, vl.calls)
			}
		})
	}
}

type lastAggAtDeadline struct{ calls int }

func (q *lastAggAtDeadline) Query(ctx context.Context, _ string, _, _ time.Time, _ int) (io.ReadCloser, error) {
	q.calls++
	return timedBody{io.NopCloser(strings.NewReader(`{"_time":"1970-01-01T00:00:00Z","count":"1"}` + "\n")), ctx}, nil
}

func TestSearchCancellationAfterLastAggregation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	p, _ := newTestProxy(t)
	p.vl = cancelOnAggregationClose{cancel: cancel}
	body := `{"size":0,"track_total_hits":false,"aggs":{"dates":{"date_histogram":{"field":"@timestamp","fixed_interval":"1ms","extended_bounds":{"min":0,"max":65536}}}}}`
	rec := httptest.NewRecorder()
	p.ServeHTTP(rec, httptest.NewRequestWithContext(ctx, http.MethodPost, "/logs/_search", strings.NewReader(body)))
	if rec.Code != 400 || !strings.Contains(rec.Body.String(), "task_cancelled_exception") || strings.Contains(rec.Body.String(), `"aggregations"`) {
		t.Errorf("response=%d %s", rec.Code, rec.Body)
	}
}

type cancelOnAggregationClose struct{ cancel context.CancelFunc }

func (q cancelOnAggregationClose) Query(context.Context, string, time.Time, time.Time, int) (io.ReadCloser, error) {
	return cancelOnClose{Reader: strings.NewReader(`{"_time":"1970-01-01T00:00:00Z","count":"1"}` + "\n"), cancel: q.cancel}, nil
}

type cancelOnClose struct {
	io.Reader
	cancel context.CancelFunc
}

func (b cancelOnClose) Close() error {
	b.cancel()
	return nil
}

func TestSearchBudgetGlobalBatch(t *testing.T) {
	for _, tc := range []struct {
		name, budget string
		parent       bool
	}{
		{"URL deadline", "250ms", false},
		{"parent deadline", "-1", true},
		{"expired before first item", "0ms", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, _ := newTestProxy(t)
			vl := &batchDeadlineVL{}
			p.vl = vl
			body := strings.Repeat("{}\n"+`{"size":1,"track_total_hits":false}`+"\n", 4)
			rec := httptest.NewRecorder()
			ctx := t.Context()
			if tc.parent {
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, 250*time.Millisecond)
				defer cancel()
			}
			p.ServeHTTP(rec, httptest.NewRequestWithContext(ctx, http.MethodPost, "/logs/_msearch?timeout="+tc.budget, strings.NewReader(body)))
			var got struct {
				Responses []struct {
					Status int
					Error  struct{ Type string }
					Hits   *struct{}
				}
			}
			if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &got) != nil || len(got.Responses) != 4 {
				t.Fatalf("batch status=%d body=%s", rec.Code, rec.Body)
			}
			start := 0
			if tc.budget != "0ms" {
				start = 2
				if got.Responses[0].Hits == nil || got.Responses[1].Status != 502 || got.Responses[1].Error.Type != "status_exception" || vl.calls != 3 {
					t.Fatalf("completed batch entries or calls: %+v, calls=%d", got.Responses, vl.calls)
				}
			} else if vl.calls != 0 {
				t.Errorf("expired batch made %d queries", vl.calls)
			}
			for i, item := range got.Responses[start:] {
				if item.Status != 500 || item.Error.Type != "timeout_exception" || item.Hits != nil {
					t.Errorf("item %d: %+v", start+i, item)
				}
			}
		})
	}
}

type batchDeadlineVL struct{ calls int }

func (v *batchDeadlineVL) Query(ctx context.Context, _ string, _, _ time.Time, _ int) (io.ReadCloser, error) {
	v.calls++
	if v.calls == 2 {
		return nil, backend.ErrTransport
	}
	body := io.NopCloser(strings.NewReader(`{"id":"a"}` + "\n"))
	if v.calls == 1 {
		return body, nil
	}
	return timedBody{body, ctx}, nil
}

func TestSearchBudgetAfterMSearchExistenceProbe(t *testing.T) {
	vl := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.FormValue("query") != "* | fields _time" {
			t.Errorf("unexpected query: %s", r.FormValue("query"))
		}
		fmt.Fprintln(w, `{"_time":"2026-01-01T00:00:00Z"}`)
	}))
	defer vl.Close()
	p, _ := newTestProxy(t)
	p.tenants = tenant.NewResolver([]tenant.Rule{{Pattern: "routed", Tenant: tenant.Tenant{AccountID: 2}}})
	p.vl = finishAtDeadline{backend.NewVL(vl.URL)}
	rec := httptest.NewRecorder()
	body := `{"index":"routed"}` + "\n" + `{"query":{"match_none":{}},"timeout":"250ms"}` + "\n"
	p.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/_msearch", strings.NewReader(body)))
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"status":500`) || !strings.Contains(rec.Body.String(), "timeout_exception") || strings.Contains(rec.Body.String(), `"hits"`) {
		t.Errorf("batch: status=%d body=%s", rec.Code, rec.Body)
	}
}

// Hold the first step at Close after a successful read. The second step
// must not reach VictoriaLogs once the shared deadline has expired.
type finishAtDeadline struct{ LogQuerier }

func (q finishAtDeadline) Query(ctx context.Context, filter string, start, end time.Time, limit int) (io.ReadCloser, error) {
	body, err := q.LogQuerier.Query(ctx, filter, start, end, limit)
	if err != nil {
		return nil, err
	}
	return timedBody{body, ctx}, nil
}

type timedBody struct {
	io.ReadCloser
	ctx context.Context
}

func (b timedBody) Close() error {
	err := b.ReadCloser.Close()
	if _, ok := b.ctx.Deadline(); ok {
		<-b.ctx.Done()
	}
	return err
}

func TestSearchBudgetBetweenSteps(t *testing.T) {
	calls := make(chan struct{}, 4)
	vl := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls <- struct{}{}
		fmt.Fprintln(w, `{"id":"a"}`)
	}))
	defer vl.Close()
	p, _ := newTestProxy(t)
	p.vl = finishAtDeadline{backend.NewVL(vl.URL)}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/logs/_search", strings.NewReader(`{"size":1,"timeout":"250ms"}`))
	p.ServeHTTP(rec, req)
	if rec.Code != 500 || len(calls) != 1 || !strings.Contains(rec.Body.String(), "timeout_exception") {
		t.Errorf("calls=%d response=%d %s", len(calls), rec.Code, rec.Body)
	}
}

func TestSearchBudget(t *testing.T) {
	p, _ := newTestProxy(t)
	calls := make(chan string, 16)
	vl := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls <- r.FormValue("timeout")
		if strings.Contains(r.FormValue("query"), "stats count()") {
			fmt.Fprintln(w, `{"count":"1"}`)
			return
		}
		time.Sleep(30 * time.Millisecond)
		fmt.Fprintln(w, `{"id":"a"}`)
	}))
	defer vl.Close()
	p.vl = backend.NewVL(vl.URL)
	for _, tc := range []struct {
		path, body string
		max        time.Duration
	}{
		{"/logs/_search?timeout=2s", `{"size":1,"timeout":"1s"}`, time.Second},
		{"/logs/_async_search?timeout=1s&wait_for_completion_timeout=1ns", `{"size":1}`, time.Second},
		{"/logs/_search", `{"size":1,"timeout":"1m"}`, 4 * time.Second},
	} {
		ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
		req := httptest.NewRequestWithContext(ctx, http.MethodPost, tc.path, strings.NewReader(tc.body))
		rec := httptest.NewRecorder()
		p.ServeHTTP(rec, req)
		cancel()
		if rec.Code != 200 || len(calls) != 2 {
			t.Fatalf("%s: status=%d calls=%d", tc.path, rec.Code, len(calls))
		}
		a, _ := time.ParseDuration(<-calls)
		b, _ := time.ParseDuration(<-calls)
		if a > tc.max-tc.max/100 || b <= 0 || a-b < 15*time.Millisecond {
			t.Errorf("%s: remaining times %v then %v", tc.path, a, b)
		}
	}
}

func TestSearchBudgetBatch(t *testing.T) {
	p, _ := newTestProxy(t)
	calls := make(chan string, 8)
	vl := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls <- r.FormValue("timeout")
		fmt.Fprintln(w, `{"count":"0"}`)
	}))
	defer vl.Close()
	p.vl = backend.NewVL(vl.URL)
	body := "{}\n" + `{"size":0,"timeout":"bad"}` + "\n{}\n" + `{"size":0,"timeout":"0ms"}` + "\n{}\n" + `{"size":0,"timeout":"-1"}` + "\n"
	rec := httptest.NewRecorder()
	p.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/logs/_msearch", strings.NewReader(body)))
	if rec.Code != 200 || len(calls) != 1 || <-calls != "" || !strings.Contains(rec.Body.String(), "illegal_argument_exception") ||
		!strings.Contains(rec.Body.String(), "timeout_exception") || !strings.Contains(rec.Body.String(), `"hits"`) {
		t.Errorf("unexpected batch response: %s", rec.Body.String())
	}
}
