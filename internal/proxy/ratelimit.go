package proxy

import (
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"golang.org/x/time/rate"
)

const (
	rateLimitMaxEntries = 10000
	rateLimitStaleAfter = 10 * time.Minute
)

// RateLimiter enforces a per-client-IP token bucket over every proxy route
// except operational endpoints (/health*, /metrics).
type RateLimiter struct {
	rps       float64
	burst     int
	onLimited func()

	mu      sync.Mutex
	clients map[string]*clientLimiter

	// test seams
	now        func() time.Time
	maxEntries int
	staleAfter time.Duration
}

type clientLimiter struct {
	lim      *rate.Limiter
	lastSeen time.Time
}

// NewRateLimiter builds a limiter allowing rps requests/second per client IP
// with the given burst (<=0 defaults to 2×rps, minimum 1). onLimited, when
// non-nil, is invoked once per rejected request (metrics hook).
func NewRateLimiter(rps float64, burst int, onLimited func()) *RateLimiter {
	if burst <= 0 {
		burst = int(2 * rps)
		if burst < 1 {
			burst = 1
		}
	}
	return &RateLimiter{
		rps:        rps,
		burst:      burst,
		onLimited:  onLimited,
		clients:    map[string]*clientLimiter{},
		now:        time.Now,
		maxEntries: rateLimitMaxEntries,
		staleAfter: rateLimitStaleAfter,
	}
}

func (rl *RateLimiter) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if isOpsPath(r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}
		if !rl.allow(clientIP(r)) {
			if rl.onLimited != nil {
				rl.onLimited()
			}
			w.Header().Set("Retry-After", "1")
			writeJSONError(w, http.StatusTooManyRequests, "rate limit exceeded")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func isOpsPath(path string) bool {
	return path == "/metrics" || path == "/openapi.yaml" || path == "/health" || strings.HasPrefix(path, "/health/")
}

func (rl *RateLimiter) allow(ip string) bool {
	rl.mu.Lock()
	defer rl.mu.Unlock()

	c := rl.clients[ip]
	if c == nil {
		if len(rl.clients) >= rl.maxEntries {
			rl.evictStaleLocked()
		}
		c = &clientLimiter{lim: rate.NewLimiter(rate.Limit(rl.rps), rl.burst)}
		rl.clients[ip] = c
	}
	c.lastSeen = rl.now()
	return c.lim.Allow()
}

// evictStaleLocked drops limiters idle past staleAfter; callers hold mu.
func (rl *RateLimiter) evictStaleLocked() {
	cutoff := rl.now().Add(-rl.staleAfter)
	for ip, c := range rl.clients {
		if c.lastSeen.Before(cutoff) {
			delete(rl.clients, ip)
		}
	}
}

// clientIP identifies the caller: first X-Forwarded-For hop, then X-Real-IP,
// then the connection's remote address. Header trust assumes the proxy runs
// behind a load balancer that overwrites client-supplied values.
func clientIP(r *http.Request) string {
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		first, _, _ := strings.Cut(xff, ",")
		if ip := strings.TrimSpace(first); ip != "" {
			return ip
		}
	}
	if rip := r.Header.Get("X-Real-IP"); rip != "" {
		return rip
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
