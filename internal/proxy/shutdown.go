package proxy

import (
	"context"
	"errors"
	"net"
	"net/http"
	"sync/atomic"
	"time"
)

const drainTimeout = 20 * time.Second

// ShutdownGate tracks whether a graceful shutdown is in progress.
type ShutdownGate struct{ shuttingDown atomic.Bool }

func (g *ShutdownGate) Begin()       { g.shuttingDown.Store(true) }
func (g *ShutdownGate) Active() bool { return g.shuttingDown.Load() }

// Serve returns after the listener fails or the shutdown signal's context
// is canceled and pending HTTP requests have drained.
func Serve(ctx context.Context, srv *http.Server, ln net.Listener, gate *ShutdownGate) error {
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ln) }()

	var serveErr error
	select {
	case serveErr = <-done:
	case <-ctx.Done():
	}
	gate.Begin()
	drain, cancel := context.WithTimeout(context.Background(), drainTimeout)
	defer cancel()
	if err := srv.Shutdown(drain); err != nil {
		return errors.Join(serveErr, err, srv.Close())
	}
	return serveErr
}
