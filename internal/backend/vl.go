package backend

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"time"

	"example.com/kibana-victorialogs-adapter/internal/tenant"
)

const vlQueryPath = "/select/logsql/query"

var (
	ErrQueryTimeout = errors.New("VictoriaLogs query exceeded its time limit")
	ErrQueryQueue   = errors.New("VictoriaLogs query queue is full")
	ErrTransport    = errors.New("VictoriaLogs transport failure")
)

// VictoriaLogs v1.54 uses HTTP 503 for both failures. Match the known
// diagnostic, never just the status code or an echoed query fragment.
var (
	executionTimeout = regexp.MustCompile(`^the request couldn't be executed in [0-9]+\.[0-9]{3} seconds; possible solutions: to increase -search\.maxQueryDuration=\S+; to pass bigger value to 'timeout' query arg\s*$`)
	queueTimeout     = regexp.MustCompile(`^couldn't start executing the request in [0-9]+\.[0-9]{3} seconds, since -search\.maxConcurrentRequests=[0-9]+ concurrent requests `)
)

const diagnosticTimeout = 250 * time.Millisecond

func responseError(resp *http.Response, cancel context.CancelFunc) error {
	defer resp.Body.Close()
	defer cancel()
	if resp.StatusCode == http.StatusServiceUnavailable {
		const maxDiagnostic = 2048
		// Cancel the HTTP exchange if the diagnostic stalls. This timer
		// starts only after the 503 headers have arrived.
		timer := time.AfterFunc(diagnosticTimeout, cancel)
		defer timer.Stop()
		body, err := io.ReadAll(io.LimitReader(resp.Body, maxDiagnostic+1))
		if err == nil && len(body) <= maxDiagnostic {
			switch {
			case executionTimeout.Match(body):
				return ErrQueryTimeout
			case queueTimeout.Match(body):
				return ErrQueryQueue
			}
		}
	}
	return fmt.Errorf("VL status %d", resp.StatusCode)
}

type queryBody struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (b queryBody) Close() error {
	defer b.cancel()
	return b.ReadCloser.Close()
}

// VLBackend queries VictoriaLogs via its HTTP API.
type VLBackend struct {
	baseURL string
	client  *http.Client
}

// NewVL creates a VLBackend targeting vlURL.
func NewVL(vlURL string) *VLBackend {
	return &VLBackend{baseURL: vlURL, client: &http.Client{}}
}

// Query executes a LogsQL query against VictoriaLogs. limit caps the number of
// returned log rows (mapped to the ES "size"); limit <= 0 leaves it unbounded so
// aggregation/count pipelines see every match. Caller must close the returned body.
func (b *VLBackend) Query(ctx context.Context, logsql string, start, end time.Time, limit int) (io.ReadCloser, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	q := url.Values{"query": {logsql}}
	if deadline, ok := ctx.Deadline(); ok {
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return nil, context.DeadlineExceeded
		}
		// VictoriaLogs clamps this hint to its own maximum. Keep the same
		// context on the HTTP exchange to bound both headers and body reads.
		q.Set("timeout", strconv.FormatInt(remaining.Nanoseconds(), 10)+"ns")
	}
	if !start.IsZero() {
		q.Set("start", start.Format(time.RFC3339Nano))
	}
	if !end.IsZero() {
		q.Set("end", end.Format(time.RFC3339Nano))
	}
	if limit > 0 {
		q.Set("limit", strconv.Itoa(limit))
	}

	endpoint := b.baseURL + vlQueryPath + "?" + q.Encode()
	requestCtx, cancel := context.WithCancel(ctx)
	req, err := http.NewRequestWithContext(requestCtx, http.MethodGet, endpoint, nil)
	if err != nil {
		cancel()
		return nil, fmt.Errorf("build VL request: %w", err)
	}
	// Multi-tenant routing: VL reads the tenant from these headers and
	// defaults to (0,0) when they are absent.
	if t, ok := tenant.FromContext(ctx); ok {
		req.Header.Set("AccountID", strconv.Itoa(t.AccountID))
		req.Header.Set("ProjectID", strconv.Itoa(t.ProjectID))
	}

	resp, err := b.client.Do(req)
	if err != nil {
		cancel()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		// net/http's url.Error contains the complete search URI.
		return nil, ErrTransport
	}
	if resp.StatusCode != http.StatusOK {
		err := responseError(resp, cancel)
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, err
	}
	return queryBody{ReadCloser: resp.Body, cancel: cancel}, nil
}
