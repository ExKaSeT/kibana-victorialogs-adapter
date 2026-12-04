package main

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"

	"github.com/go-chi/chi/v5"
	chimw "github.com/go-chi/chi/v5/middleware"

	"example.com/kibana-victorialogs-adapter/internal/backend"
	"example.com/kibana-victorialogs-adapter/internal/cache"
	"example.com/kibana-victorialogs-adapter/internal/config"
	"example.com/kibana-victorialogs-adapter/internal/metadata"
	"example.com/kibana-victorialogs-adapter/internal/metrics"
	"example.com/kibana-victorialogs-adapter/internal/proxy"
	"example.com/kibana-victorialogs-adapter/internal/query"
	"example.com/kibana-victorialogs-adapter/internal/response"
	"example.com/kibana-victorialogs-adapter/internal/savedobjects"
	"example.com/kibana-victorialogs-adapter/internal/tenant"
)

const defaultStream = "logs"

func main() {
	cfg, err := config.Load()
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

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()
	if err := run(ctx, cfg, logger); err != nil {
		logger.Error("adapter stopped", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, cfg *config.Config, logger *slog.Logger) error {
	store, err := savedobjects.Open(cfg.SavedObjects.BoltPath)
	if err != nil {
		return fmt.Errorf("open saved objects: %w", err)
	}
	defer func() {
		if err := store.Close(); err != nil {
			logger.Error("close saved objects", "error", err)
		}
	}()

	vl := backend.NewVL(cfg.Backends.VictoriaLogs.URL)

	fieldCache := cache.NewFieldCache(cache.Config{
		VLURL:      cfg.Backends.VictoriaLogs.URL,
		TTL:        cfg.FieldCache.TTL,
		MaxEntries: cfg.FieldCache.MaxEntries,
	})
	registry := metadata.NewRegistry(metadata.RegistryConfig{
		Cache:         fieldCache,
		Streams:       []string{defaultStream},
		Version:       cfg.ESVersion,
		IndexMappings: store.IndexMappings,
		StreamFields:  cfg.Search.StreamFields,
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
	proxy.RegisterHealth(r, nil, &cfg.Backends.VictoriaLogs.URL, gate)
	r.Handle("/metrics", m.Handler())
	r.Get("/_savedobjects/backup", savedobjects.BackupHandler(store))
	proxy.RegisterOpenAPI(r)
	r.Handle("/*", p)

	addr := fmt.Sprintf("%s:%d", cfg.Listen.Address, cfg.Listen.Port)
	srv := &http.Server{Addr: addr, Handler: r}

	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("listen: %w", err)
	}
	logger.Info("starting kibana-victorialogs-adapter", "addr", addr)
	return proxy.Serve(ctx, srv, ln, gate)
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
