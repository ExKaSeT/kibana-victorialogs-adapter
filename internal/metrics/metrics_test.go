package metrics

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
)

// newTestMetrics creates a Metrics instance with a fresh registry for testing.
func newTestMetrics(t *testing.T) *Metrics {
	t.Helper()
	reg := prometheus.NewRegistry()
	m, err := NewWithRegisterer(reg)
	if err != nil {
		t.Fatalf("NewWithRegisterer() error = %v", err)
	}
	return m
}

func TestNewRegistersAllMetrics(t *testing.T) {
	m := newTestMetrics(t)

	if m.RequestsTotal == nil {
		t.Error("RequestsTotal should not be nil")
	}
	if m.TranslationErrors == nil {
		t.Error("TranslationErrors should not be nil")
	}
	if m.BackendRequestsTotal == nil {
		t.Error("BackendRequestsTotal should not be nil")
	}
	if m.BackendErrorsTotal == nil {
		t.Error("BackendErrorsTotal should not be nil")
	}
	if m.FieldCacheHits == nil {
		t.Error("FieldCacheHits should not be nil")
	}
	if m.RequestDuration == nil {
		t.Error("RequestDuration should not be nil")
	}
	if m.TranslationDuration == nil {
		t.Error("TranslationDuration should not be nil")
	}
	if m.ActiveConnections == nil {
		t.Error("ActiveConnections should not be nil")
	}
}

func TestCounterVecIncrement(t *testing.T) {
	m := newTestMetrics(t)

	tests := []struct {
		name   string
		metric *prometheus.CounterVec
		labels prometheus.Labels
	}{
		{
			name:   "RequestsTotal with route_type",
			metric: m.RequestsTotal,
			labels: prometheus.Labels{"route_type": "log_query"},
		},
		{
			name:   "TranslationErrors with error_type",
			metric: m.TranslationErrors,
			labels: prometheus.Labels{"error_type": "parse"},
		},
		{
			name:   "BackendRequestsTotal with backend=vl",
			metric: m.BackendRequestsTotal,
			labels: prometheus.Labels{"backend": "vl"},
		},
		{
			name:   "BackendRequestsTotal with backend=es",
			metric: m.BackendRequestsTotal,
			labels: prometheus.Labels{"backend": "es"},
		},
		{
			name:   "BackendErrorsTotal with backend=vl",
			metric: m.BackendErrorsTotal,
			labels: prometheus.Labels{"backend": "vl"},
		},
		{
			name:   "FieldCacheHits with result=hit",
			metric: m.FieldCacheHits,
			labels: prometheus.Labels{"result": "hit"},
		},
		{
			name:   "FieldCacheHits with result=miss",
			metric: m.FieldCacheHits,
			labels: prometheus.Labels{"result": "miss"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			before := testutil.ToFloat64(tt.metric.With(tt.labels))
			tt.metric.With(tt.labels).Inc()
			after := testutil.ToFloat64(tt.metric.With(tt.labels))
			if after != before+1 {
				t.Errorf("expected %v, got %v", before+1, after)
			}
		})
	}
}

func TestHistogramVecObserve(t *testing.T) {
	m := newTestMetrics(t)

	t.Run("RequestDuration", func(t *testing.T) {
		m.RequestDuration.WithLabelValues("log_query").Observe(0.5)
		count := testutil.CollectAndCount(m.RequestDuration)
		if count == 0 {
			t.Error("expected metric to be collected")
		}
	})

	t.Run("TranslationDuration", func(t *testing.T) {
		m.TranslationDuration.WithLabelValues("dsl").Observe(0.1)
		count := testutil.CollectAndCount(m.TranslationDuration)
		if count == 0 {
			t.Error("expected metric to be collected")
		}
	})
}

func TestGaugeSetIncDec(t *testing.T) {
	m := newTestMetrics(t)

	// Set
	m.ActiveConnections.Set(10)
	if v := testutil.ToFloat64(m.ActiveConnections); v != 10 {
		t.Errorf("expected 10, got %v", v)
	}

	// Inc
	m.ActiveConnections.Inc()
	if v := testutil.ToFloat64(m.ActiveConnections); v != 11 {
		t.Errorf("expected 11, got %v", v)
	}

	// Dec
	m.ActiveConnections.Dec()
	if v := testutil.ToFloat64(m.ActiveConnections); v != 10 {
		t.Errorf("expected 10, got %v", v)
	}
}

func TestHandlerReturnsNonNil(t *testing.T) {
	m := newTestMetrics(t)
	h := m.Handler()
	if h == nil {
		t.Error("Handler() should return non-nil http.Handler")
	}
}

func TestHandlerServesPrometheusFormat(t *testing.T) {
	m := newTestMetrics(t)

	// Increment some metrics so they appear in output
	m.RequestsTotal.WithLabelValues("saved_object").Inc()
	m.ActiveConnections.Set(5)

	req := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	rec := httptest.NewRecorder()
	m.Handler().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Errorf("expected status 200, got %d", rec.Code)
	}

	body := rec.Body.String()
	if !strings.Contains(body, "kibana_proxy_requests_total") {
		t.Error("response should contain kibana_proxy_requests_total metric")
	}
	if !strings.Contains(body, "kibana_proxy_active_connections") {
		t.Error("response should contain kibana_proxy_active_connections metric")
	}
}

func TestMetricNames(t *testing.T) {
	m := newTestMetrics(t)

	expectedNames := []string{
		"kibana_proxy_requests_total",
		"kibana_proxy_request_duration_seconds",
		"kibana_proxy_translation_duration_seconds",
		"kibana_proxy_translation_errors_total",
		"kibana_proxy_backend_requests_total",
		"kibana_proxy_backend_errors_total",
		"kibana_proxy_field_cache_hits_total",
		"kibana_proxy_active_connections",
	}

	// Increment/observe all metrics so they appear in output
	m.RequestsTotal.WithLabelValues("default").Inc()
	m.RequestDuration.WithLabelValues("default").Observe(0.1)
	m.TranslationDuration.WithLabelValues("default").Observe(0.1)
	m.TranslationErrors.WithLabelValues("default").Inc()
	m.BackendRequestsTotal.WithLabelValues("vl").Inc()
	m.BackendErrorsTotal.WithLabelValues("vl").Inc()
	m.FieldCacheHits.WithLabelValues("hit").Inc()
	m.ActiveConnections.Set(1)

	req := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	rec := httptest.NewRecorder()
	m.Handler().ServeHTTP(rec, req)
	body := rec.Body.String()

	for _, name := range expectedNames {
		if !strings.Contains(body, name) {
			t.Errorf("metrics output should contain %q", name)
		}
	}
}
