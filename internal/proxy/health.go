package proxy

import (
	"context"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
)

const readinessProbeTimeout = 2 * time.Second

// RegisterHealth mounts /health (liveness) and /health/ready (readiness) on r.
// esURL and vlURL are passed by pointer so Phase 4.11 can pass nil for esURL to skip it.
func RegisterHealth(r chi.Router, esURL, vlURL *string, gate *ShutdownGate) {
	r.Get("/health", liveness)
	r.Get("/health/ready", readiness(esURL, vlURL, gate))
}

func liveness(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func readiness(esURL, vlURL *string, gate *ShutdownGate) http.HandlerFunc {
	return func(w http.ResponseWriter, req *http.Request) {
		if gate != nil && gate.Active() {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "shutting_down"})
			return
		}

		ctx, cancel := context.WithTimeout(req.Context(), readinessProbeTimeout)
		defer cancel()

		body := map[string]any{}
		// Always probe both configured backends so the response reflects each one's state.
		esOK := probeInto(ctx, body, "es", esURL)
		vlOK := probeInto(ctx, body, "vl", vlURL)

		status := http.StatusOK
		if !esOK || !vlOK {
			status = http.StatusServiceUnavailable
		}
		writeJSON(w, status, body)
	}
}

// probeInto probes target if configured, records the result under name in body,
// and reports whether the backend (or its absence) is healthy.
func probeInto(ctx context.Context, body map[string]any, name string, target *string) bool {
	if target == nil || *target == "" {
		return true
	}
	up := probe(ctx, *target)
	body[name] = up
	return up
}

func probe(ctx context.Context, rawURL string) bool {
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, rawURL, nil)
	if err != nil {
		return false
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return false
	}
	resp.Body.Close()
	return resp.StatusCode < 500
}
