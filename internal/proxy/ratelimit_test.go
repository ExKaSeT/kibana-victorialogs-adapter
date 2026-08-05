package proxy

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func okHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
}

func limitedRequest(h http.Handler, remoteAddr string, headers map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, "/logs/_search", nil)
	req.RemoteAddr = remoteAddr
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestRateLimiterAllowsThenBlocks(t *testing.T) {
	rl := NewRateLimiter(1, 1, nil)
	h := rl.Middleware(okHandler())

	if rec := limitedRequest(h, "10.0.0.1:1234", nil); rec.Code != http.StatusOK {
		t.Fatalf("first request = %d, want 200", rec.Code)
	}
	rec := limitedRequest(h, "10.0.0.1:1234", nil)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("second request = %d, want 429", rec.Code)
	}
	if rec.Header().Get("Retry-After") == "" {
		t.Error("429 must carry Retry-After")
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", ct)
	}
}

func TestRateLimiterIsolatesClients(t *testing.T) {
	rl := NewRateLimiter(1, 1, nil)
	h := rl.Middleware(okHandler())

	if rec := limitedRequest(h, "10.0.0.1:1234", nil); rec.Code != http.StatusOK {
		t.Fatalf("client A = %d, want 200", rec.Code)
	}
	if rec := limitedRequest(h, "10.0.0.2:1234", nil); rec.Code != http.StatusOK {
		t.Fatalf("client B = %d, want 200 (own bucket)", rec.Code)
	}
}

func TestRateLimiterUsesForwardedFor(t *testing.T) {
	rl := NewRateLimiter(1, 1, nil)
	h := rl.Middleware(okHandler())

	hdr := map[string]string{"X-Forwarded-For": "1.2.3.4, 5.6.7.8"}
	if rec := limitedRequest(h, "10.0.0.1:1", hdr); rec.Code != http.StatusOK {
		t.Fatalf("first = %d, want 200", rec.Code)
	}
	// Same origin IP via a different proxy hop must share the bucket.
	if rec := limitedRequest(h, "10.0.0.9:9", hdr); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("second = %d, want 429 keyed on first XFF hop", rec.Code)
	}
}

func TestRateLimiterExemptsOpsEndpoints(t *testing.T) {
	rl := NewRateLimiter(1, 1, nil)
	h := rl.Middleware(okHandler())

	for _, path := range []string{"/health", "/health/ready", "/metrics"} {
		for i := 0; i < 3; i++ {
			req := httptest.NewRequest(http.MethodGet, path, nil)
			req.RemoteAddr = "10.0.0.1:1234"
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("%s request %d = %d, want always 200", path, i, rec.Code)
			}
		}
	}
}

func TestRateLimiterCallsOnLimited(t *testing.T) {
	calls := 0
	rl := NewRateLimiter(1, 1, func() { calls++ })
	h := rl.Middleware(okHandler())

	limitedRequest(h, "10.0.0.1:1234", nil)
	limitedRequest(h, "10.0.0.1:1234", nil)
	if calls != 1 {
		t.Errorf("onLimited calls = %d, want 1", calls)
	}
}

func TestRateLimiterEvictsStaleClients(t *testing.T) {
	rl := NewRateLimiter(1, 1, nil)
	rl.maxEntries = 2
	base := time.Now()
	rl.now = func() time.Time { return base }

	h := rl.Middleware(okHandler())
	limitedRequest(h, "10.0.0.1:1", nil)
	limitedRequest(h, "10.0.0.2:1", nil)

	// Advance past staleness; the third client triggers eviction of the idle two.
	rl.now = func() time.Time { return base.Add(rl.staleAfter + time.Second) }
	limitedRequest(h, "10.0.0.3:1", nil)

	rl.mu.Lock()
	n := len(rl.clients)
	rl.mu.Unlock()
	if n != 1 {
		t.Errorf("clients after eviction = %d, want 1", n)
	}
}

func TestClientIP(t *testing.T) {
	tests := []struct {
		name   string
		remote string
		hdr    map[string]string
		want   string
	}{
		{"remote addr", "10.1.2.3:5555", nil, "10.1.2.3"},
		{"x-forwarded-for first hop", "10.0.0.1:1", map[string]string{"X-Forwarded-For": "1.2.3.4, 9.9.9.9"}, "1.2.3.4"},
		{"x-real-ip fallback", "10.0.0.1:1", map[string]string{"X-Real-IP": "4.3.2.1"}, "4.3.2.1"},
		{"ipv6 remote", "[::1]:9200", nil, "::1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			req.RemoteAddr = tt.remote
			for k, v := range tt.hdr {
				req.Header.Set(k, v)
			}
			if got := clientIP(req); got != tt.want {
				t.Errorf("clientIP() = %q, want %q", got, tt.want)
			}
		})
	}
}
