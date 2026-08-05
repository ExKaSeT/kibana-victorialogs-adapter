package backend

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/ekarisky/kibana-victorialogs-adapter/internal/tenant"
)

const vlQueryPath = "/select/logsql/query"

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
	q := url.Values{"query": {logsql}}
	if !start.IsZero() {
		q.Set("start", start.Format(time.RFC3339))
	}
	if !end.IsZero() {
		q.Set("end", end.Format(time.RFC3339))
	}
	if limit > 0 {
		q.Set("limit", strconv.Itoa(limit))
	}

	endpoint := b.baseURL + vlQueryPath + "?" + q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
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
		return nil, fmt.Errorf("VL request: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("VL status %d", resp.StatusCode)
	}
	return resp.Body, nil
}
