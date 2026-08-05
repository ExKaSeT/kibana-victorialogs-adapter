package proxy

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/ekarisky/kibana-victorialogs-adapter/internal/metadata"
	"github.com/ekarisky/kibana-victorialogs-adapter/internal/metrics"
	"github.com/ekarisky/kibana-victorialogs-adapter/internal/query"
	"github.com/ekarisky/kibana-victorialogs-adapter/internal/response"
	"github.com/ekarisky/kibana-victorialogs-adapter/internal/savedobjects"
	"github.com/ekarisky/kibana-victorialogs-adapter/internal/tenant"
)

// LogQuerier is the VictoriaLogs query boundary the proxy depends on.
// *backend.VLBackend satisfies it; the proxy core stays decoupled from the
// concrete backend implementation.
type LogQuerier interface {
	Query(ctx context.Context, logsql string, start, end time.Time, limit int) (io.ReadCloser, error)
}

// Options bundles every dependency the proxy needs.
// Subsequent phases add fields to this struct rather than growing New's signature.
type Options struct {
	VL           LogQuerier
	Translator   *query.Translator
	Metadata     *metadata.Registry
	Logger       *slog.Logger
	Metrics      *metrics.Metrics
	Scrolls      *response.ScrollStore
	SavedObjects *savedobjects.Handler
	Security     http.HandlerFunc
	// StreamThreshold streams _search hits straight to the wire when the
	// requested size is at least this value; 0 disables streaming.
	StreamThreshold int
	// Tenants routes log queries to VictoriaLogs tenants by index pattern;
	// nil (or no matching rule) targets VL's default tenant.
	Tenants *tenant.Resolver
}

type Proxy struct {
	classifier      Classifier
	vl              LogQuerier
	metadata        *metadata.Registry
	metrics         *metrics.Metrics
	logger          *slog.Logger
	translator      *query.Translator
	scrolls         *response.ScrollStore
	savedobjects    *savedobjects.Handler
	security        http.HandlerFunc
	streamThreshold int
	tenants         *tenant.Resolver
}

func New(opts Options) *Proxy {
	return &Proxy{
		classifier:      NewPathClassifier(),
		vl:              opts.VL,
		metadata:        opts.Metadata,
		metrics:         opts.Metrics,
		logger:          opts.Logger,
		translator:      opts.Translator,
		scrolls:         opts.Scrolls,
		savedobjects:    opts.SavedObjects,
		security:        opts.Security,
		streamThreshold: opts.StreamThreshold,
		tenants:         opts.Tenants,
	}
}

func (p *Proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if p.metrics != nil {
		p.metrics.ActiveConnections.Inc()
		defer p.metrics.ActiveConnections.Dec()
	}

	route := p.classifier.Classify(r)
	p.logger.Debug("request classified", "path", r.URL.Path, "route", route)

	routeLabel := route.String()
	p.incRequestsTotal(routeLabel)

	start := time.Now()
	p.dispatch(w, r, route)
	p.observeRequestDuration(routeLabel, time.Since(start))
}

func (p *Proxy) dispatch(w http.ResponseWriter, r *http.Request, route RouteType) {
	switch route {
	case RouteSavedObject:
		if p.savedobjects == nil {
			writeJSONError(w, http.StatusNotFound, "saved objects not configured")
			return
		}
		p.savedobjects.ServeHTTP(w, r)
	case RouteSecurity:
		if p.security == nil {
			writeJSONError(w, http.StatusNotFound, "security handler not configured")
			return
		}
		p.security(w, r)
	case RouteLogQuery:
		p.handleLogQuery(w, r)
	case RouteMetadata:
		p.handleMetadata(w, r)
	case RouteDefault:
		writeJSONError(w, http.StatusNotFound, "no handler for "+r.Method+" "+r.URL.Path)
	}
}

func (p *Proxy) handleMetadata(w http.ResponseWriter, r *http.Request) {
	// Bare PUT /{index} (index creation) is acknowledged — clears Kibana's
	// plugin-index boot warnings without creating a real backing index.
	if isBareIndexCreate(r.Method, r.URL.Path) {
		idx := strings.TrimPrefix(r.URL.Path, "/")
		writeJSON(w, http.StatusOK, map[string]any{
			"acknowledged":        true,
			"shards_acknowledged": true,
			"index":               idx,
		})
		return
	}
	// POST /{index}/_update_by_query and /_delete_by_query on non-saved-object
	// indices are acknowledged as no-ops — VL-backed indices aren't ES-mutable,
	// and this keeps plugin migration tasks (e.g. asset-criticality) quiet.
	if op, ok := indexWriteOp(r.Method, r.URL.Path); ok {
		writeJSON(w, http.StatusOK, indexWriteOpAck(op))
		return
	}
	// PUT /{index}/_settings (e.g. a plugin marking its index hidden) is acked.
	if isIndexSettingsUpdate(r.Method, r.URL.Path) {
		writeJSON(w, http.StatusOK, map[string]any{"acknowledged": true})
		return
	}
	h := p.metadata.Handler(r.URL.Path)
	if h == nil {
		writeJSONError(w, http.StatusNotFound, "unknown metadata endpoint")
		return
	}
	if err := h(w, r); err != nil {
		p.logger.Error("metadata handler", "path", r.URL.Path, "error", err)
	}
}
