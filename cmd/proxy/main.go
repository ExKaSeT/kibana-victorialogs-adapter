package main

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"os"

	"github.com/go-chi/chi/v5"
	chimw "github.com/go-chi/chi/v5/middleware"
	clientv3 "go.etcd.io/etcd/client/v3"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"

	"github.com/ekarisky/kibana-victorialogs-adapter/internal/backend"
	"github.com/ekarisky/kibana-victorialogs-adapter/internal/cache"
	"github.com/ekarisky/kibana-victorialogs-adapter/internal/config"
	"github.com/ekarisky/kibana-victorialogs-adapter/internal/metadata"
	"github.com/ekarisky/kibana-victorialogs-adapter/internal/metrics"
	"github.com/ekarisky/kibana-victorialogs-adapter/internal/proxy"
	"github.com/ekarisky/kibana-victorialogs-adapter/internal/query"
	"github.com/ekarisky/kibana-victorialogs-adapter/internal/response"
	"github.com/ekarisky/kibana-victorialogs-adapter/internal/savedobjects"
	"github.com/ekarisky/kibana-victorialogs-adapter/internal/telemetry"
	"github.com/ekarisky/kibana-victorialogs-adapter/internal/tenant"
)

const defaultStream = "logs"

func main() {
	cfg, err := config.LoadAuto()
	if err != nil {
		fmt.Fprintf(os.Stderr, "load config: %v\n", err)
		os.Exit(1)
	}
	if err := cfg.Validate(); err != nil {
		fmt.Fprintf(os.Stderr, "invalid config: %v\n", err)
		os.Exit(1)
	}

	logger := proxy.NewLogger(os.Stdout, cfg.Logging.Level, cfg.Logging.Format)
	slog.SetDefault(logger)

	ctx := context.Background()
	otelShutdown, err := telemetry.Setup(ctx, cfg.Telemetry.OTLPEndpoint, cfg.Telemetry.ServiceName, cfg.Telemetry.ServiceVersion)
	if err != nil {
		fatal(logger, "telemetry setup", err)
	}

	store, err := openStore(cfg)
	if err != nil {
		fatal(logger, "open savedobjects store", err)
	}
	logger.Info("saved-object store ready", "backend", cfg.Store.Backend)

	vl := backend.NewVL(cfg.Backends.VictoriaLogs.URL)

	fieldCache := cache.NewFieldCache(cache.Config{
		VLURL:      cfg.Backends.VictoriaLogs.URL,
		TTL:        cfg.FieldCache.TTL,
		MaxEntries: cfg.FieldCache.MaxEntries,
	})
	registry := metadata.NewRegistry(metadata.RegistryConfig{
		Cache:   fieldCache,
		Streams: []string{defaultStream},
		Version: cfg.ESVersion,
	})

	m := metrics.New()
	p := proxy.New(proxy.Options{
		VL:              vl,
		Translator:      query.New(),
		Metadata:        registry,
		Logger:          logger,
		Metrics:         m,
		Scrolls:         response.NewScrollStore(cfg.SavedObjects.ScrollTTL),
		SavedObjects:    savedobjects.NewHandler(store),
		Security:        metadata.SecurityHandler,
		StreamThreshold: cfg.Search.StreamThreshold,
		Tenants:         tenantResolver(cfg.Tenants),
	})

	gate := &proxy.ShutdownGate{}
	r := chi.NewRouter()
	r.Use(chimw.Recoverer)
	r.Use(proxy.RequestID)
	r.Use(proxy.ElasticProduct)
	r.Use(proxy.AccessLog(logger))
	if cfg.RateLimit.RPS > 0 {
		limiter := proxy.NewRateLimiter(cfg.RateLimit.RPS, cfg.RateLimit.Burst, m.RateLimitedTotal.Inc)
		r.Use(limiter.Middleware)
		logger.Info("rate limiting enabled", "rps", cfg.RateLimit.RPS, "burst", cfg.RateLimit.Burst)
	}
	r.Use(func(next http.Handler) http.Handler {
		return otelhttp.NewHandler(next, cfg.Telemetry.ServiceName)
	})
	proxy.RegisterHealth(r, nil, &cfg.Backends.VictoriaLogs.URL, gate)
	r.Handle("/metrics", m.Handler())
	r.Get("/_savedobjects/backup", savedobjects.BackupHandler(store))
	proxy.RegisterOpenAPI(r)
	r.Handle("/*", p)

	addr := fmt.Sprintf("%s:%d", cfg.Listen.Address, cfg.Listen.Port)
	srv := &http.Server{Addr: addr, Handler: r}

	go func() {
		logger.Info("starting kibana-victorialogs-adapter", "addr", addr,
			"victorialogs", cfg.Backends.VictoriaLogs.URL)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			fatal(logger, "server error", err)
		}
	}()

	proxy.AwaitSignal(srv, gate, func(ctx context.Context) error {
		if err := store.Close(); err != nil {
			logger.Error("bolt close", "error", err)
		}
		return otelShutdown(ctx)
	}, logger)
}

func fatal(logger *slog.Logger, msg string, err error) {
	logger.Error(msg, "error", err)
	os.Exit(1)
}

// openStore builds the saved-object store for the configured backend:
// embedded bolt file (default), ephemeral memory, or a shared etcd cluster.
func openStore(cfg *config.Config) (*savedobjects.Store, error) {
	switch cfg.Store.Backend {
	case "memory":
		return savedobjects.NewWithEngine(savedobjects.NewMemoryEngine()), nil
	case "etcd":
		cli, err := clientv3.New(clientv3.Config{
			Endpoints:   cfg.Store.EtcdEndpoints,
			DialTimeout: cfg.Store.EtcdDialTimeout,
		})
		if err != nil {
			return nil, fmt.Errorf("etcd client: %w", err)
		}
		return savedobjects.NewWithEngine(savedobjects.NewEtcdEngine(cli, cli)), nil
	default:
		return savedobjects.Open(cfg.SavedObjects.BoltPath)
	}
}

// tenantResolver builds the index→VL-tenant resolver, or nil when no rules
// are configured (single-tenant deployment).
func tenantResolver(rules []config.TenantRule) *tenant.Resolver {
	if len(rules) == 0 {
		return nil
	}
	out := make([]tenant.Rule, 0, len(rules))
	for _, r := range rules {
		out = append(out, tenant.Rule{
			Pattern: r.IndexPattern,
			Tenant:  tenant.Tenant{AccountID: r.AccountID, ProjectID: r.ProjectID},
		})
	}
	return tenant.NewResolver(out)
}
