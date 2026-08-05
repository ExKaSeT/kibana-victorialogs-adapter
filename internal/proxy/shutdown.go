package proxy

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"sync/atomic"
	"syscall"
	"time"
)

const drainTimeout = 20 * time.Second

// ShutdownGate tracks whether a graceful shutdown is in progress.
type ShutdownGate struct{ shuttingDown atomic.Bool }

func (g *ShutdownGate) Begin()       { g.shuttingDown.Store(true) }
func (g *ShutdownGate) Active() bool { return g.shuttingDown.Load() }

// AwaitSignal blocks until SIGTERM/SIGINT, then drains the server within drainTimeout.
func AwaitSignal(srv *http.Server, gate *ShutdownGate, onShutdown func(context.Context) error, logger *slog.Logger) {
	waitForSignal()
	logger.Info("shutdown signal received")
	gate.Begin()

	ctx, cancel := context.WithTimeout(context.Background(), drainTimeout)
	defer cancel()

	if err := srv.Shutdown(ctx); err != nil {
		logger.Error("http shutdown", "error", err)
	}
	if onShutdown == nil {
		return
	}
	if err := onShutdown(ctx); err != nil {
		logger.Error("resource shutdown", "error", err)
	}
}

func waitForSignal() {
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	<-sig
}
