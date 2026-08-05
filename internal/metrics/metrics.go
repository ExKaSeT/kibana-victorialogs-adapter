package metrics

import (
	"net/http"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

type Metrics struct {
	RequestsTotal        *prometheus.CounterVec
	TranslationErrors    *prometheus.CounterVec
	BackendRequestsTotal *prometheus.CounterVec
	BackendErrorsTotal   *prometheus.CounterVec
	FieldCacheHits       *prometheus.CounterVec

	RequestDuration     *prometheus.HistogramVec
	TranslationDuration *prometheus.HistogramVec

	ActiveConnections prometheus.Gauge
	RateLimitedTotal  prometheus.Counter

	gatherer prometheus.Gatherer
}

func New() *Metrics {
	m, err := NewWithRegisterer(prometheus.DefaultRegisterer)
	if err != nil {
		panic(err)
	}
	return m
}

func NewWithRegisterer(reg prometheus.Registerer) (*Metrics, error) {
	newCounter := func(name, help string, labels ...string) *prometheus.CounterVec {
		return prometheus.NewCounterVec(prometheus.CounterOpts{Name: name, Help: help}, labels)
	}
	newHistogram := func(name, help string, labels ...string) *prometheus.HistogramVec {
		return prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    name,
			Help:    help,
			Buckets: prometheus.DefBuckets,
		}, labels)
	}

	m := &Metrics{
		RequestsTotal:        newCounter("kibana_proxy_requests_total", "Total number of requests processed by the proxy.", "route_type"),
		TranslationErrors:    newCounter("kibana_proxy_translation_errors_total", "Total number of translation errors.", "error_type"),
		BackendRequestsTotal: newCounter("kibana_proxy_backend_requests_total", "Total number of requests to backend services.", "backend"),
		BackendErrorsTotal:   newCounter("kibana_proxy_backend_errors_total", "Total number of errors from backend services.", "backend"),
		FieldCacheHits:       newCounter("kibana_proxy_field_cache_hits_total", "Total number of field cache hits and misses.", "result"),
		RequestDuration:      newHistogram("kibana_proxy_request_duration_seconds", "Duration of proxy requests in seconds.", "route_type"),
		TranslationDuration:  newHistogram("kibana_proxy_translation_duration_seconds", "Duration of query translation in seconds.", "query_type"),
		ActiveConnections: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "kibana_proxy_active_connections",
			Help: "Number of currently active connections.",
		}),
		RateLimitedTotal: prometheus.NewCounter(prometheus.CounterOpts{
			Name: "kibana_proxy_rate_limited_total",
			Help: "Total number of requests rejected by the per-IP rate limiter.",
		}),
	}

	collectors := []prometheus.Collector{
		m.RequestsTotal,
		m.TranslationErrors,
		m.BackendRequestsTotal,
		m.BackendErrorsTotal,
		m.FieldCacheHits,
		m.RequestDuration,
		m.TranslationDuration,
		m.ActiveConnections,
		m.RateLimitedTotal,
	}

	for _, c := range collectors {
		if err := reg.Register(c); err != nil {
			return nil, err
		}
	}

	if gr, ok := reg.(prometheus.Gatherer); ok {
		m.gatherer = gr
	} else {
		m.gatherer = prometheus.DefaultGatherer
	}

	return m, nil
}

func (m *Metrics) Handler() http.Handler {
	return promhttp.HandlerFor(m.gatherer, promhttp.HandlerOpts{})
}
