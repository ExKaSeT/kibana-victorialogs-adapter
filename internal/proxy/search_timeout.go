package proxy

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
)

var errSearchTime = errors.New("invalid search timeout: use a non-negative duration or -1")

var searchUnits = map[string]time.Duration{
	"d": 24 * time.Hour, "h": time.Hour, "m": time.Minute, "s": time.Second,
	"ms": time.Millisecond, "micros": time.Microsecond, "nanos": time.Nanosecond,
	"us": time.Microsecond, "ns": time.Nanosecond,
}

func parseSearchTimeout(raw string) (time.Duration, error) {
	raw = strings.TrimSpace(raw)
	switch raw {
	case "-1":
		return -1, nil
	case "0":
		return 0, nil
	}
	suffix := strings.TrimLeft(raw, "0123456789")
	unit, ok := searchUnits[suffix]
	n, err := strconv.ParseInt(strings.TrimSuffix(raw, suffix), 10, 64)
	if !ok || err != nil || n > math.MaxInt64/int64(unit) {
		return 0, errSearchTime
	}
	return time.Duration(n) * unit, nil
}

// Match only the top-level timeout. wait_for_completion_timeout is a polling
// interval, not the execution budget of an async search.
func bodySearchTimeout(body []byte) (time.Duration, error) {
	if !bytes.Contains(body, []byte(`"timeout"`)) && !bytes.Contains(body, []byte{'\\'}) {
		return -1, nil
	}
	var fields struct {
		Timeout json.RawMessage `json:"timeout"`
	}
	if json.Unmarshal(body, &fields) != nil || len(fields.Timeout) == 0 || bytes.Equal(fields.Timeout, []byte("null")) {
		return -1, nil
	}
	raw := string(fields.Timeout)
	if fields.Timeout[0] == '"' {
		if json.Unmarshal(fields.Timeout, &raw) != nil {
			return 0, errSearchTime
		}
	}
	return parseSearchTimeout(raw)
}

// Reserve a little time to send a typed error before the caller's deadline.
// For a batch, apply the URL and parent deadline once to the whole request,
// then each item's own timeout separately, without extending the outer limit.
func searchBudget(r *http.Request, start time.Time, body []byte, item bool) (*http.Request, context.CancelFunc, error) {
	var end time.Time
	if !item {
		end, _ = r.Context().Deadline()
		if raw := r.URL.Query()["timeout"]; len(raw) > 0 {
			d, err := parseSearchTimeout(raw[0])
			if err != nil || len(raw) > 1 {
				return nil, nil, errSearchTime
			}
			if d >= 0 {
				end = earlierDeadline(end, start.Add(d))
			}
		}
	}
	if item || !isMSearch(r.URL.Path) {
		d, err := bodySearchTimeout(body)
		if err != nil {
			return nil, nil, err
		}
		if d >= 0 {
			end = earlierDeadline(end, start.Add(d))
		}
	}
	if end.IsZero() {
		return r, func() {}, nil
	}
	reserve := min(100*time.Millisecond, max(end.Sub(start)/20, 0))
	ctx, cancel := context.WithDeadline(r.Context(), end.Add(-reserve))
	return r.WithContext(ctx), cancel, nil
}

func earlierDeadline(a, b time.Time) time.Time {
	if a.IsZero() || b.Before(a) {
		return b
	}
	return a
}

func searchBudgetError(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if deadline, ok := ctx.Deadline(); ok && !time.Now().Before(deadline) {
		return context.DeadlineExceeded
	}
	return nil
}
