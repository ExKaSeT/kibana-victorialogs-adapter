package proxy

import "time"

// Metric helpers below are no-ops when p.metrics is nil, keeping call sites uncluttered.

func (p *Proxy) incRequestsTotal(routeLabel string) {
	if p.metrics != nil {
		p.metrics.RequestsTotal.WithLabelValues(routeLabel).Inc()
	}
}

func (p *Proxy) observeRequestDuration(routeLabel string, d time.Duration) {
	if p.metrics != nil {
		p.metrics.RequestDuration.WithLabelValues(routeLabel).Observe(d.Seconds())
	}
}

func (p *Proxy) incBackendRequests(backend string) {
	if p.metrics != nil {
		p.metrics.BackendRequestsTotal.WithLabelValues(backend).Inc()
	}
}

func (p *Proxy) incBackendErrors(backend string) {
	if p.metrics != nil {
		p.metrics.BackendErrorsTotal.WithLabelValues(backend).Inc()
	}
}

func (p *Proxy) incTranslationErrors(errorType string) {
	if p.metrics != nil {
		p.metrics.TranslationErrors.WithLabelValues(errorType).Inc()
	}
}

func (p *Proxy) observeTranslationDuration(queryType string, d time.Duration) {
	if p.metrics != nil {
		p.metrics.TranslationDuration.WithLabelValues(queryType).Observe(d.Seconds())
	}
}
