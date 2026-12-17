package backend

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"example.com/kibana-victorialogs-adapter/internal/tenant"
)

func TestVLDiagnosticTimeBound(t *testing.T) {
	for _, boundedSearch := range []bool{false, true} {
		name := "no search deadline"
		if boundedSearch {
			name = "shorter search deadline"
		}
		t.Run(name, func(t *testing.T) {
			closed := make(chan struct{})
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusServiceUnavailable)
				if _, err := w.Write([]byte("incomplete private diagnostic")); err != nil {
					t.Errorf("write diagnostic: %v", err)
				}
				w.(http.Flusher).Flush()
				select {
				case <-r.Context().Done():
					close(closed)
				case <-time.After(2 * time.Second):
				}
			}))
			defer srv.Close()
			ctx := t.Context()
			if boundedSearch {
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, 100*time.Millisecond)
				defer cancel()
			}
			start := time.Now()
			_, err := NewVL(srv.URL).Query(ctx, "*", time.Time{}, time.Time{}, 0)
			if time.Since(start) > time.Second || err == nil || strings.Contains(err.Error(), "private") || errors.Is(err, ErrQueryTimeout) || errors.Is(err, ErrQueryQueue) {
				t.Errorf("diagnostic took %v; error = %v", time.Since(start), err)
			}
			select {
			case <-closed:
			case <-time.After(time.Second):
				t.Error("diagnostic connection was not closed promptly")
			}
		})
	}
}

func TestVLDiagnosticClassification(t *testing.T) {
	const execution = "the request couldn't be executed in 0.002 seconds; possible solutions: to increase -search.maxQueryDuration=1s; to pass bigger value to 'timeout' query arg"
	const queue = "couldn't start executing the request in 1.000 seconds, since -search.maxConcurrentRequests=1 concurrent requests are already executed"
	for _, tc := range []struct {
		name, diagnostic string
		want             error
	}{
		{"execution", execution, ErrQueryTimeout},
		{"queue", queue, ErrQueryQueue},
		{"truncated", execution[:len(execution)-4], nil},
		{"oversized", queue + strings.Repeat("x", 2048), nil},
		{"unknown", "private detail", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				http.Error(w, tc.diagnostic, http.StatusServiceUnavailable)
			}))
			defer srv.Close()
			_, err := NewVL(srv.URL).Query(t.Context(), "*", time.Time{}, time.Time{}, 0)
			if tc.want != nil {
				if !errors.Is(err, tc.want) {
					t.Errorf("error = %v, want %v", err, tc.want)
				}
			} else if err == nil || err.Error() != "VL status 503" {
				t.Errorf("error = %v, want generic status error", err)
			}
		})
	}
}

func TestVLSuccessfulQueryOutlivesDiagnosticTimeout(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(diagnosticTimeout + 50*time.Millisecond)
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		time.Sleep(diagnosticTimeout + 50*time.Millisecond)
		if _, err := w.Write([]byte("result")); err != nil {
			t.Errorf("write result: %v", err)
		}
	}))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	body, err := NewVL(srv.URL).Query(ctx, "*", time.Time{}, time.Time{}, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer body.Close()
	data, err := io.ReadAll(body)
	if err != nil || string(data) != "result" {
		t.Errorf("successful body = %q, err = %v", data, err)
	}
}

func TestVLBackend_Query(t *testing.T) {
	cases := []struct {
		name       string
		serverCode int
		serverBody string
		logsql     string
		wantErr    bool
		checkBody  bool
	}{
		{
			name:       "success returns body",
			serverCode: http.StatusOK,
			serverBody: `{"_time":"2026-05-25","level":"info"}` + "\n",
			logsql:     "*",
			checkBody:  true,
		},
		{
			name:       "non-200 returns error",
			serverCode: http.StatusServiceUnavailable,
			logsql:     "*",
			wantErr:    true,
		},
		{
			name:       "sends query param",
			serverCode: http.StatusOK,
			serverBody: "\n",
			logsql:     "level:error",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != vlQueryPath {
					t.Errorf("unexpected path: %s", r.URL.Path)
				}
				if q := r.URL.Query().Get("query"); q == "" {
					t.Error("missing query param")
				}
				w.WriteHeader(tc.serverCode)
				_, _ = w.Write([]byte(tc.serverBody))
			}))
			defer srv.Close()

			body, err := NewVL(srv.URL).Query(context.Background(), tc.logsql, time.Time{}, time.Time{}, 0)
			if tc.wantErr {
				if err == nil {
					t.Fatal("expected error, got nil")
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			defer body.Close()
			if tc.checkBody {
				data, _ := io.ReadAll(body)
				if len(data) == 0 {
					t.Error("expected non-empty response body")
				}
			}
		})
	}
}

func TestVLBackend_Query_WithTimeRange(t *testing.T) {
	var gotQuery, gotStart, gotEnd string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotQuery = r.URL.Query().Get("query")
		gotStart = r.URL.Query().Get("start")
		gotEnd = r.URL.Query().Get("end")
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	start := time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)
	end := time.Date(2026, 5, 2, 0, 0, 0, 0, time.UTC)
	body, err := NewVL(srv.URL).Query(context.Background(), "level:error", start, end, 0)
	if err != nil {
		t.Fatal(err)
	}
	body.Close()

	if gotQuery != "level:error" {
		t.Errorf("query = %q, want level:error", gotQuery)
	}
	if gotStart == "" {
		t.Error("start param should be set")
	}
	if gotEnd == "" {
		t.Error("end param should be set")
	}
}

func TestVLBackend_Query_TenantHeaders(t *testing.T) {
	var gotAccount, gotProject string
	var accountPresent bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAccount = r.Header.Get("AccountID")
		gotProject = r.Header.Get("ProjectID")
		_, accountPresent = r.Header["Accountid"]
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	ctx := tenant.NewContext(context.Background(), tenant.Tenant{AccountID: 12, ProjectID: 34})
	body, err := NewVL(srv.URL).Query(ctx, "*", time.Time{}, time.Time{}, 0)
	if err != nil {
		t.Fatal(err)
	}
	body.Close()
	if gotAccount != "12" || gotProject != "34" {
		t.Errorf("tenant headers = %q/%q, want 12/34", gotAccount, gotProject)
	}

	body, err = NewVL(srv.URL).Query(context.Background(), "*", time.Time{}, time.Time{}, 0)
	if err != nil {
		t.Fatal(err)
	}
	body.Close()
	if accountPresent {
		t.Error("AccountID header must be absent without a tenant in ctx")
	}
}

func TestVLBackend_Query_WithLimit(t *testing.T) {
	cases := []struct {
		name      string
		limit     int
		wantParam string
	}{
		{"positive limit sent to VL", 500, "500"},
		{"zero limit omitted (unbounded)", 0, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var gotLimit string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gotLimit = r.URL.Query().Get("limit")
				w.WriteHeader(http.StatusOK)
			}))
			defer srv.Close()

			body, err := NewVL(srv.URL).Query(context.Background(), "*", time.Time{}, time.Time{}, tc.limit)
			if err != nil {
				t.Fatal(err)
			}
			body.Close()

			if gotLimit != tc.wantParam {
				t.Errorf("limit param = %q, want %q", gotLimit, tc.wantParam)
			}
		})
	}
}
